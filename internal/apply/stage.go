package apply

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/phergul/solas/internal/config"
	"github.com/phergul/solas/internal/fetch"
	"github.com/phergul/solas/internal/planner"
)

type fileStager struct {
	targetDir          string
	backupFilesDir     string
	prevByRel          map[string]ManifestFile
	activeSet          map[string]bool
	createdBackupFiles []string
}

func newFileStager(targetDir, backupFilesDir string, prevByRel map[string]ManifestFile, capacity int) *fileStager {
	return &fileStager{
		targetDir:      targetDir,
		backupFilesDir: backupFilesDir,
		prevByRel:      prevByRel,
		activeSet:      make(map[string]bool, capacity),
	}
}

func (s *fileStager) trackBackup(path string) {
	if path != "" {
		s.createdBackupFiles = append(s.createdBackupFiles, path)
	}
}

func (s *fileStager) cleanup(backupDir string, prevManifest *Manifest) {
	for _, p := range s.createdBackupFiles {
		_ = os.Remove(p)
	}
	if prevManifest == nil {
		_ = os.RemoveAll(backupDir)
	}
}

func (s *fileStager) stageFile(relPath, provider, role string, isINI bool) (ManifestFile, error) {
	s.activeSet[relPath] = true

	if prev, ok := s.prevByRel[relPath]; ok {
		prev.RelPath = relPath
		prev.Provider = provider
		prev.Role = role
		if !isINI && prev.AppliedSHA256 != "" {
			updated, err := s.refreshDriftedBackup(prev)
			if err != nil {
				return ManifestFile{}, err
			}
			prev = updated
		}
		return prev, nil
	}

	dstPath := filepath.Join(s.targetDir, relPath)
	lfi, lstatErr := os.Lstat(dstPath)
	if lstatErr != nil {
		if errors.Is(lstatErr, os.ErrNotExist) {
			return ManifestFile{
				RelPath:  relPath,
				Action:   ActionCreated,
				Provider: provider,
				Role:     role,
			}, nil
		}
		return ManifestFile{}, fmt.Errorf("stat target file %s: %w", dstPath, lstatErr)
	}
	fi := lfi
	if lfi.Mode()&os.ModeSymlink != 0 {
		targetFI, statErr := os.Stat(dstPath)
		if statErr != nil {
			return ManifestFile{}, fmt.Errorf("target path %s is a broken symlink: %w", dstPath, statErr)
		}
		fi = targetFI
	}
	if fi.IsDir() {
		return ManifestFile{}, fmt.Errorf("target path %s is a directory", dstPath)
	}

	backupName := relPath
	backupDst := filepath.Join(s.backupFilesDir, backupName)
	origSHA, copyErr := copyFileAtomic(dstPath, backupDst, fi.Mode().Perm())
	if copyErr != nil {
		return ManifestFile{}, fmt.Errorf("backup original %s: %w", relPath, copyErr)
	}
	s.createdBackupFiles = append(s.createdBackupFiles, backupDst)
	action := ActionReplaced
	if isINI {
		action = ActionPatched
	}
	return ManifestFile{
		RelPath:        relPath,
		Action:         action,
		Provider:       provider,
		Role:           role,
		BackupFile:     backupName,
		OriginalSHA256: origSHA,
		OriginalMode:   fi.Mode().Perm(),
	}, nil
}

// refreshDriftedBackup preserves a Steam-updated or newly-added game file on disk before
// re-applying over a drifted deployment so a later Restore recovers the updated game original.
func (s *fileStager) refreshDriftedBackup(prev ManifestFile) (ManifestFile, error) {
	dstPath := filepath.Join(s.targetDir, prev.RelPath)
	lfi, lstatErr := os.Lstat(dstPath)
	if lstatErr != nil {
		if errors.Is(lstatErr, os.ErrNotExist) {
			return prev, nil
		}
		return ManifestFile{}, fmt.Errorf("stat target file %s: %w", dstPath, lstatErr)
	}
	fi := lfi
	if lfi.Mode()&os.ModeSymlink != 0 {
		targetFI, statErr := os.Stat(dstPath)
		if statErr != nil {
			if errors.Is(statErr, os.ErrNotExist) {
				return prev, nil
			}
			return ManifestFile{}, fmt.Errorf("target path %s is a broken symlink: %w", dstPath, statErr)
		}
		fi = targetFI
	}
	if fi.IsDir() {
		return ManifestFile{}, fmt.Errorf("target path %s is a directory", dstPath)
	}

	dstSHA, hashErr := fetch.SHA256File(dstPath)
	if hashErr != nil {
		return ManifestFile{}, fmt.Errorf("hash target file %s: %w", dstPath, hashErr)
	}
	if strings.EqualFold(dstSHA, prev.AppliedSHA256) {
		return prev, nil
	}
	if prev.Action == ActionReplaced && prev.OriginalSHA256 != "" && strings.EqualFold(dstSHA, prev.OriginalSHA256) {
		return prev, nil
	}

	backupName := prev.BackupFile
	isNewBackup := backupName == ""
	if isNewBackup {
		backupName = prev.RelPath
	}
	backupDst := filepath.Join(s.backupFilesDir, backupName)
	newOrigSHA, copyErr := copyFileAtomic(dstPath, backupDst, fi.Mode().Perm())
	if copyErr != nil {
		return ManifestFile{}, fmt.Errorf("refresh backup for %s: %w", prev.RelPath, copyErr)
	}
	if isNewBackup {
		s.createdBackupFiles = append(s.createdBackupFiles, backupDst)
	}
	prev.Action = ActionReplaced
	prev.BackupFile = backupName
	prev.OriginalSHA256 = newOrigSHA
	prev.OriginalMode = fi.Mode().Perm()
	return prev, nil
}

