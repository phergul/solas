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
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/phergul/solas/internal/config"
	"github.com/phergul/solas/internal/inspect"
)

const (
	maxLumaFiles        = 512
	maxLumaAssetCap     = 64 << 20  // 64 MiB per shader/asset file
	maxLumaBundleBytes  = 256 << 20 // 256 MiB total extracted bundle cap
)

// LumaFile describes one extracted Luma Framework addon or shader/asset file.
type LumaFile struct {
	RelPath string // validated relative subpath inside TargetDir
	Path    string // extracted cached file path on disk
	SHA256  string
	Role    string // "addon" or "asset"
}

// LumaBundle describes the validated extracted files from a Luma Framework .zip release.
type LumaBundle struct {
	Files     []LumaFile
	FromCache bool
}

type cachedLumaBundle struct {
	Files []cachedLumaFile `json:"files"`
}

type cachedLumaFile struct {
	RelPath   string `json:"rel_path"`
	CacheFile string `json:"cache_file"`
	SHA256    string `json:"sha256"`
	Role      string `json:"role"`
}

// LumaSpec returns the ArtifactSpec for a Luma Framework per-game .zip release.
// Environment overrides (SOLAS_LUMA_PATH, _URL, _SHA256) take precedence when set.
func LumaSpec(assetName, downloadURL, expectedSHA256 string) (ArtifactSpec, error) {
	localPath := strings.TrimSpace(os.Getenv("SOLAS_LUMA_PATH"))
	customURL := strings.TrimSpace(os.Getenv("SOLAS_LUMA_URL"))
	customSHA := strings.TrimSpace(os.Getenv("SOLAS_LUMA_SHA256"))

	dlURL := strings.TrimSpace(downloadURL)
	if customURL != "" {
		dlURL = customURL
	}
	sha := strings.TrimSpace(expectedSHA256)
	if customSHA != "" {
		sha = customSHA
	}

	name := strings.TrimSpace(assetName)
	if name == "" && dlURL != "" {
		name = urlPathBase(dlURL)
	}
	if name == "" && localPath != "" {
		name = filepath.Base(localPath)
	}
	if name == "" {
		return ArtifactSpec{}, fmt.Errorf("%w: Luma release archive is not specified", ErrMissingSource)
	}
	cleanName, err := validateCacheFilename(name)
	if err != nil {
		return ArtifactSpec{}, err
	}
	if strings.ContainsAny(cleanName, "*?") {
		return ArtifactSpec{}, fmt.Errorf("unresolved Luma archive wildcard %q", name)
	}

	return ArtifactSpec{
		Name:      cleanName,
		URL:       dlURL,
		SHA256:    sha,
		LocalPath: localPath,
	}, nil
}

// EnsureLumaBundle downloads/caches a Luma release .zip into CacheDir and extracts only
// validated Luma addons (.addon/.addon64/.addon32) and shader/asset subpaths, stripping
// bundled ReShade binaries and ReShade.ini.
func (c *Client) EnsureLumaBundle(ctx context.Context, spec ArtifactSpec, arch inspect.Arch) (LumaBundle, error) {
	if arch == "" || arch == inspect.ArchUnknown {
		arch = inspect.ArchX64
	}

	archiveRes, err := c.Ensure(ctx, spec)
	if err != nil {
		return LumaBundle{}, err
	}

	// Allow callers to pass an already-extracted Luma addon binary directly via LocalPath.
	if isLumaAddonPath(archiveRes.Path) {
		if err := verifyPEArchFile(archiveRes.Path, arch); err != nil {
			if !archiveRes.FromCache && strings.TrimSpace(spec.LocalPath) == "" && !errors.Is(err, ErrArchMismatch) {
				_ = os.Remove(archiveRes.Path)
				_ = os.Remove(sidecarPath(archiveRes.Path))
			}
			return LumaBundle{}, err
		}
		return LumaBundle{
			Files: []LumaFile{
				{
					RelPath: filepath.Base(archiveRes.Path),
					Path:    archiveRes.Path,
					SHA256:  archiveRes.SHA256,
					Role:    "addon",
				},
			},
			FromCache: archiveRes.FromCache,
		}, nil
	}

	prefix := archiveRes.SHA256
	if len(prefix) > 16 {
		prefix = prefix[:16]
	}
	bundleDir := filepath.Join(c.CacheDir, "extracted", fmt.Sprintf("%s-luma-%s", prefix, arch))

	lockPath := filepath.Join(c.CacheDir, ".locks", fmt.Sprintf("luma-%s-%s.lock", prefix, arch))
	if unlock, lockErr := config.AcquireFileLock(lockPath); lockErr == nil {
		defer unlock()
	} else {
		slog.Warn("failed to acquire Luma bundle lock; continuing unlocked", "path", lockPath, "err", lockErr)
	}

	if cached, ok := loadCachedLumaBundle(bundleDir, arch, archiveRes.FromCache); ok {
		return cached, nil
	}

	bundle, err := ExtractLumaBundle(archiveRes.Path, arch, bundleDir)
	if err != nil {
		if !archiveRes.FromCache && strings.TrimSpace(spec.LocalPath) == "" && !errors.Is(err, ErrArchMismatch) {
			_ = os.Remove(archiveRes.Path)
			_ = os.Remove(sidecarPath(archiveRes.Path))
		}
		return LumaBundle{}, err
	}
	bundle.FromCache = archiveRes.FromCache
	return bundle, nil
}

