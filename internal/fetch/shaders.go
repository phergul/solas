package fetch

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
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

	packName := strings.TrimSpace(pack.Name)
	if packName == "" {
		packName = packID
	}

	// Download to a unique temp file before acquiring store locks so GUI reads
	// (ListInstalled) are never stalled during network I/O.
	tmpZip, archiveSHA, err := s.downloadArchiveTemp(ctx, dlURL, "Downloading "+packName)
	if err != nil {
		return ShaderInstallResult{}, err
	}
	defer func() { _ = os.Remove(tmpZip) }()

	s.mu.Lock()
	defer s.mu.Unlock()
	unlock := s.lockStore()
	defer unlock()
	return s.installFromArchiveLocked(ctx, pack, packID, packName, dlURL, tmpZip, archiveSHA)
}

func (s *ShaderStore) lockStore() func() {
	lockPath := filepath.Join(s.Dir, ".solas-shaders.lock")
	unlock, lockErr := config.AcquireFileLock(lockPath)
	if lockErr != nil {
		slog.Warn("failed to acquire shader store lock; continuing unlocked", "path", lockPath, "err", lockErr)
		return func() {}
	}
	return unlock
}

func (s *ShaderStore) installFromArchiveLocked(ctx context.Context, pack catalog.ShaderPack, packID, packName, dlURL, tmpZip, archiveSHA string) (ShaderInstallResult, error) {
	if _, err := EnsureShadersLayout(s.Dir); err != nil {
		return ShaderInstallResult{}, err
	}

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

	ReportProgress(ctx, Progress{
		Stage:         "Extracting " + packName,
		Indeterminate: true,
	})
	extractedFiles, rollbackCommit, cleanupBackup, err := s.extractShaderZipAtomic(tmpZip, pack)
	if err != nil {
		return ShaderInstallResult{}, err
	}
	defer cleanupBackup()

	installed := InstalledShaderPack{
		ID:                 packID,
		Name:               packName,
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
	var neededRequired []catalog.ShaderPack
	if !pack.Required {
		manifest, err := s.LoadManifest()
		if err != nil {
			return nil, err
		}
		installedSet := make(map[string]bool, len(manifest.Packs))
		for _, p := range manifest.Packs {
			installedSet[strings.ToLower(p.ID)] = true
		}
		for _, cp := range catalogPacks {
			if !cp.Required || strings.EqualFold(cp.ID, pack.ID) {
				continue
			}
			if installedSet[strings.ToLower(cp.ID)] {
				continue
			}
			neededRequired = append(neededRequired, cp)
			installedSet[strings.ToLower(cp.ID)] = true
		}
	}

	var results []ShaderInstallResult
	for _, cp := range neededRequired {
		res, err := s.Install(ctx, cp)
		if err != nil {
			return results, fmt.Errorf("install required shader pack %s: %w", cp.Name, err)
		}
		results = append(results, res)
	}

	res, err := s.Install(ctx, pack)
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
	unlock := s.lockStore()
	defer unlock()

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
	total := len(installed)
	for i, inst := range installed {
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
		packCtx := WithProgressPrefix(ctx, fmt.Sprintf("Updating shaders (%d/%d)", i+1, total))
		res, err := s.Install(packCtx, pack)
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

func (s *ShaderStore) downloadArchiveTemp(ctx context.Context, rawURL, progressStage string) (string, string, error) {
	limit := s.MaxBytes
	if limit <= 0 {
		limit = maxShaderArchiveBytes
	}
	slog.Info("downloading shader pack", "url", rawURL)
	tmpName, sha, _, err := streamDownloadToTemp(ctx, s.HTTPClient, s.UserAgent, rawURL, s.Dir, ".solas-shader-*.zip", limit, "", progressStage)
	if err != nil {
		return "", "", fmt.Errorf("download shader pack: %w", err)
	}
	return tmpName, sha, nil
}

func (s *ShaderStore) allFilesPresent(files []string) bool {
	if len(files) == 0 {
		return false
	}
	safeCheck := newSafeDirChecker(s.Dir)
	for _, rel := range files {
		if !safeCheck.isSafe(rel) {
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
	safeCheck := newSafeDirChecker(s.Dir)

	for _, rel := range files {
		if !safeCheck.isSafe(rel) {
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
