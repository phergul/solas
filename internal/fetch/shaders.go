package fetch

import (
	"archive/zip"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/phergul/solas/internal/catalog"
	"github.com/phergul/solas/internal/config"
)

const (
	shaderManifestVersion      = 1
	shaderManifestFilename     = "installed.json"
	maxShaderArchiveBytes      = 256 << 20 // 256 MiB cap for downloaded shader zip
	maxShaderFileBytes         = 64 << 20  // 64 MiB cap per extracted file
	maxShaderTotalExtractBytes = 512 << 20 // 512 MiB total extracted per pack
	maxShaderExtractFiles      = 4096
)

var (
	// ErrShaderPackNotInstalled indicates the requested shader pack ID is not installed.
	ErrShaderPackNotInstalled = errors.New("shader pack is not installed")
	// ErrInvalidShaderArchive indicates a downloaded shader pack archive is unsafe or contains no shaders.
	ErrInvalidShaderArchive = errors.New("invalid shader pack archive")
)

// InstalledShaderPack records a shader pack installed under ~/.local/share/solas/shaders/.
type InstalledShaderPack struct {
	ID                 string    `json:"id"`
	Name               string    `json:"name"`
	DownloadURL        string    `json:"download_url"`
	InstallPath        string    `json:"install_path,omitempty"`
	TextureInstallPath string    `json:"texture_install_path,omitempty"`
	EffectFiles        []string  `json:"effect_files,omitempty"`
	DenyEffectFiles    []string  `json:"deny_effect_files,omitempty"`
	InstalledAt        time.Time `json:"installed_at,omitzero"`
	ArchiveSHA256      string    `json:"archive_sha256,omitempty"`
	Files              []string  `json:"files,omitempty"`
}

// ShaderManifest persists installed shader pack metadata and file ownership in installed.json.
type ShaderManifest struct {
	Version int                   `json:"version"`
	Packs   []InstalledShaderPack `json:"packs,omitempty"`
}

// ShaderInstallResult summarizes installing or updating a single shader pack.
type ShaderInstallResult struct {
	Pack         InstalledShaderPack `json:"pack"`
	Changed      bool                `json:"changed"`
	RemovedFiles int                 `json:"removed_files,omitempty"`
}

// ShaderUpdateSummary summarizes updating all installed shader packs.
type ShaderUpdateSummary struct {
	Updated   []InstalledShaderPack `json:"updated,omitempty"`
	Unchanged []InstalledShaderPack `json:"unchanged,omitempty"`
}

// ShaderStore manages ReShade shader packs inside a shared shaders directory.
type ShaderStore struct {
	Dir        string
	HTTPClient *http.Client
	UserAgent  string
	MaxBytes   int64
	Now        func() time.Time

	mu sync.Mutex
}

// NewShaderStore constructs a ShaderStore rooted at dir.
func NewShaderStore(dir string) *ShaderStore {
	return &ShaderStore{
		Dir:        filepath.Clean(dir),
		HTTPClient: &http.Client{Timeout: 2 * time.Minute},
		UserAgent:  defaultUserAgent,
		MaxBytes:   maxShaderArchiveBytes,
		Now:        time.Now,
	}
}

// DefaultShaderStore opens a ShaderStore rooted at ~/.local/share/solas/shaders.
func DefaultShaderStore() (*ShaderStore, error) {
	dir, err := DefaultShadersDir()
	if err != nil {
		return nil, err
	}
	return NewShaderStore(dir), nil
}

// ManifestPath returns the path to the shader packs manifest (<Dir>/installed.json).
func (s *ShaderStore) ManifestPath() string {
	return filepath.Join(s.Dir, shaderManifestFilename)
}

// LoadManifest reads installed.json from disk, returning an empty manifest when absent.
func (s *ShaderStore) LoadManifest() (ShaderManifest, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loadManifestLocked()
}

