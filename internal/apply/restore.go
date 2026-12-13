package apply

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/phergul/solas/internal/planner"
)

// Status checks whether appID currently has an active Solas deployment manifest.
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
	return State{
		Applied:      true,
		Manifest:     manifest,
		ManifestPath: path,
	}, nil
}

// Restore reverses all file deployments and Wine user.reg overrides recorded in appID's
// backup manifest, then removes the backup directory.
func (m *Manager) Restore(appID string) (RestoreResult, error) {
	id, err := validateAppID(appID)
	if err != nil {
		return RestoreResult{}, err
	}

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

	for _, f := range manifest.Files {
		targetPath := filepath.Join(manifest.TargetDir, f.RelPath)
		if err := restoreOneFile(targetPath, backupFilesDir, f); err != nil {
			return RestoreResult{}, fmt.Errorf("restore %s: %w", f.RelPath, err)
		}
		if f.Action == ActionCreated {
			res.RemovedFiles = append(res.RemovedFiles, f.RelPath)
		} else {
			res.RestoredFiles = append(res.RestoredFiles, f.RelPath)
		}
	}

	if manifest.UserReg != nil && manifest.UserReg.Path != "" {
		res.UserRegPath = manifest.UserReg.Path
		if fi, statErr := os.Stat(manifest.UserReg.Path); statErr == nil && !fi.IsDir() {
			raw, readErr := os.ReadFile(manifest.UserReg.Path)
			if readErr != nil {
				return RestoreResult{}, fmt.Errorf("read user.reg for restore: %w", readErr)
			}
			reverted, changed := RevertUserRegContent(string(raw), manifest.UserReg.Entries)
			if changed {
				if err := writeFileAtomic(manifest.UserReg.Path, []byte(reverted), fi.Mode().Perm()); err != nil {
					return RestoreResult{}, fmt.Errorf("revert user.reg: %w", err)
				}
				res.UserRegReverted = true
			}
		}
	}

	if err := os.RemoveAll(backupDir); err != nil {
		return RestoreResult{}, fmt.Errorf("clean up backup directory %s: %w", backupDir, err)
	}

	return res, nil
}

func restoreOneFile(targetPath, backupFilesDir string, f ManifestFile) error {
	switch f.Action {
	case ActionCreated:
		if err := os.Remove(targetPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	case ActionReplaced, ActionPatched:
		backupSrc := filepath.Join(backupFilesDir, f.BackupFile)
		perm := f.OriginalMode
		if perm == 0 {
			perm = 0o644
		}
		_, err := copyFileAtomic(backupSrc, targetPath, perm)
		return err
	default:
		return fmt.Errorf("unknown manifest action %q for %s", f.Action, f.RelPath)
	}
}

type preparedUserReg struct {
	path               string
	perm               os.FileMode
	patchedContent     string
	writeNeeded        bool
	transitionManifest *UserRegManifest
	finalManifest      *UserRegManifest
}

func prepareUserReg(
	prefixPath string,
	overrides []planner.DLLOverride,
	prevManifest *Manifest,
	backupDir string,
	now time.Time,
) (preparedUserReg, error) {
	var (
		regPath string
		regInfo os.FileInfo
	)
	if strings.TrimSpace(prefixPath) != "" {
		candidate := filepath.Join(filepath.Clean(prefixPath), "user.reg")
		if fi, err := os.Stat(candidate); err == nil && !fi.IsDir() {
			regPath = candidate
			regInfo = fi
		}
	}
	if regPath == "" && prevManifest != nil && prevManifest.UserReg != nil {
		if fi, err := os.Stat(prevManifest.UserReg.Path); err == nil && !fi.IsDir() {
			regPath = prevManifest.UserReg.Path
			regInfo = fi
		}
	}
	if regPath == "" {
		return preparedUserReg{}, nil
	}

	hasPrevEntries := prevManifest != nil && prevManifest.UserReg != nil && len(prevManifest.UserReg.Entries) > 0
	if len(overrides) == 0 && !hasPrevEntries {
		return preparedUserReg{path: regPath}, nil
	}

	raw, err := os.ReadFile(regPath)
	if err != nil {
		return preparedUserReg{}, fmt.Errorf("read %s: %w", regPath, err)
	}

	backupFile := "user.reg.bak"
	if prevManifest != nil && prevManifest.UserReg != nil && prevManifest.UserReg.BackupFile != "" {
		backupFile = prevManifest.UserReg.BackupFile
	} else {
		if _, err := copyFileAtomic(regPath, filepath.Join(backupDir, backupFile), regInfo.Mode().Perm()); err != nil {
			return preparedUserReg{}, fmt.Errorf("backup user.reg: %w", err)
		}
	}

	// Preserve original pre-Solas key states from any prior apply.
	prevEntriesByNorm := make(map[string]UserRegEntryBackup)
	if prevManifest != nil && prevManifest.UserReg != nil {
		for _, e := range prevManifest.UserReg.Entries {
			prevEntriesByNorm[normalizeRegDLLKey(e.Key)] = e
		}
	}

	newOverrideNorms := make(map[string]bool, len(overrides))
	for _, ov := range overrides {
		if n := normalizeRegDLLKey(ov.DLL); n != "" {
			newOverrideNorms[n] = true
		}
	}

	// Revert any keys that were previously managed by Solas but are no longer in overrides.
	var toRevert []UserRegEntryBackup
	for norm, entry := range prevEntriesByNorm {
		if !newOverrideNorms[norm] {
			toRevert = append(toRevert, entry)
		}
	}

	working := string(raw)
	revertedChanged := false
	if len(toRevert) > 0 {
		working, revertedChanged = RevertUserRegContent(working, toRevert)
	}

	patched, newEntries, patchChanged := PatchUserRegContent(working, overrides, now)

	// Merge original pre-Solas Existed/PreviousValue into newEntries for keys carried forward.
	finalEntries := make([]UserRegEntryBackup, 0, len(newEntries))
	for _, entry := range newEntries {
		norm := normalizeRegDLLKey(entry.Key)
		if prev, hadPrev := prevEntriesByNorm[norm]; hadPrev {
			entry.Key = prev.Key
			entry.Existed = prev.Existed
			entry.PreviousValue = prev.PreviousValue
		}
		finalEntries = append(finalEntries, entry)
	}

	// Transition manifest includes both reverted and active entries so restore can always recover.
	transitionEntries := make([]UserRegEntryBackup, 0, len(finalEntries)+len(toRevert))
	transitionEntries = append(transitionEntries, finalEntries...)
	transitionEntries = append(transitionEntries, toRevert...)

	var transitionM, finalM *UserRegManifest
	if len(transitionEntries) > 0 {
		transitionM = &UserRegManifest{
			Path:       regPath,
			BackupFile: backupFile,
			Entries:    transitionEntries,
		}
	}
	if len(finalEntries) > 0 {
		finalM = &UserRegManifest{
			Path:       regPath,
			BackupFile: backupFile,
			Entries:    finalEntries,
		}
	}

	return preparedUserReg{
		path:               regPath,
		perm:               regInfo.Mode().Perm(),
		patchedContent:     patched,
		writeNeeded:        revertedChanged || patchChanged,
		transitionManifest: transitionM,
		finalManifest:      finalM,
	}, nil
}