// ExtractLumaBundle extracts Luma addons (.addon/.addon64/.addon32) matching arch and validated
// shader/asset subpaths from a Luma release .zip into bundleDir using stdlib archive/zip.
// Any bundled dxgi.dll, ReShade64.dll, ReShade32.dll, ReShade.ini, or other proxy/executable
// files are stripped so Solas's reshade-addon provider owns ReShade and ReShade.ini.
func ExtractLumaBundle(archivePath string, arch inspect.Arch, bundleDir string) (LumaBundle, error) {
	if arch == "" || arch == inspect.ArchUnknown {
		arch = inspect.ArchX64
	}

	zr, err := zip.OpenReader(archivePath)
	if err != nil {
		return LumaBundle{}, fmt.Errorf("open Luma archive %s as zip: %w", archivePath, err)
	}
	defer zr.Close()

	type rawEntry struct {
		file    *zip.File
		normRel string
	}
	var rawEntries []rawEntry
	for _, f := range zr.File {
		if f.FileInfo().IsDir() || f.Mode()&os.ModeSymlink != 0 {
			continue
		}
		rel, ok := normalizeZipEntryRelPath(f.Name)
		if !ok || isLumaJunkPath(rel) {
			continue
		}
		rawEntries = append(rawEntries, rawEntry{file: f, normRel: rel})
	}

	stripPrefix := detectLumaWrapperPrefix(rawEntries, func(e rawEntry) string { return e.normRel })

	if err := os.MkdirAll(bundleDir, 0o755); err != nil {
		return LumaBundle{}, fmt.Errorf("create Luma bundle directory %s: %w", bundleDir, err)
	}

	var (
		files         []LumaFile
		meta          cachedLumaBundle
		seenRel       = make(map[string]bool)
		addonCount    int
		addonArchErr  error
		totalBytes    int64
	)

	for _, entry := range rawEntries {
		rel := entry.normRel
		if stripPrefix != "" {
			rel = strings.TrimPrefix(rel, stripPrefix)
		}
		rel = config.NormalizeRelPath(rel)
		if rel == "" || isLumaJunkPath(rel) {
			continue
		}

		base := path.Base(rel)
		if isLumaStrippedFile(base) {
			continue
		}

		isAddon := isLumaAddonPath(base)
		if !isAddon {
			if !isLumaAllowedAsset(rel, base) || entry.file.UncompressedSize64 == 0 {
				continue
			}
		}

		lowerRel := strings.ToLower(rel)
		if seenRel[lowerRel] {
			continue
		}
		if len(files) >= maxLumaFiles {
			return LumaBundle{}, fmt.Errorf("Luma archive %s exceeds maximum file count of %d", archivePath, maxLumaFiles)
		}

		if isAddon {
			if extArch := lumaAddonExtArch(base); extArch != "" && extArch != arch {
				if addonArchErr == nil {
					addonArchErr = fmt.Errorf("%w: Luma addon %q targets %s but game requires %s", ErrArchMismatch, rel, extArch, arch)
				}
				continue
			}
		}

		cacheName := flatLumaCacheName(rel)
		dst := filepath.Join(bundleDir, cacheName)

		limit := int64(maxLumaAssetCap)
		var verifyArch *inspect.Arch
		role := "asset"
		if isAddon {
			limit = maxExtractedDLLCap
			verifyArch = &arch
			role = "addon"
		}

		rc, openErr := entry.file.Open()
		if openErr != nil {
			return LumaBundle{}, fmt.Errorf("read %s from %s: %w", entry.file.Name, archivePath, openErr)
		}
		sha, extErr := extractReaderAtomic(rc, entry.file.Name, dst, limit, verifyArch)
		_ = rc.Close()
		if extErr != nil {
			if isAddon && (errors.Is(extErr, ErrArchMismatch) || errors.Is(extErr, ErrInvalidPE)) {
				addonArchErr = extErr
				continue
			}
			return LumaBundle{}, fmt.Errorf("extract %s from %s: %w", entry.file.Name, archivePath, extErr)
		}

		if fi, statErr := os.Stat(dst); statErr == nil {
			totalBytes += fi.Size()
			if totalBytes > maxLumaBundleBytes {
				_ = os.Remove(dst)
				return LumaBundle{}, fmt.Errorf("Luma archive %s exceeds extracted size cap of %d bytes", archivePath, maxLumaBundleBytes)
			}
		}

		seenRel[lowerRel] = true
		if isAddon {
			addonCount++
		}
		files = append(files, LumaFile{
			RelPath: rel,
			Path:    dst,
			SHA256:  sha,
			Role:    role,
		})
		meta.Files = append(meta.Files, cachedLumaFile{
			RelPath:   rel,
			CacheFile: cacheName,
			SHA256:    sha,
			Role:      role,
		})
	}

	if addonCount == 0 {
		if addonArchErr != nil {
			return LumaBundle{}, addonArchErr
		}
		return LumaBundle{}, fmt.Errorf("%w: no Luma .addon/.addon64/.addon32 binary in %s", ErrNotFoundInArchive, archivePath)
	}

	slices.SortFunc(files, func(a, b LumaFile) int {
		if a.Role != b.Role {
			if a.Role == "addon" {
				return -1
			}
			return 1
		}
		return cmp.Compare(strings.ToLower(a.RelPath), strings.ToLower(b.RelPath))
	})
	slices.SortFunc(meta.Files, func(a, b cachedLumaFile) int {
		if a.Role != b.Role {
			if a.Role == "addon" {
				return -1
			}
			return 1
		}
		return cmp.Compare(strings.ToLower(a.RelPath), strings.ToLower(b.RelPath))
	})

	metaBytes, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return LumaBundle{}, fmt.Errorf("marshal Luma bundle metadata: %w", err)
	}
	metaBytes = append(metaBytes, '\n')
	if err := config.WriteFileAtomic(filepath.Join(bundleDir, ".bundle.json"), metaBytes, 0o644); err != nil {
		return LumaBundle{}, err
	}

	slog.Info("extracted Luma bundle", "archive", filepath.Base(archivePath), "addons", addonCount, "files", len(files))
	return LumaBundle{Files: files}, nil
}