// ListInstalled returns all installed shader packs sorted by name.
func (s *ShaderStore) ListInstalled() ([]InstalledShaderPack, error) {
	m, err := s.LoadManifest()
	if err != nil {
		return nil, err
	}
	packs := slices.Clone(m.Packs)
	slices.SortFunc(packs, func(a, b InstalledShaderPack) int {
		return cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return packs, nil
}

// Install downloads and extracts pack into s.Dir, updating installed.json and removing any
// obsolete files from a prior version of the same pack while preserving unrelated files.
func (s *ShaderStore) Install(ctx context.Context, pack catalog.ShaderPack) (ShaderInstallResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	unlock, lockErr := s.lockStore()
	if lockErr == nil {
		defer unlock()
	}
	return s.installLocked(ctx, pack)
}

func (s *ShaderStore) lockStore() (func(), error) {
	return config.AcquireFileLock(filepath.Join(s.Dir, ".solas-shaders.lock"))
}

func (s *ShaderStore) installLocked(ctx context.Context, pack catalog.ShaderPack) (ShaderInstallResult, error) {
	packID := strings.TrimSpace(pack.ID)
	if packID == "" {
		return ShaderInstallResult{}, errors.New("shader pack ID must not be empty")
	}
	dlURL := strings.TrimSpace(pack.DownloadURL)
	if dlURL == "" {
		return ShaderInstallResult{}, fmt.Errorf("%w: shader pack %q has no download URL", ErrMissingSource, packID)
	}
	if _, err := EnsureShadersLayout(s.Dir); err != nil {
		return ShaderInstallResult{}, err
	}

	tmpZip, archiveSHA, err := s.downloadArchiveTemp(ctx, dlURL)
	if err != nil {
		return ShaderInstallResult{}, err
	}
	defer func() { _ = os.Remove(tmpZip) }()

	manifest, err := s.loadManifestLocked()
	if err != nil {
		return ShaderInstallResult{}, err
	}

	var prev *InstalledShaderPack
	prevIdx := -1
	for i := range manifest.Packs {
		if strings.EqualFold(manifest.Packs[i].ID, packID) {
			prev = &manifest.Packs[i]
			prevIdx = i
			break
		}
	}

	normInstallPath := catalog.NormalizeShaderSubdir(pack.InstallPath, "shaders")
	normTexPath := catalog.NormalizeShaderSubdir(pack.TextureInstallPath, "textures")

	// Skip extraction when the exact same archive and layout filters are already installed
	// and all owned files exist.
	if prev != nil && prev.ArchiveSHA256 != "" && prev.ArchiveSHA256 == archiveSHA &&
		prev.InstallPath == normInstallPath &&
		prev.TextureInstallPath == normTexPath &&
		slices.Equal(prev.EffectFiles, pack.EffectFiles) &&
		slices.Equal(prev.DenyEffectFiles, pack.DenyEffectFiles) &&
		s.allFilesPresent(prev.Files) {
		return ShaderInstallResult{
			Pack:    *prev,
			Changed: false,
		}, nil
	}

	extractedFiles, rollbackCommit, cleanupBackup, err := s.extractShaderZipAtomic(tmpZip, pack)
	if err != nil {
		return ShaderInstallResult{}, err
	}
	defer cleanupBackup()

	name := strings.TrimSpace(pack.Name)
	if name == "" {
		name = packID
	}
	installed := InstalledShaderPack{
		ID:                 packID,
		Name:               name,
		DownloadURL:        dlURL,
		InstallPath:        normInstallPath,
		TextureInstallPath: normTexPath,
		EffectFiles:        slices.Clone(pack.EffectFiles),
		DenyEffectFiles:    slices.Clone(pack.DenyEffectFiles),
		InstalledAt:        s.now().UTC(),
		ArchiveSHA256:      archiveSHA,
		Files:              extractedFiles,
	}

	// Compute obsolete files from prior version that are no longer in this pack or any other pack.
	// Use exact path casing on Linux so case-only renames remove the old file cleanly.
	var obsolete []string
	if prev != nil {
		newSet := make(map[string]bool, len(extractedFiles))
		for _, f := range extractedFiles {
			newSet[f] = true
		}
		otherOwned := ownedByOtherPacks(manifest.Packs, packID)
		for _, oldFile := range prev.Files {
			if !newSet[oldFile] && !otherOwned[oldFile] {
				obsolete = append(obsolete, oldFile)
			}
		}
	}

	if prevIdx >= 0 {
		manifest.Packs[prevIdx] = installed
	} else {
		manifest.Packs = append(manifest.Packs, installed)
	}
	if err := s.saveManifestLocked(manifest); err != nil {
		rollbackCommit()
		return ShaderInstallResult{}, err
	}

	removedCount := s.removeRelativeFiles(obsolete)
	slog.Info("installed shader pack",
		"id", installed.ID,
		"name", installed.Name,
		"files", len(installed.Files),
		"removed_obsolete", removedCount,
		"sha256", archiveSHA[:min(12, len(archiveSHA))],
	)

	return ShaderInstallResult{
		Pack:         installed,
		Changed:      true,
		RemovedFiles: removedCount,
	}, nil
}

// InstallWithRequired ensures any Required shader packs (such as Standard effects providing
// ReShade.fxh) are installed before installing pack.
func (s *ShaderStore) InstallWithRequired(ctx context.Context, pack catalog.ShaderPack, catalogPacks []catalog.ShaderPack) ([]ShaderInstallResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	unlock, lockErr := s.lockStore()
	if lockErr == nil {
		defer unlock()
	}

	manifest, err := s.loadManifestLocked()
	if err != nil {
		return nil, err
	}
	installedSet := make(map[string]bool, len(manifest.Packs))
	for _, p := range manifest.Packs {
		installedSet[strings.ToLower(p.ID)] = true
	}

	var results []ShaderInstallResult
	if !pack.Required {
		for _, cp := range catalogPacks {
			if !cp.Required || strings.EqualFold(cp.ID, pack.ID) {
				continue
			}
			if installedSet[strings.ToLower(cp.ID)] {
				continue
			}
			res, err := s.installLocked(ctx, cp)
			if err != nil {
				return results, fmt.Errorf("install required shader pack %s: %w", cp.Name, err)
			}
			results = append(results, res)
			installedSet[strings.ToLower(cp.ID)] = true
		}
	}

	res, err := s.installLocked(ctx, pack)
	if err != nil {
		return results, err
	}
	results = append(results, res)
	return results, nil
}

// Remove deletes all files exclusively owned by packID and removes it from installed.json.
func (s *ShaderStore) Remove(packID string) (int, error) {
	id := strings.TrimSpace(packID)
	if id == "" {
		return 0, fmt.Errorf("%w: empty pack ID", ErrShaderPackNotInstalled)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	unlock, lockErr := s.lockStore()
	if lockErr == nil {
		defer unlock()
	}

	manifest, err := s.loadManifestLocked()
	if err != nil {
		return 0, err
	}

	idx := -1
	for i := range manifest.Packs {
		if strings.EqualFold(manifest.Packs[i].ID, id) {
			idx = i
			break
		}
	}
	if idx < 0 {
		return 0, fmt.Errorf("%w: %s", ErrShaderPackNotInstalled, id)
	}

	target := manifest.Packs[idx]
	otherOwned := ownedByOtherPacks(manifest.Packs, target.ID)

	var toRemove []string
	for _, f := range target.Files {
		if !otherOwned[f] {
			toRemove = append(toRemove, f)
		}
	}

	manifest.Packs = slices.Delete(manifest.Packs, idx, idx+1)
	if err := s.saveManifestLocked(manifest); err != nil {
		return 0, err
	}

	removed := s.removeRelativeFiles(toRemove)
	slog.Info("removed shader pack", "id", target.ID, "name", target.Name, "removed_files", removed)
	return removed, nil
}

// UpdateAll re-downloads all currently installed packs using catalogPacks metadata when available.
func (s *ShaderStore) UpdateAll(ctx context.Context, catalogPacks []catalog.ShaderPack) (ShaderUpdateSummary, error) {
	installed, err := s.ListInstalled()
	if err != nil {
		return ShaderUpdateSummary{}, err
	}
	if len(installed) == 0 {
		return ShaderUpdateSummary{}, nil
	}

	byID := make(map[string]catalog.ShaderPack, len(catalogPacks))
	for _, cp := range catalogPacks {
		byID[strings.ToLower(cp.ID)] = cp
	}

	var summary ShaderUpdateSummary
	var errs []error
	for _, inst := range installed {
		pack, ok := byID[strings.ToLower(inst.ID)]
		if !ok {
			pack = catalog.ShaderPack{
				ID:                 inst.ID,
				Name:               inst.Name,
				DownloadURL:        inst.DownloadURL,
				InstallPath:        inst.InstallPath,
				TextureInstallPath: inst.TextureInstallPath,
				EffectFiles:        slices.Clone(inst.EffectFiles),
				DenyEffectFiles:    slices.Clone(inst.DenyEffectFiles),
			}
		}
		res, err := s.Install(ctx, pack)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", inst.Name, err))
			continue
		}
		if res.Changed {
			summary.Updated = append(summary.Updated, res.Pack)
		} else {
			summary.Unchanged = append(summary.Unchanged, res.Pack)
		}
	}
	return summary, errors.Join(errs...)
}

func (s *ShaderStore) loadManifestLocked() (ShaderManifest, error) {
	p := s.ManifestPath()
	raw, err := os.ReadFile(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ShaderManifest{Version: shaderManifestVersion}, nil
		}
		return ShaderManifest{}, fmt.Errorf("read shader manifest %s: %w", p, err)
	}
	var m ShaderManifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return ShaderManifest{}, fmt.Errorf("parse shader manifest %s: %w", p, err)
	}
	if m.Version == 0 {
		m.Version = shaderManifestVersion
	}
	return m, nil
}

