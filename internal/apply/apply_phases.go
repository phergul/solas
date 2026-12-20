package apply

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/phergul/solas/internal/fetch"
	"github.com/phergul/solas/internal/inspect"
	"github.com/phergul/solas/internal/safeio"
)

func (m *Manager) applyNoFileMods(appID, targetDir string, prevManifest *Manifest) (ApplyResult, error) {
	if prevManifest != nil {
		res, restoreErr := m.restoreLocked(appID)
		if restoreErr != nil {
			return ApplyResult{}, restoreErr
		}
		return ApplyResult{
			AppID:          appID,
			TargetDir:      res.TargetDir,
			Changed:        true,
			Restored:       true,
			RemovedFiles:   res.RemovedFiles,
			UserRegUpdated: res.UserRegReverted,
			UserRegPath:    res.UserRegPath,
			Summary:        "Removed applied mods and restored original files",
		}, nil
	}
	return ApplyResult{
		AppID:     appID,
		TargetDir: targetDir,
		Changed:   false,
		Summary:   "No file mods enabled in plan",
	}, nil
}

func resolveApplyArch(req Request) inspect.Arch {
	arch := req.Arch
	if arch == "" || arch == inspect.ArchUnknown {
		arch = req.Analysis.Arch
	}
	if arch == "" || arch == inspect.ArchUnknown {
		arch = inspect.ArchX64
	}
	return arch
}

// preparePrevTarget indexes previous manifest files by exact RelPath on Linux so case-changing
// filenames cleanly remove the old-case file instead of leaving it orphaned on disk. If the
// target directory moved since the previous apply, it restores the old target first.
func (m *Manager) preparePrevTarget(appID, targetDir string, prevManifest *Manifest) (*Manifest, map[string]ManifestFile, error) {
	prevByRel := make(map[string]ManifestFile)
	if prevManifest == nil {
		return nil, prevByRel, nil
	}
	if filepath.Clean(prevManifest.TargetDir) != targetDir {
		if _, restoreErr := m.restoreLocked(appID); restoreErr != nil {
			return nil, nil, fmt.Errorf("restore previous target directory before moving: %w", restoreErr)
		}
		return nil, prevByRel, nil
	}
	for _, f := range prevManifest.Files {
		prevByRel[f.RelPath] = f
	}
	return prevManifest, prevByRel, nil
}

type stagedApplyPlan struct {
	staged        []stagedFile
	obsoleteFiles []ManifestFile
	userRegPlan   preparedUserReg
	stager        *fileStager
}

func stageApplyResources(
	ctx context.Context,
	targetRoot *os.Root,
	backupDir, backupFilesDir string,
	prevManifest *Manifest,
	prevByRel map[string]ManifestFile,
	resolvedFiles []ResolvedFile,
	req Request,
	now time.Time,
) (*stagedApplyPlan, error) {
	fetch.ReportProgress(ctx, fetch.Progress{Stage: "Backing up original files", Indeterminate: true})
	staged := make([]stagedFile, 0, len(resolvedFiles))
	stager := newFileStager(targetRoot, backupFilesDir, prevByRel, len(resolvedFiles))

	for _, rf := range resolvedFiles {
		mf, targetHash, stageErr := stager.stageFile(rf.RelPath, rf.Provider, rf.Role, rf.Config != nil, rf.Mutable)
		if stageErr != nil {
			stager.cleanup(backupDir, prevManifest)
			return nil, stageErr
		}
		staged = append(staged, stagedFile{
			resolved:   rf,
			manifest:   mf,
			targetHash: targetHash,
		})
	}

	// Track any obsolete files from a prior apply that are no longer in the new plan.
	var obsoleteFiles []ManifestFile
	if prevManifest != nil {
		for _, prev := range prevManifest.Files {
			if !stager.activeSet[prev.RelPath] {
				obsoleteFiles = append(obsoleteFiles, prev)
			}
		}
	}

	// Prepare surgical user.reg edit (without writing user.reg yet).
	userRegPlan, err := prepareUserReg(req.PrefixPath, req.Plan.DLLOverrides, prevManifest, backupDir, now)
	if err != nil {
		stager.cleanup(backupDir, prevManifest)
		return nil, err
	}
	stager.trackBackup(userRegPlan.createdBackupPath)
	stager.trackSupersededBackup(userRegPlan.supersededBackupPath)

	return &stagedApplyPlan{
		staged:        staged,
		obsoleteFiles: obsoleteFiles,
		userRegPlan:   userRegPlan,
		stager:        stager,
	}, nil
}

func cleanupObsoleteFiles(targetRoot *os.Root, backupFilesDir string, obsoleteFiles []ManifestFile, res *ApplyResult) ([]string, error) {
	var backupsToRemove []string
	for _, obs := range obsoleteFiles {
		obsRel, relErr := validateRelPath(obs.RelPath)
		if relErr != nil {
			return nil, fmt.Errorf("clean up obsolete file %s: %w", obs.RelPath, relErr)
		}
		if err := restoreOneFile(targetRoot, backupFilesDir, obsRel, obs); err != nil {
			return nil, fmt.Errorf("clean up obsolete file %s: %w", obsRel, err)
		}
		if obs.BackupFile != "" {
			backupsToRemove = append(backupsToRemove, filepath.Join(backupFilesDir, obs.BackupFile))
		}
		res.RemovedFiles = append(res.RemovedFiles, obsRel)
		res.Changed = true
	}
	return backupsToRemove, nil
}

func applyUserRegPatch(appID string, userRegPlan preparedUserReg, res *ApplyResult) error {
	if userRegPlan.oldRegPath != "" && len(userRegPlan.oldRegEntries) > 0 {
		if reverted, revErr := revertUserRegFile(userRegPlan.oldRegPath, userRegPlan.oldRegEntries); revErr != nil {
			slog.Warn("failed to revert previous prefix user.reg after prefix move", "app_id", appID, "path", userRegPlan.oldRegPath, "err", revErr)
		} else if reverted {
			res.Changed = true
		}
	}
	if userRegPlan.writeNeeded {
		if err := safeio.WriteFileAtomic(userRegPlan.path, []byte(userRegPlan.patchedContent), userRegPlan.perm); err != nil {
			return fmt.Errorf("write %s: %w", userRegPlan.path, err)
		}
		res.UserRegUpdated = true
		res.UserRegPath = userRegPlan.path
		res.Changed = true
	} else if userRegPlan.path != "" {
		res.UserRegPath = userRegPlan.path
	}
	return nil
}