func (m *Manager) rollbackIfFresh(appID string, prevManifest *Manifest, applyErr error) (ApplyResult, error) {
	if prevManifest == nil {
		slog.Warn("rolling back fresh mod apply after error", "app_id", appID, "err", applyErr)
		if _, rbErr := m.restoreLocked(appID); rbErr != nil {
			slog.Error("rollback after apply failure failed", "app_id", appID, "err", rbErr)
		}
	}
	return ApplyResult{}, applyErr
}

type stagedDLL struct {
	file     planner.PlannedFile
	srcPath  string
	manifest ManifestFile
}

type stagedINI struct {
	plan     plannedINI
	manifest ManifestFile
}

func deployStagedDLLs(targetDir string, staged []stagedDLL, res *ApplyResult) error {
	for i := range staged {
		s := &staged[i]
		relName, err := validateRelFilename(s.file.Filename)
		if err != nil {
			return fmt.Errorf("deploy %s: %w", s.file.Filename, err)
		}
		dstPath := filepath.Join(targetDir, relName)

		// Skip pre-hashing when destination is missing or its size differs from source.
		if dstInfo, dstErr := os.Stat(dstPath); dstErr == nil && !dstInfo.IsDir() {
			if srcInfo, srcErr := os.Stat(s.srcPath); srcErr == nil && srcInfo.Size() == dstInfo.Size() {
				srcSHA, hashErr := fetch.SHA256File(s.srcPath)
				if hashErr != nil {
					return fmt.Errorf("hash resolved artifact %s: %w", s.srcPath, hashErr)
				}
				if existingSHA, err := fetch.SHA256File(dstPath); err == nil && existingSHA == srcSHA {
					s.manifest.AppliedSHA256 = existingSHA
					res.DeployedFiles = append(res.DeployedFiles, s.file.Filename)
					continue
				}
			}
		}

		appliedSHA, err := copyFileAtomic(s.srcPath, dstPath, 0o644)
		if err != nil {
			return fmt.Errorf("deploy %s: %w", s.file.Filename, err)
		}
		s.manifest.AppliedSHA256 = appliedSHA
		res.DeployedFiles = append(res.DeployedFiles, s.file.Filename)
		res.Changed = true
	}
	return nil
}

func patchStagedINIs(targetDir string, staged []stagedINI, res *ApplyResult) error {
	for i := range staged {
		s := &staged[i]
		relName, err := validateRelFilename(s.plan.filename)
		if err != nil {
			return fmt.Errorf("patch %s: %w", s.plan.filename, err)
		}
		dstPath := filepath.Join(targetDir, relName)
		var existing string
		perm := os.FileMode(0o644)
		fileExisted := false
		if fi, statErr := os.Stat(dstPath); statErr == nil && !fi.IsDir() {
			raw, readErr := os.ReadFile(dstPath)
			if readErr != nil {
				return fmt.Errorf("read %s: %w", dstPath, readErr)
			}
			existing = string(raw)
			perm = fi.Mode().Perm()
			fileExisted = true
		} else if s.plan.templatePath != "" {
			raw, readErr := os.ReadFile(s.plan.templatePath)
			if readErr != nil {
				return fmt.Errorf("read template %s: %w", s.plan.templatePath, readErr)
			}
			existing = string(raw)
		}

		patched, iniChanged := PatchINIContent(existing, s.plan.settings)
		finalBytes := []byte(patched)
		if !fileExisted || iniChanged {
			if err := config.WriteFileAtomic(dstPath, finalBytes, perm); err != nil {
				return fmt.Errorf("write %s: %w", dstPath, err)
			}
			res.Changed = true
		}
		sum := sha256.Sum256(finalBytes)
		s.manifest.AppliedSHA256 = hex.EncodeToString(sum[:])
		res.PatchedINIs = append(res.PatchedINIs, s.plan.filename)
	}
	return nil
}