func (s *ShaderStore) saveManifestLocked(m ShaderManifest) error {
	m.Version = shaderManifestVersion
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal shader manifest: %w", err)
	}
	data = append(data, '\n')
	if err := config.WriteFileAtomic(s.ManifestPath(), data, 0o644); err != nil {
		return fmt.Errorf("write shader manifest: %w", err)
	}
	return nil
}

func (s *ShaderStore) downloadArchiveTemp(ctx context.Context, rawURL string) (string, string, error) {
	if err := validateDownloadURL(rawURL); err != nil {
		return "", "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", "", fmt.Errorf("build shader request %s: %w", rawURL, err)
	}
	ua := s.UserAgent
	if ua == "" {
		ua = defaultUserAgent
	}
	req.Header.Set("User-Agent", ua)

	hc := s.HTTPClient
	if hc == nil {
		hc = defaultFetchHTTPClient
	}
	hc = noDowngradeHTTPClient(hc)
	slog.Info("downloading shader pack", "url", rawURL)
	resp, err := hc.Do(req)
	if err != nil {
		return "", "", fmt.Errorf("download shader pack %s: %w", rawURL, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", "", fmt.Errorf("download shader pack %s: HTTP %d", rawURL, resp.StatusCode)
	}

	tmp, err := os.CreateTemp(s.Dir, ".solas-shader-*.zip")
	if err != nil {
		return "", "", fmt.Errorf("create temp shader archive: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()

	limit := s.MaxBytes
	if limit <= 0 {
		limit = maxShaderArchiveBytes
	}

	hasher := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, hasher), io.LimitReader(resp.Body, limit+1))
	if err != nil {
		_ = tmp.Close()
		return "", "", fmt.Errorf("stream shader archive %s: %w", rawURL, err)
	}
	if n > limit {
		_ = tmp.Close()
		return "", "", fmt.Errorf("shader archive %s exceeded size limit of %d bytes", rawURL, limit)
	}
	if n == 0 {
		_ = tmp.Close()
		return "", "", fmt.Errorf("shader archive %s returned empty body", rawURL)
	}
	if err := tmp.Close(); err != nil {
		return "", "", fmt.Errorf("close temp shader archive: %w", err)
	}

	cleanup = false
	return tmpName, hex.EncodeToString(hasher.Sum(nil)), nil
}

func (s *ShaderStore) extractShaderZipAtomic(zipPath string, pack catalog.ShaderPack) (files []string, rollback func(), cleanup func(), err error) {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("%w: open zip: %w", ErrInvalidShaderArchive, err)
	}
	defer zr.Close()

	wrapperPrefix := detectCommonZipRoot(zr.File)
	hasExplicitLayout := zipHasShaderDirs(zr.File, wrapperPrefix)

	allowFX := toLowerNameSet(pack.EffectFiles)
	denyFX := toLowerNameSet(pack.DenyEffectFiles)
	shaderSubdir := catalog.NormalizeShaderSubdir(pack.InstallPath, "shaders")
	textureSubdir := catalog.NormalizeShaderSubdir(pack.TextureInstallPath, "textures")

	type plannedExtract struct {
		file    *zip.File
		relPath string // slash-normalized path under s.Dir (e.g. Shaders/SweetFX/SMAA.fx)
	}

	var planned []plannedExtract
	seenTargets := make(map[string]bool)

	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		if f.Mode()&os.ModeSymlink != 0 {
			return nil, nil, nil, fmt.Errorf("%w: archive contains disallowed symlink %q", ErrInvalidShaderArchive, f.Name)
		}

		cleanEntry, ok := sanitizeZipEntryPath(f.Name)
		if !ok {
			return nil, nil, nil, fmt.Errorf("%w: unsafe archive entry path %q", ErrInvalidShaderArchive, f.Name)
		}

		rel := cleanEntry
		if wrapperPrefix != "" {
			rel = strings.TrimPrefix(rel, wrapperPrefix)
		}
		if rel == "" || hasHiddenSegment(rel) {
			continue
		}

		kind, subRel, matched := classifyShaderEntry(rel, hasExplicitLayout)
		if !matched {
			continue
		}

		if kind == "Shaders" && strings.EqualFold(path.Ext(subRel), ".fx") {
			baseLower := strings.ToLower(path.Base(subRel))
			subLower := strings.ToLower(subRel)
			if len(allowFX) > 0 && !allowFX[baseLower] && !allowFX[subLower] {
				continue
			}
			if denyFX[baseLower] || denyFX[subLower] {
				continue
			}
		}

		var targetRel string
		switch kind {
		case "Shaders":
			if shaderSubdir != "" {
				targetRel = path.Join("Shaders", shaderSubdir, subRel)
			} else {
				targetRel = path.Join("Shaders", subRel)
			}
		case "Textures":
			if textureSubdir != "" {
				targetRel = path.Join("Textures", textureSubdir, subRel)
			} else {
				targetRel = path.Join("Textures", subRel)
			}
		default:
			continue
		}

		if !isSafeUnderDir(s.Dir, targetRel) {
			return nil, nil, nil, fmt.Errorf("%w: resolved path escapes shaders directory: %q", ErrInvalidShaderArchive, targetRel)
		}

		if seenTargets[targetRel] {
			continue
		}
		seenTargets[targetRel] = true

		planned = append(planned, plannedExtract{file: f, relPath: targetRel})
		if len(planned) > maxShaderExtractFiles {
			return nil, nil, nil, fmt.Errorf("%w: archive exceeds file limit of %d", ErrInvalidShaderArchive, maxShaderExtractFiles)
		}
	}

	if len(planned) == 0 {
		return nil, nil, nil, fmt.Errorf("%w: no shader or texture files found in archive for %s", ErrInvalidShaderArchive, pack.Name)
	}

	// Stage all extracted files in a temporary directory first so any mid-archive error
	// or size-limit breach leaves s.Dir completely untouched.
	stageDir, err := os.MkdirTemp(s.Dir, ".solas-stage-*")
	if err != nil {
		return nil, nil, nil, fmt.Errorf("create shader staging directory: %w", err)
	}
	defer func() { _ = os.RemoveAll(stageDir) }()

	var totalWritten int64
	for _, item := range planned {
		stagePath := filepath.Join(stageDir, filepath.FromSlash(item.relPath))
		rc, openErr := item.file.Open()
		if openErr != nil {
			return nil, nil, nil, fmt.Errorf("read %s from archive: %w", item.file.Name, openErr)
		}
		n, writeErr := writeFileStreamAtomic(rc, stagePath, maxShaderFileBytes)
		_ = rc.Close()
		if writeErr != nil {
			return nil, nil, nil, fmt.Errorf("extract %s: %w", item.relPath, writeErr)
		}
		totalWritten += n
		if totalWritten > maxShaderTotalExtractBytes {
			return nil, nil, nil, fmt.Errorf("%w: extracted size exceeded %d bytes", ErrInvalidShaderArchive, maxShaderTotalExtractBytes)
		}
	}

	// Commit staged files into s.Dir while backing up any pre-existing files so we can
	// roll back on rename or manifest persistence failure.
	backupDir, err := os.MkdirTemp(s.Dir, ".solas-backup-*")
	if err != nil {
		return nil, nil, nil, fmt.Errorf("create shader backup directory: %w", err)
	}

	type committedEntry struct {
		relPath    string
		destPath   string
		backupPath string // non-empty if destPath previously existed
	}
	committed := make([]committedEntry, 0, len(planned))
	shadersRoot := filepath.Clean(filepath.Join(s.Dir, "Shaders"))
	texturesRoot := filepath.Clean(filepath.Join(s.Dir, "Textures"))

	rollbackFn := func() {
		for _, c := range slices.Backward(committed) {
			if c.backupPath != "" {
				_ = os.Rename(c.backupPath, c.destPath)
			} else {
				_ = os.Remove(c.destPath)
				pruneEmptyParents(filepath.Dir(c.destPath), shadersRoot, texturesRoot)
			}
		}
	}
	cleanupFn := func() {
		_ = os.RemoveAll(backupDir)
	}

	extracted := make([]string, 0, len(planned))
	for _, item := range planned {
		if !isSafeUnderDir(s.Dir, item.relPath) {
			rollbackFn()
			cleanupFn()
			return nil, nil, nil, fmt.Errorf("%w: resolved path escapes shaders directory: %q", ErrInvalidShaderArchive, item.relPath)
		}
		stagePath := filepath.Join(stageDir, filepath.FromSlash(item.relPath))
		destPath := filepath.Join(s.Dir, filepath.FromSlash(item.relPath))
		if mkErr := os.MkdirAll(filepath.Dir(destPath), 0o755); mkErr != nil {
			rollbackFn()
			cleanupFn()
			return nil, nil, nil, fmt.Errorf("create directory for %s: %w", item.relPath, mkErr)
		}
		// Re-verify symlinks after MkdirAll.
		if !isSafeUnderDir(s.Dir, item.relPath) {
			rollbackFn()
			cleanupFn()
			return nil, nil, nil, fmt.Errorf("%w: resolved path escapes shaders directory: %q", ErrInvalidShaderArchive, item.relPath)
		}

		var backupPath string
		if fi, statErr := os.Lstat(destPath); statErr == nil {
			if fi.Mode()&os.ModeSymlink != 0 {
				rollbackFn()
				cleanupFn()
				return nil, nil, nil, fmt.Errorf("%w: refusing to overwrite symlink at %q", ErrInvalidShaderArchive, item.relPath)
			}
			backupPath = filepath.Join(backupDir, filepath.FromSlash(item.relPath))
			if mkErr := os.MkdirAll(filepath.Dir(backupPath), 0o755); mkErr != nil {
				rollbackFn()
				cleanupFn()
				return nil, nil, nil, fmt.Errorf("create backup directory for %s: %w", item.relPath, mkErr)
			}
			if renErr := os.Rename(destPath, backupPath); renErr != nil {
				rollbackFn()
				cleanupFn()
				return nil, nil, nil, fmt.Errorf("backup existing %s: %w", item.relPath, renErr)
			}
		}
		if renErr := os.Rename(stagePath, destPath); renErr != nil {
			if backupPath != "" {
				_ = os.Rename(backupPath, destPath)
			}
			rollbackFn()
			cleanupFn()
			return nil, nil, nil, fmt.Errorf("commit %s: %w", item.relPath, renErr)
		}
		committed = append(committed, committedEntry{
			relPath:    item.relPath,
			destPath:   destPath,
			backupPath: backupPath,
		})
		extracted = append(extracted, item.relPath)
	}

	slices.Sort(extracted)
	return extracted, rollbackFn, cleanupFn, nil
}

