package apply

import (
	"cmp"
	"crypto/rand"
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

	"github.com/phergul/solas/internal/fetch"
	"github.com/phergul/solas/internal/planner"
)

type fileStager struct {
	targetRoot            *os.Root
	backupFilesDir        string
	prevByRel             map[string]ManifestFile
	activeSet             map[string]bool
	createdBackupFiles    []string
	supersededBackupFiles []string
}

func newFileStager(targetRoot *os.Root, backupFilesDir string, prevByRel map[string]ManifestFile, capacity int) *fileStager {
	return &fileStager{
		targetRoot:     targetRoot,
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

func (s *fileStager) trackSupersededBackup(path string) {
	if path != "" {
		s.supersededBackupFiles = append(s.supersededBackupFiles, path)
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

type cachedTargetHash struct {
	sha256  string
	size    int64
	modTime time.Time
}

func (s *fileStager) stageFile(relPath, provider, role string, isPatch, mutable bool) (ManifestFile, cachedTargetHash, error) {
	normRel, err := validateRelPath(relPath)
	if err != nil {
		return ManifestFile{}, cachedTargetHash{}, err
	}
	s.activeSet[normRel] = true

	if prev, ok := s.prevByRel[normRel]; ok {
		prev.RelPath = normRel
		prev.Provider = provider
		prev.Role = role
		prev.Mutable = mutable
		var cached cachedTargetHash
		if !mutable && prev.AppliedSHA256 != "" {
			updated, hashInfo, err := s.refreshDriftedBackup(prev)
			if err != nil {
				return ManifestFile{}, cachedTargetHash{}, err
			}
			prev = updated
			cached = hashInfo
		}
		return prev, cached, nil
	}

	fi, exists, statErr := rootStatExisting(s.targetRoot, normRel)
	if statErr != nil {
		return ManifestFile{}, cachedTargetHash{}, fmt.Errorf("stat target file %s: %w", normRel, statErr)
	}
	if !exists {
		return ManifestFile{
			RelPath:  normRel,
			Action:   ActionCreated,
			Provider: provider,
			Role:     role,
			Mutable:  mutable,
		}, cachedTargetHash{}, nil
	}
	if fi.IsDir() {
		return ManifestFile{}, cachedTargetHash{}, fmt.Errorf("target path %s is a directory", normRel)
	}

	backupName := backupFilenameForRelPath(normRel)
	backupDst := filepath.Join(s.backupFilesDir, backupName)
	origSHA, copyErr := rootCopyToHostAtomic(s.targetRoot, normRel, backupDst, fi.Mode().Perm())
	if copyErr != nil {
		return ManifestFile{}, cachedTargetHash{}, fmt.Errorf("backup original %s: %w", normRel, copyErr)
	}
	s.createdBackupFiles = append(s.createdBackupFiles, backupDst)
	action := ActionReplaced
	if isPatch {
		action = ActionPatched
	}
	return ManifestFile{
		RelPath:        normRel,
		Action:         action,
		Provider:       provider,
		Role:           role,
		Mutable:        mutable,
		BackupFile:     backupName,
		OriginalSHA256: origSHA,
		OriginalMode:   fi.Mode().Perm(),
	}, cachedTargetHash{sha256: origSHA, size: fi.Size(), modTime: fi.ModTime()}, nil
}

// refreshDriftedBackup preserves a Steam-updated or newly-added game file on disk before
// re-applying over a drifted deployment so a later Restore recovers the updated game original.
func (s *fileStager) refreshDriftedBackup(prev ManifestFile) (ManifestFile, cachedTargetHash, error) {
	fi, exists, statErr := rootStatExisting(s.targetRoot, prev.RelPath)
	if statErr != nil {
		return ManifestFile{}, cachedTargetHash{}, fmt.Errorf("stat target file %s: %w", prev.RelPath, statErr)
	}
	if !exists {
		return prev, cachedTargetHash{}, nil
	}
	if fi.IsDir() {
		return ManifestFile{}, cachedTargetHash{}, fmt.Errorf("target path %s is a directory", prev.RelPath)
	}

	dstSHA, hashErr := rootSHA256File(s.targetRoot, prev.RelPath)
	if hashErr != nil {
		return ManifestFile{}, cachedTargetHash{}, fmt.Errorf("hash target file %s: %w", prev.RelPath, hashErr)
	}
	cached := cachedTargetHash{
		sha256:  dstSHA,
		size:    fi.Size(),
		modTime: fi.ModTime(),
	}
	if strings.EqualFold(dstSHA, prev.AppliedSHA256) {
		return prev, cached, nil
	}
	if prev.Action == ActionReplaced && prev.OriginalSHA256 != "" && strings.EqualFold(dstSHA, prev.OriginalSHA256) {
		return prev, cached, nil
	}

	oldBackupName := prev.BackupFile
	backupName := ""
	if oldBackupName == "" {
		candidate := backupFilenameForRelPath(prev.RelPath)
		if _, err := os.Stat(filepath.Join(s.backupFilesDir, candidate)); errors.Is(err, os.ErrNotExist) {
			backupName = candidate
		}
	}
	if backupName == "" {
		var err error
		backupName, err = uniqueBackupFilename(s.backupFilesDir, backupFilenameForRelPath(prev.RelPath))
		if err != nil {
			return ManifestFile{}, cachedTargetHash{}, fmt.Errorf("refresh backup for %s: %w", prev.RelPath, err)
		}
	}
	backupDst := filepath.Join(s.backupFilesDir, backupName)
	newOrigSHA, copyErr := rootCopyToHostAtomic(s.targetRoot, prev.RelPath, backupDst, fi.Mode().Perm())
	if copyErr != nil {
		return ManifestFile{}, cachedTargetHash{}, fmt.Errorf("refresh backup for %s: %w", prev.RelPath, copyErr)
	}
	if newOrigSHA != dstSHA {
		cached = cachedTargetHash{}
	}
	s.trackBackup(backupDst)
	if oldBackupName != "" && oldBackupName != backupName {
		s.trackSupersededBackup(filepath.Join(s.backupFilesDir, oldBackupName))
	}
	prev.Action = ActionReplaced
	prev.BackupFile = backupName
	prev.OriginalSHA256 = newOrigSHA
	prev.OriginalMode = fi.Mode().Perm()
	return prev, cached, nil
}

func uniqueBackupFilename(dir, baseName string) (string, error) {
	var rnd [8]byte
	for range 32 {
		if _, err := rand.Read(rnd[:]); err != nil {
			return "", fmt.Errorf("generate backup filename: %w", err)
		}
		candidate := "rev_" + hex.EncodeToString(rnd[:]) + "_" + baseName
		if _, err := os.Stat(filepath.Join(dir, candidate)); errors.Is(err, os.ErrNotExist) {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("generate unique backup filename for %s: exhausted attempts", baseName)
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

func (m *Manager) rollbackIfFresh(appID string, prevManifest *Manifest, applyErr error) (ApplyResult, error) {
	if prevManifest == nil {
		slog.Warn("rolling back fresh mod apply after error", "app_id", appID, "err", applyErr)
		if _, rbErr := m.restoreLocked(appID); rbErr != nil {
			slog.Error("rollback after apply failure failed", "app_id", appID, "err", rbErr)
		}
	}
	return ApplyResult{}, applyErr
}

type stagedFile struct {
	resolved   ResolvedFile
	manifest   ManifestFile
	targetHash cachedTargetHash
}

func deployStagedFiles(targetRoot *os.Root, staged []stagedFile, res *ApplyResult) error {
	for i := range staged {
		s := &staged[i]
		rf := s.resolved
		relPath, err := validateRelPath(rf.RelPath)
		if err != nil {
			return fmt.Errorf("deploy %s: %w", rf.RelPath, err)
		}

		if rf.Config != nil {
			if err := deployConfigFile(targetRoot, relPath, rf.Config, &s.manifest, res); err != nil {
				return fmt.Errorf("patch %s: %w", relPath, err)
			}
			continue
		}

		if rf.SrcPath != "" {
			if err := deployCopiedFile(targetRoot, relPath, rf.SrcPath, s.targetHash, &s.manifest, res); err != nil {
				return fmt.Errorf("deploy %s: %w", relPath, err)
			}
			continue
		}

		if err := deployInlineFile(targetRoot, relPath, rf.Content, s.targetHash, &s.manifest, res); err != nil {
			return fmt.Errorf("deploy %s: %w", relPath, err)
		}
	}
	return nil
}

func cachedOrHashTarget(targetRoot *os.Root, relPath string, dstInfo os.FileInfo, cached cachedTargetHash) (string, error) {
	if cached.sha256 != "" && dstInfo.Size() == cached.size && dstInfo.ModTime().Equal(cached.modTime) {
		return cached.sha256, nil
	}
	return rootSHA256File(targetRoot, relPath)
}

func deployCopiedFile(targetRoot *os.Root, relPath, srcPath string, cached cachedTargetHash, manifest *ManifestFile, res *ApplyResult) error {
	// Skip pre-hashing when destination is missing or its size differs from source.
	dstInfo, exists, dstErr := rootStatExisting(targetRoot, relPath)
	if dstErr != nil {
		return dstErr
	}
	if exists && !dstInfo.IsDir() {
		if srcInfo, srcErr := os.Stat(srcPath); srcErr == nil && srcInfo.Size() == dstInfo.Size() {
			srcSHA, hashErr := fetch.SHA256File(srcPath)
			if hashErr != nil {
				return fmt.Errorf("hash resolved artifact %s: %w", srcPath, hashErr)
			}
			if existingSHA, err := cachedOrHashTarget(targetRoot, relPath, dstInfo, cached); err == nil && existingSHA == srcSHA {
				manifest.AppliedSHA256 = existingSHA
				res.DeployedFiles = append(res.DeployedFiles, relPath)
				return nil
			}
		}
	}

	appliedSHA, err := rootCopyFromHostAtomic(srcPath, targetRoot, relPath, 0o644)
	if err != nil {
		return err
	}
	manifest.AppliedSHA256 = appliedSHA
	res.DeployedFiles = append(res.DeployedFiles, relPath)
	res.Changed = true
	return nil
}

func deployInlineFile(targetRoot *os.Root, relPath string, content []byte, cached cachedTargetHash, manifest *ManifestFile, res *ApplyResult) error {
	sum := sha256.Sum256(content)
	wantSHA := hex.EncodeToString(sum[:])

	dstInfo, exists, dstErr := rootStatExisting(targetRoot, relPath)
	if dstErr != nil {
		return dstErr
	}
	if exists && !dstInfo.IsDir() && dstInfo.Size() == int64(len(content)) {
		if existingSHA, err := cachedOrHashTarget(targetRoot, relPath, dstInfo, cached); err == nil && existingSHA == wantSHA {
			manifest.AppliedSHA256 = existingSHA
			res.DeployedFiles = append(res.DeployedFiles, relPath)
			return nil
		}
	}

	appliedSHA, err := rootWriteBytesAtomic(targetRoot, relPath, content, 0o644)
	if err != nil {
		return err
	}
	manifest.AppliedSHA256 = appliedSHA
	res.DeployedFiles = append(res.DeployedFiles, relPath)
	res.Changed = true
	return nil
}

func deployConfigFile(targetRoot *os.Root, relPath string, cfg *ConfigPatch, manifest *ManifestFile, res *ApplyResult) error {
	var existing string
	perm := os.FileMode(0o644)
	fileExisted := false
	fi, exists, statErr := rootStatExisting(targetRoot, relPath)
	if statErr != nil {
		return fmt.Errorf("stat %s: %w", relPath, statErr)
	}
	if exists {
		if fi.IsDir() {
			return fmt.Errorf("target path %s is a directory", relPath)
		}
		raw, readErr := targetRoot.ReadFile(relPath)
		if readErr != nil {
			return fmt.Errorf("read %s: %w", relPath, readErr)
		}
		existing = string(raw)
		perm = fi.Mode().Perm()
		fileExisted = true
	} else if cfg.TemplatePath != "" {
		raw, readErr := os.ReadFile(cfg.TemplatePath)
		if readErr != nil {
			return fmt.Errorf("read template %s: %w", cfg.TemplatePath, readErr)
		}
		existing = string(raw)
	}

	var (
		patched string
		changed bool
	)
	switch cfg.Format {
	case ConfigINI, "":
		patched, changed = PatchINIContent(existing, cfg.Settings)
	case ConfigTemplateOnly:
		patched, changed = existing, false
	default:
		return fmt.Errorf("unsupported config format %q", cfg.Format)
	}

	finalBytes := []byte(patched)
	if !fileExisted || changed {
		appliedSHA, writeErr := rootWriteBytesAtomic(targetRoot, relPath, finalBytes, perm)
		if writeErr != nil {
			return fmt.Errorf("write %s: %w", relPath, writeErr)
		}
		manifest.AppliedSHA256 = appliedSHA
		res.Changed = true
	} else {
		sum := sha256.Sum256(finalBytes)
		manifest.AppliedSHA256 = hex.EncodeToString(sum[:])
	}
	res.PatchedINIs = append(res.PatchedINIs, relPath)
	return nil
}

func collectStagedManifestFiles(staged []stagedFile) []ManifestFile {
	out := make([]ManifestFile, len(staged))
	for i, s := range staged {
		out[i] = s.manifest
	}
	return out
}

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