func loadCachedLumaBundle(bundleDir string, arch inspect.Arch, fromCache bool) (LumaBundle, bool) {
	raw, err := os.ReadFile(filepath.Join(bundleDir, ".bundle.json"))
	if err != nil {
		return LumaBundle{}, false
	}
	var meta cachedLumaBundle
	if err := json.Unmarshal(raw, &meta); err != nil || len(meta.Files) == 0 {
		return LumaBundle{}, false
	}

	files := make([]LumaFile, 0, len(meta.Files))
	addonCount := 0
	for _, f := range meta.Files {
		normRel := config.NormalizeRelPath(f.RelPath)
		if normRel == "" || f.SHA256 == "" {
			return LumaBundle{}, false
		}
		if _, err := validateCacheFilename(f.CacheFile); err != nil {
			return LumaBundle{}, false
		}
		p := filepath.Join(bundleDir, f.CacheFile)
		if _, err := VerifySHA256(p, f.SHA256); err != nil {
			return LumaBundle{}, false
		}
		if f.Role == "addon" {
			if verifyPEArchFile(p, arch) != nil {
				return LumaBundle{}, false
			}
			addonCount++
		}
		files = append(files, LumaFile{
			RelPath: normRel,
			Path:    p,
			SHA256:  f.SHA256,
			Role:    f.Role,
		})
	}
	if addonCount == 0 {
		return LumaBundle{}, false
	}
	return LumaBundle{Files: files, FromCache: fromCache}, true
}

