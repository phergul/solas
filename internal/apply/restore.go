package apply

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/phergul/solas/internal/config"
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
		relName, err := validateRelFilename(f.RelPath)
		if err != nil {
			return RestoreResult{}, fmt.Errorf("restore %s: %w", f.RelPath, err)
		}
		targetPath := filepath.Join(manifest.TargetDir, relName)
		if err := restoreOneFile(targetPath, backupFilesDir, f); err != nil {
			return RestoreResult{}, fmt.Errorf("restore %s: %w", f.RelPath, err)
		}
		if f.Action == ActionCreated {
			res.RemovedFiles = append(res.RemovedFiles, relName)
		} else {
			res.RestoredFiles = append(res.RestoredFiles, relName)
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
				if err := config.WriteFileAtomic(manifest.UserReg.Path, []byte(reverted), fi.Mode().Perm()); err != nil {
					return RestoreResult{}, fmt.Errorf("revert user.reg: %w", err)
				}
				res.UserRegReverted = true
			}
		}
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

func restoreOneFile(targetPath, backupFilesDir string, f ManifestFile) error {
	switch f.Action {
	case ActionCreated:
		if err := os.Remove(targetPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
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
		_, err = copyFileAtomic(backupSrc, targetPath, perm)
		return err
	default:
		return fmt.Errorf("unknown manifest action %q for %s", f.Action, f.RelPath)
	}
}