func collectStagedManifestFiles(dlls []stagedDLL, inis []stagedINI) []ManifestFile {
	out := make([]ManifestFile, 0, len(dlls)+len(inis))
	for _, d := range dlls {
		out = append(out, d.manifest)
	}
	for _, ini := range inis {
		out = append(out, ini.manifest)
	}
	return out
}

type plannedINI struct {
	filename     string
	templatePath string
	settings     []INISetting
}

func (m *Manager) buildPlannedINIs(plan planner.Plan, optiBundle *fetch.OptiScalerBundle) ([]plannedINI, error) {
	if len(plan.INIEdits) == 0 {
		return nil, nil
	}

	var out []plannedINI
	for _, edit := range plan.INIEdits {
		filename, err := validateRelFilename(edit.File)
		if err != nil {
			return nil, err
		}
		switch strings.ToLower(filename) {
		case "reshade.ini":
			var shaders fetch.ShadersPaths
			if strings.TrimSpace(m.ShadersDir) != "" {
				shaders, err = fetch.EnsureShadersLayout(m.ShadersDir)
				if err != nil {
					return nil, err
				}
			}
			addonsEnabled := planUsesReShadeAddons(plan)
			out = append(out, plannedINI{
				filename: filename,
				settings: ReShadeINISettings(shaders, addonsEnabled),
			})
		case "optiscaler.ini":
			var templatePath string
			if optiBundle != nil {
				templatePath = optiBundle.DefaultINI
			}
			out = append(out, plannedINI{
				filename:     filename,
				templatePath: templatePath,
				settings:     OptiScalerINISettings(plan.OptiScalerLoadReShade),
			})
		}
	}

	if plan.OptiScalerDLSSSpoof && optiBundle != nil && optiBundle.FakeNVAPIINI != "" {
		out = append(out, plannedINI{
			filename:     "fakenvapi.ini",
			templatePath: optiBundle.FakeNVAPIINI,
		})
	}
	return out, nil
}

func planUsesOptiScaler(files []planner.PlannedFile) bool {
	for _, f := range files {
		if strings.EqualFold(f.Provider, planner.ProviderOptiScaler) {
			return true
		}
	}
	return false
}

func planUsesReShadeAddons(plan planner.Plan) bool {
	if strings.EqualFold(plan.PrimaryProxy.Provider, planner.ProviderReShadeAddon) {
		return true
	}
	for _, f := range plan.ChainedFiles {
		if strings.EqualFold(f.Provider, planner.ProviderReShadeAddon) || f.Role == planner.RoleAddon {
			return true
		}
	}
	return false
}

func collectPlannedDLLs(plan planner.Plan) []planner.PlannedFile {
	if plan.PrimaryProxy.Filename == "" {
		return nil
	}
	out := make([]planner.PlannedFile, 0, 1+len(plan.ChainedFiles))
	out = append(out, plan.PrimaryProxy)
	out = append(out, plan.ChainedFiles...)
	return out
}

type preparedUserReg struct {
	path               string
	perm               os.FileMode
	patchedContent     string
	writeNeeded        bool
	transitionManifest *UserRegManifest
	finalManifest      *UserRegManifest
	oldRegPath         string
	oldRegEntries      []UserRegEntryBackup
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
		oldRegPath    string
		oldRegEntries []UserRegEntryBackup
		samePrefix    = prevUserReg != nil && filepath.Clean(prevUserReg.Path) == filepath.Clean(regPath)
	)
	if prevUserReg != nil && !samePrefix {
		oldRegPath = prevUserReg.Path
		oldRegEntries = prevUserReg.Entries
		prevUserReg = nil
	}

	hasPrevEntries := prevUserReg != nil && len(prevUserReg.Entries) > 0
	if len(overrides) == 0 && !hasPrevEntries {
		return preparedUserReg{
			path:          regPath,
			oldRegPath:    oldRegPath,
			oldRegEntries: oldRegEntries,
		}, nil
	}

	raw, err := os.ReadFile(regPath)
	if err != nil {
		return preparedUserReg{}, fmt.Errorf("read %s: %w", regPath, err)
	}

	backupFile := "user.reg.bak"
	if prevUserReg != nil && prevUserReg.BackupFile != "" {
		backupFile = prevUserReg.BackupFile
	} else {
		if _, err := copyFileAtomic(regPath, filepath.Join(backupDir, backupFile), regInfo.Mode().Perm()); err != nil {
			return preparedUserReg{}, fmt.Errorf("backup user.reg: %w", err)
		}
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
	transitionEntries := append([]UserRegEntryBackup(nil), finalEntries...)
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
		oldRegPath:         oldRegPath,
		oldRegEntries:      oldRegEntries,
	}, nil
}
