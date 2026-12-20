package apply

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/phergul/solas/internal/safeio"
)

// Status checks whether appID currently has an active Solas deployment manifest
// and verifies whether deployed mod files on disk still match it.
func (m *Manager) Status(appID string) (State, error) {
	path, err := ManifestPath(m.BackupsDir, appID)
	if err != nil {
		return State{}, err
	}
	manifest, err := LoadManifest(m.BackupsDir, appID)
	if err != nil {
		if errors.Is(err, ErrNotApplied) {
			return State{Applied: false}, nil
		}
		return State{}, err
	}
	st := State{
		Applied:      true,
		Manifest:     manifest,
		ManifestPath: path,
	}
	drift, driftErr := CheckDrift(manifest)
	if driftErr != nil {
		slog.Warn("failed to check mod drift", "app_id", appID, "target_dir", manifest.TargetDir, "err", driftErr)
	} else if drift.Drifted {
		st.Drift = &drift
	}
	return st, nil
}

// Restore reverses all file deployments and Wine user.reg overrides recorded in appID's
// backup manifest, then removes the backup directory.
func (m *Manager) Restore(appID string) (RestoreResult, error) {
	id, err := safeio.ValidateAppID(appID)
	if err != nil {
		return RestoreResult{}, err
	}

	unlock, err := m.lockApp(id)
	if err != nil {
		return RestoreResult{}, err
	}
	defer unlock()

	return m.restoreLocked(id)
}

func (m *Manager) lockApp(appID string) (func(), error) {
	lockPath := filepath.Join(filepath.Clean(m.BackupsDir), ".locks", appID+".lock")
	return safeio.AcquireFileLock(lockPath)
}

func (m *Manager) restoreLocked(id string) (RestoreResult, error) {
	manifest, err := LoadManifest(m.BackupsDir, id)
	if err != nil {
		return RestoreResult{}, err
	}

	backupDir, err := BackupDir(m.BackupsDir, id)
	if err != nil {
		return RestoreResult{}, err
	}
	backupFilesDir := filepath.Join(backupDir, "files")

	res := RestoreResult{
		AppID:     id,
		TargetDir: manifest.TargetDir,
		Restored:  true,
	}

	// Skip game-directory file restoration when the target directory was deleted or moved away,
	// avoiding recreating removed directories while still reverting user.reg and cleaning backups.
	targetMissing := false
	if _, statErr := os.Stat(manifest.TargetDir); errors.Is(statErr, os.ErrNotExist) {
		targetMissing = true
		slog.Warn("target directory missing during restore; skipping file restore",
			"app_id", id,
			"target_dir", manifest.TargetDir,
		)
	}

	if !targetMissing {
		targetRoot, openErr := os.OpenRoot(manifest.TargetDir)
		if openErr != nil {
			return RestoreResult{}, fmt.Errorf("open target directory %s: %w", manifest.TargetDir, openErr)
		}
		defer targetRoot.Close()

		for _, f := range manifest.Files {
			relPath, err := validateRelPath(f.RelPath)
			if err != nil {
				return RestoreResult{}, fmt.Errorf("restore %s: %w", f.RelPath, err)
			}
			if err := restoreOneFile(targetRoot, backupFilesDir, relPath, f); err != nil {
				return RestoreResult{}, fmt.Errorf("restore %s: %w", f.RelPath, err)
			}
			if f.Action == ActionCreated {
				res.RemovedFiles = append(res.RemovedFiles, relPath)
			} else {
				res.RestoredFiles = append(res.RestoredFiles, relPath)
			}
		}
	}

	if manifest.UserReg != nil && manifest.UserReg.Path != "" {
		res.UserRegPath = manifest.UserReg.Path
		reverted, err := revertUserRegFile(manifest.UserReg.Path, manifest.UserReg.Entries)
		if err != nil {
			return RestoreResult{}, err
		}
		res.UserRegReverted = reverted
	}

	if err := os.RemoveAll(backupDir); err != nil {
		return RestoreResult{}, fmt.Errorf("clean up backup directory %s: %w", backupDir, err)
	}

	slog.Info("restored mods",
		"app_id", id,
		"target_dir", manifest.TargetDir,
		"removed", len(res.RemovedFiles),
		"restored", len(res.RestoredFiles),
		"user_reg_reverted", res.UserRegReverted,
	)
	return res, nil
}

func revertUserRegFile(regPath string, entries []UserRegEntryBackup) (bool, error) {
	if regPath == "" || len(entries) == 0 {
		return false, nil
	}
	fi, statErr := os.Stat(regPath)
	if statErr != nil || fi.IsDir() {
		return false, nil
	}
	raw, readErr := os.ReadFile(regPath)
	if readErr != nil {
		return false, fmt.Errorf("read user.reg for restore: %w", readErr)
	}
	reverted, changed := RevertUserRegContent(string(raw), entries)
	if !changed {
		return false, nil
	}
	if err := safeio.WriteFileAtomic(regPath, []byte(reverted), fi.Mode().Perm()); err != nil {
		return false, fmt.Errorf("revert user.reg: %w", err)
	}
	return true, nil
}

func restoreOneFile(targetRoot *os.Root, backupFilesDir, relPath string, f ManifestFile) error {
	switch f.Action {
	case ActionCreated:
		if err := targetRoot.Remove(relPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		pruneEmptyParentDirs(targetRoot, relPath)
		return nil
	case ActionReplaced, ActionPatched:
		backupFile, err := validateRelFilename(f.BackupFile)
		if err != nil {
			return fmt.Errorf("invalid backup filename for %s: %w", f.RelPath, err)
		}
		backupSrc := filepath.Join(backupFilesDir, backupFile)
		perm := f.OriginalMode
		if perm == 0 {
			perm = 0o644
		}
		_, err = rootCopyFromHostAtomic(backupSrc, targetRoot, relPath, perm)
		return err
	default:
		return fmt.Errorf("unknown manifest action %q for %s", f.Action, f.RelPath)
	}
}