func (s *ShaderStore) allFilesPresent(files []string) bool {
	if len(files) == 0 {
		return false
	}
	for _, rel := range files {
		if !isSafeUnderDir(s.Dir, rel) {
			return false
		}
		fi, err := os.Stat(filepath.Join(s.Dir, filepath.FromSlash(rel)))
		if err != nil || fi.IsDir() {
			return false
		}
	}
	return true
}

func (s *ShaderStore) removeRelativeFiles(files []string) int {
	removed := 0
	shadersRoot := filepath.Clean(filepath.Join(s.Dir, "Shaders"))
	texturesRoot := filepath.Clean(filepath.Join(s.Dir, "Textures"))

	for _, rel := range files {
		if !isSafeUnderDir(s.Dir, rel) {
			continue
		}
		full := filepath.Join(s.Dir, filepath.FromSlash(rel))
		if err := os.Remove(full); err == nil {
			removed++
			pruneEmptyParents(filepath.Dir(full), shadersRoot, texturesRoot)
		}
	}
	return removed
}

func (s *ShaderStore) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func ownedByOtherPacks(packs []InstalledShaderPack, excludeID string) map[string]bool {
	owned := make(map[string]bool)
	for _, p := range packs {
		if strings.EqualFold(p.ID, excludeID) {
			continue
		}
		for _, f := range p.Files {
			owned[f] = true
		}
	}
	return owned
}