func normalizeZipEntryRelPath(raw string) (string, bool) {
	s := strings.ReplaceAll(strings.TrimSpace(raw), `\`, "/")
	for strings.HasPrefix(s, "./") {
		s = strings.TrimPrefix(s, "./")
	}
	norm := config.NormalizeRelPath(s)
	return norm, norm != ""
}

func detectLumaWrapperPrefix[T any](entries []T, getRel func(T) string) string {
	if len(entries) == 0 {
		return ""
	}
	var commonTop string
	hasAddonInsideTop := false
	for _, e := range entries {
		rel := getRel(e)
		top, rest, hasSlash := strings.Cut(rel, "/")
		if !hasSlash || top == "" || rest == "" {
			return ""
		}
		if commonTop == "" {
			commonTop = top
		} else if !strings.EqualFold(commonTop, top) {
			return ""
		}
		if !strings.Contains(rest, "/") {
			if isLumaAddonPath(rest) || isLumaStrippedFile(rest) {
				hasAddonInsideTop = true
			}
		}
	}
	if !hasAddonInsideTop {
		return ""
	}
	// Preserve meaningful deployment root directories.
	switch strings.ToLower(commonTop) {
	case "luma", "reshade-shaders", "reshade-addons", "shaders", "textures", "plugins", "data", "bin":
		return ""
	}
	return commonTop + "/"
}

func isLumaJunkPath(rel string) bool {
	for seg := range strings.SplitSeq(rel, "/") {
		lower := strings.ToLower(seg)
		if lower == "__macosx" || lower == ".ds_store" || lower == "thumbs.db" || lower == "desktop.ini" {
			return true
		}
	}
	return false
}

// isLumaStrippedFile identifies bundled ReShade binaries/configs and non-addon executables
// that must never be extracted from a Luma archive.
func isLumaStrippedFile(base string) bool {
	lower := strings.ToLower(strings.TrimSpace(base))
	switch lower {
	case "dxgi.dll", "d3d11.dll", "d3d9.dll", "opengl32.dll",
		"reshade64.dll", "reshade32.dll", "reshade.ini", "reshade.log",
		"d3dcompiler_47.dll":
		return true
	}
	ext := strings.ToLower(path.Ext(lower))
	switch ext {
	case ".dll", ".exe", ".msi", ".bat", ".cmd", ".ps1", ".sh", ".pdb", ".md":
		return true
	}
	if strings.HasPrefix(lower, "readme") || strings.HasPrefix(lower, "license") || strings.HasPrefix(lower, "changelog") {
		return true
	}
	return false
}

func isLumaAddonPath(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	return strings.HasSuffix(lower, ".addon") ||
		strings.HasSuffix(lower, ".addon64") ||
		strings.HasSuffix(lower, ".addon32")
}

func lumaAddonExtArch(name string) inspect.Arch {
	lower := strings.ToLower(strings.TrimSpace(name))
	switch {
	case strings.HasSuffix(lower, ".addon64"):
		return inspect.ArchX64
	case strings.HasSuffix(lower, ".addon32"):
		return inspect.ArchX86
	default:
		return ""
	}
}

func isLumaAllowedAsset(rel, base string) bool {
	// Any non-stripped file inside a validated subpath (e.g. Luma/..., reshade-shaders/...) is allowed.
	if strings.Contains(rel, "/") {
		return true
	}
	// At the target root, allow shader, LUT, texture, and game-specific config files
	// (ReShade.ini and executables/DLLs are already blocked by isLumaStrippedFile).
	switch strings.ToLower(path.Ext(base)) {
	case ".hlsl", ".hlsli", ".fx", ".fxh", ".cso", ".dds", ".png", ".jpg", ".jpeg", ".tga", ".bmp", ".cube", ".lut", ".json", ".ini", ".cfg", ".toml", ".txt":
		return true
	default:
		return false
	}
}

func flatLumaCacheName(rel string) string {
	sum := sha256.Sum256([]byte(rel))
	return hex.EncodeToString(sum[:8]) + "_" + path.Base(rel)
}
