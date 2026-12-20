package apply

import (
	"cmp"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/phergul/solas/internal/planner"
)

type preparedUserReg struct {
	path                 string
	perm                 os.FileMode
	patchedContent       string
	writeNeeded          bool
	transitionManifest   *UserRegManifest
	finalManifest        *UserRegManifest
	oldRegPath           string
	oldRegEntries        []UserRegEntryBackup
	createdBackupPath    string
	supersededBackupPath string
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

	var prevUserReg *UserRegManifest
	if prevManifest != nil && prevManifest.UserReg != nil {
		prevUserReg = prevManifest.UserReg
	}
	if regPath == "" && prevUserReg != nil {
		if fi, err := os.Stat(prevUserReg.Path); err == nil && !fi.IsDir() {
			regPath = prevUserReg.Path
			regInfo = fi
		}
	}
	if regPath == "" {
		return preparedUserReg{}, nil
	}

	// Detect when the game's Proton prefix moved to a different path: treat the new
	// user.reg as a fresh baseline and schedule the old user.reg for revert.
	var (
		oldRegPath     string
		oldRegEntries  []UserRegEntryBackup
		prevBackupFile string
		samePrefix     = prevUserReg != nil && filepath.Clean(prevUserReg.Path) == filepath.Clean(regPath)
	)
	if prevUserReg != nil && !samePrefix {
		oldRegPath = prevUserReg.Path
		oldRegEntries = prevUserReg.Entries
		prevBackupFile = prevUserReg.BackupFile
		prevUserReg = nil
	}

	var supersededBackupPath string
	if prevBackupFile != "" {
		supersededBackupPath = filepath.Join(backupDir, prevBackupFile)
	}

	hasPrevEntries := prevUserReg != nil && len(prevUserReg.Entries) > 0
	if len(overrides) == 0 && !hasPrevEntries {
		return preparedUserReg{
			path:                 regPath,
			oldRegPath:           oldRegPath,
			oldRegEntries:        oldRegEntries,
			supersededBackupPath: supersededBackupPath,
		}, nil
	}

	raw, err := os.ReadFile(regPath)
	if err != nil {
		return preparedUserReg{}, fmt.Errorf("read %s: %w", regPath, err)
	}

	var (
		backupFile        string
		createdBackupPath string
	)
	if prevUserReg != nil && prevUserReg.BackupFile != "" {
		backupFile = prevUserReg.BackupFile
	} else {
		if prevBackupFile == "" {
			if _, statErr := os.Stat(filepath.Join(backupDir, "user.reg.bak")); errors.Is(statErr, os.ErrNotExist) {
				backupFile = "user.reg.bak"
			}
		}
		if backupFile == "" {
			var nameErr error
			backupFile, nameErr = uniqueUserRegBackupFilename(backupDir)
			if nameErr != nil {
				return preparedUserReg{}, fmt.Errorf("backup user.reg: %w", nameErr)
			}
		}
		dst := filepath.Join(backupDir, backupFile)
		if _, err := copyFileAtomic(regPath, dst, regInfo.Mode().Perm()); err != nil {
			return preparedUserReg{}, fmt.Errorf("backup user.reg: %w", err)
		}
		createdBackupPath = dst
	}

	// Preserve original pre-Solas key states from any prior apply on the same prefix.
	prevEntriesByNorm := make(map[string]UserRegEntryBackup)
	if prevUserReg != nil {
		for _, e := range prevUserReg.Entries {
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
	slices.SortFunc(toRevert, func(a, b UserRegEntryBackup) int {
		return cmp.Compare(normalizeRegDLLKey(a.Key), normalizeRegDLLKey(b.Key))
	})

	working := string(raw)
	revertedChanged := false
	if len(toRevert) > 0 {
		working, revertedChanged = RevertUserRegContent(working, toRevert)
	}

	patched, newBackups, patchChanged := PatchUserRegContent(working, overrides, now)

	// Merge backups: keep original pre-Solas state for keys we already owned.
	finalEntries := make([]UserRegEntryBackup, 0, len(newBackups))
	for _, nb := range newBackups {
		norm := normalizeRegDLLKey(nb.Key)
		if prevEntry, ok := prevEntriesByNorm[norm]; ok {
			prevEntry.AppliedValue = nb.AppliedValue
			finalEntries = append(finalEntries, prevEntry)
		} else {
			finalEntries = append(finalEntries, nb)
		}
	}

	// Transition manifest includes both active and reverting entries so rollback can always restore everything.
	transitionEntries := slices.Concat(finalEntries, toRevert)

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
		path:                 regPath,
		perm:                 regInfo.Mode().Perm(),
		patchedContent:       patched,
		writeNeeded:          revertedChanged || patchChanged,
		transitionManifest:   transitionM,
		finalManifest:        finalM,
		oldRegPath:           oldRegPath,
		oldRegEntries:        oldRegEntries,
		createdBackupPath:    createdBackupPath,
		supersededBackupPath: supersededBackupPath,
	}, nil
}

func uniqueUserRegBackupFilename(dir string) (string, error) {
	var rnd [8]byte
	for range 32 {
		if _, err := rand.Read(rnd[:]); err != nil {
			return "", fmt.Errorf("generate user.reg backup filename: %w", err)
		}
		candidate := "user.reg." + hex.EncodeToString(rnd[:]) + ".bak"
		if _, err := os.Stat(filepath.Join(dir, candidate)); errors.Is(err, os.ErrNotExist) {
			return candidate, nil
		}
	}
	return "", errors.New("generate unique user.reg backup filename: exhausted attempts")
}