func detectCommonZipRoot(files []*zip.File) string {
	var root string
	for _, f := range files {
		if f.FileInfo().IsDir() {
			continue
		}
		clean, ok := sanitizeZipEntryPath(f.Name)
		if !ok || clean == "" {
			continue
		}
		first, _, hasSlash := strings.Cut(clean, "/")
		if !hasSlash || first == "" {
			return ""
		}
		if root == "" {
			root = first + "/"
		} else if root != first+"/" {
			return ""
		}
	}
	return root
}

func zipHasShaderDirs(files []*zip.File, wrapperPrefix string) bool {
	for _, f := range files {
		if f.FileInfo().IsDir() {
			continue
		}
		clean, ok := sanitizeZipEntryPath(f.Name)
		if !ok {
			continue
		}
		rel := strings.TrimPrefix(clean, wrapperPrefix)
		if _, _, matched := classifyExplicitShaderEntry(rel); matched {
			return true
		}
	}
	return false
}

func classifyShaderEntry(rel string, hasExplicitLayout bool) (kind, subRel string, ok bool) {
	if kind, subRel, ok := classifyExplicitShaderEntry(rel); ok {
		return kind, subRel, true
	}
	if hasExplicitLayout {
		return "", "", false
	}
	switch strings.ToLower(path.Ext(rel)) {
	case ".fx", ".fxh":
		return "Shaders", rel, true
	case ".png", ".jpg", ".jpeg", ".dds", ".bmp", ".tga":
		return "Textures", rel, true
	default:
		return "", "", false
	}
}

func classifyExplicitShaderEntry(rel string) (kind, subRel string, ok bool) {
	parts := strings.Split(rel, "/")
	for i := range len(parts) - 1 {
		switch strings.ToLower(parts[i]) {
		case "shaders":
			rest := strings.Join(parts[i+1:], "/")
			if rest != "" {
				return "Shaders", rest, true
			}
		case "textures":
			rest := strings.Join(parts[i+1:], "/")
			if rest != "" {
				return "Textures", rest, true
			}
		}
	}
	return "", "", false
}

func sanitizeZipEntryPath(raw string) (string, bool) {
	norm := strings.ReplaceAll(strings.TrimSpace(raw), `\`, "/")
	if norm == "" || strings.HasPrefix(norm, "/") {
		return "", false
	}
	// Reject Windows drive letters like C:/...
	if len(norm) >= 2 && norm[1] == ':' {
		return "", false
	}
	for seg := range strings.SplitSeq(norm, "/") {
		if seg == ".." {
			return "", false
		}
	}
	cleaned := path.Clean(norm)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") {
		return "", false
	}
	return cleaned, true
}

func hasHiddenSegment(rel string) bool {
	for seg := range strings.SplitSeq(rel, "/") {
		if strings.HasPrefix(seg, ".") {
			return true
		}
	}
	return false
}

func isSafeUnderDir(baseDir, relSlash string) bool {
	cleanBase := filepath.Clean(baseDir)
	full := filepath.Clean(filepath.Join(cleanBase, filepath.FromSlash(relSlash)))
	rel, err := filepath.Rel(cleanBase, full)
	if err != nil {
		return false
	}
	if rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return false
	}

	// Verify symlinks on baseDir and every existing ancestor of full do not escape baseDir.
	realBase, err := filepath.EvalSymlinks(cleanBase)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return true
		}
		return false
	}
	realBase = filepath.Clean(realBase)

	// Walk up from full to find the deepest existing path component and evaluate symlinks there.
	checkPath := full
	for {
		if _, statErr := os.Lstat(checkPath); statErr == nil {
			realCheck, evalErr := filepath.EvalSymlinks(checkPath)
			if evalErr != nil {
				return false
			}
			realRel, relErr := filepath.Rel(realBase, filepath.Clean(realCheck))
			if relErr != nil || realRel == ".." || strings.HasPrefix(realRel, ".."+string(os.PathSeparator)) {
				return false
			}
			break
		}
		parent := filepath.Dir(checkPath)
		if parent == checkPath || parent == cleanBase {
			break
		}
		checkPath = parent
	}
	return true
}

func toLowerNameSet(items []string) map[string]bool {
	if len(items) == 0 {
		return nil
	}
	out := make(map[string]bool, len(items))
	for _, item := range items {
		if trimmed := strings.ToLower(strings.TrimSpace(item)); trimmed != "" {
			out[trimmed] = true
		}
	}
	return out
}

func writeFileStreamAtomic(r io.Reader, destPath string, limit int64) (int64, error) {
	if err := os.MkdirAll(filepath.Dir(destPath), 0o755); err != nil {
		return 0, err
	}
	tmp, err := os.CreateTemp(filepath.Dir(destPath), ".solas-sh-*.tmp")
	if err != nil {
		return 0, err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()

	n, err := io.Copy(tmp, io.LimitReader(r, limit+1))
	if err != nil {
		_ = tmp.Close()
		return 0, err
	}
	if n > limit {
		_ = tmp.Close()
		return 0, fmt.Errorf("file exceeds size limit of %d bytes", limit)
	}
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		return 0, err
	}
	if err := tmp.Close(); err != nil {
		return 0, err
	}
	if err := os.Rename(tmpName, destPath); err != nil {
		return 0, err
	}
	cleanup = false
	return n, nil
}

func pruneEmptyParents(dir string, stopAt ...string) {
	cur := filepath.Clean(dir)
	for {
		for _, stop := range stopAt {
			if cur == filepath.Clean(stop) {
				return
			}
		}
		entries, err := os.ReadDir(cur)
		if err != nil || len(entries) > 0 {
			return
		}
		if err := os.Remove(cur); err != nil {
			return
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return
		}
		cur = parent
	}
}
