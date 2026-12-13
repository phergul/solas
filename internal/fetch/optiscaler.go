package fetch

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/bodgit/sevenzip"
	"github.com/phergul/solas/internal/inspect"
)

const maxExtractedINICap = 2 << 20 // 2 MiB cap for extracted INI templates

var sevenZipSignature = []byte{'7', 'z', 0xbc, 0xaf, 0x27, 0x1c}

// OptiScalerBundle describes the extracted OptiScaler main DLL, bundled companion upscaler
// backend DLLs, optional default OptiScaler.ini template, and optional bundled fakenvapi files.
type OptiScalerBundle struct {
	MainDLL       Result
	CompanionDLLs map[string]string // target filename -> extracted file path
	DefaultINI    string            // extracted OptiScaler.ini template path, if present
	FakeNVAPIDLL  string            // extracted nvapi64.dll / fakenvapi.dll path, if present
	FakeNVAPIINI  string            // extracted fakenvapi.ini path, if present
}

type cachedOptiScalerBundle struct {
	MainDLL       string            `json:"main_dll"`
	MainSHA256    string            `json:"main_sha256"`
	Companions    map[string]string `json:"companions,omitempty"` // filename -> sha256
	DefaultINI    string            `json:"default_ini,omitempty"`
	DefaultINISHA string            `json:"default_ini_sha256,omitempty"`
	FakeNVAPIDLL  string            `json:"fakenvapi_dll,omitempty"`
	FakeNVAPISHA  string            `json:"fakenvapi_sha256,omitempty"`
	FakeNVAPIINI  string            `json:"fakenvapi_ini,omitempty"`
	FakeNVAPIISHA string            `json:"fakenvapi_ini_sha256,omitempty"`
}

// OptiScalerSpec returns the ArtifactSpec for an OptiScaler .7z or .zip release.
// Environment overrides (SOLAS_OPTISCALER_PATH, _URL, _SHA256) take precedence when set.
func OptiScalerSpec(version, assetURL, expectedSHA256 string) (ArtifactSpec, error) {
	localPath := strings.TrimSpace(os.Getenv("SOLAS_OPTISCALER_PATH"))
	customURL := strings.TrimSpace(os.Getenv("SOLAS_OPTISCALER_URL"))
	customSHA := strings.TrimSpace(os.Getenv("SOLAS_OPTISCALER_SHA256"))

	dlURL := strings.TrimSpace(assetURL)
	if customURL != "" {
		dlURL = customURL
	}
	sha := strings.TrimSpace(expectedSHA256)
	if customSHA != "" {
		sha = customSHA
	}

	ver := strings.TrimSpace(version)
	if ver == "" && localPath == "" && dlURL == "" {
		return ArtifactSpec{}, fmt.Errorf("%w: OptiScaler version or download URL is not specified", ErrMissingSource)
	}
	if strings.ContainsAny(ver, `/\`) {
		return ArtifactSpec{}, fmt.Errorf("invalid OptiScaler version %q", version)
	}

	ext := ".7z"
	if strings.HasSuffix(strings.ToLower(urlPathBase(dlURL)), ".zip") {
		ext = ".zip"
	}

	var name string
	switch {
	case ver != "":
		name = fmt.Sprintf("OptiScaler_%s%s", ver, ext)
	case dlURL != "":
		base := urlPathBase(dlURL)
		if base == "" || base == "." || base == "/" {
			name = "OptiScaler_custom" + ext
		} else {
			name = base
		}
	}

	return ArtifactSpec{
		Name:      name,
		URL:       dlURL,
		SHA256:    sha,
		LocalPath: localPath,
	}, nil
}

// FindCachedOptiScaler looks for an already-cached OptiScaler archive in CacheDir matching version
// (case-insensitive, ignoring optional leading "v").
func (c *Client) FindCachedOptiScaler(version string) (string, bool) {
	want := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(version), "v"))
	if want == "" {
		return "", false
	}

	summary, err := c.InspectCache()
	if err != nil {
		return "", false
	}
	for _, f := range summary.Files {
		if f.Kind != "OptiScaler" {
			continue
		}
		got := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(f.Version), "v"))
		if got == want {
			return f.Path, true
		}
	}
	return "", false
}

// EnsureOptiScaler downloads/caches a verified OptiScaler .7z (or .zip) release into CacheDir
// and extracts OptiScaler.dll, validating its PE architecture matches arch.
func (c *Client) EnsureOptiScaler(ctx context.Context, spec ArtifactSpec, arch inspect.Arch) (Result, error) {
	bundle, err := c.EnsureOptiScalerBundle(ctx, spec, arch)
	if err != nil {
		return Result{}, err
	}
	return bundle.MainDLL, nil
}

// EnsureOptiScalerBundle downloads/caches a verified OptiScaler .7z (or .zip) release into CacheDir
// and extracts OptiScaler.dll, bundled companion backend DLLs (libxess*, amd_fidelityfx_*),
// the default OptiScaler.ini template, and optional bundled fakenvapi files.
func (c *Client) EnsureOptiScalerBundle(ctx context.Context, spec ArtifactSpec, arch inspect.Arch) (OptiScalerBundle, error) {
	if arch == "" || arch == inspect.ArchUnknown {
		arch = inspect.ArchX64
	}

	archiveRes, err := c.Ensure(ctx, spec)
	if err != nil {
		return OptiScalerBundle{}, err
	}

	// Allow callers to pass an already-extracted OptiScaler DLL directly via LocalPath.
	if strings.HasSuffix(strings.ToLower(archiveRes.Path), ".dll") {
		if err := verifyPEArchFile(archiveRes.Path, arch); err != nil {
			return OptiScalerBundle{}, err
		}
		return OptiScalerBundle{MainDLL: archiveRes}, nil
	}

	prefix := archiveRes.SHA256
	if len(prefix) > 16 {
		prefix = prefix[:16]
	}
	bundleDir := filepath.Join(c.CacheDir, "extracted", fmt.Sprintf("%s-optiscaler-%s", prefix, arch))

	if cached, ok := loadCachedOptiScalerBundle(bundleDir, arch, archiveRes.FromCache); ok {
		return cached, nil
	}

	bundle, err := ExtractOptiScalerBundle(archiveRes.Path, arch, bundleDir)
	if err != nil {
		// Evict freshly downloaded corrupt/invalid archives so the cache is never poisoned.
		// Keep valid archives when the only failure is an arch mismatch (e.g. x86 game vs x64 OptiScaler).
		if !archiveRes.FromCache && strings.TrimSpace(spec.LocalPath) == "" && !errors.Is(err, ErrArchMismatch) {
			_ = os.Remove(archiveRes.Path)
			_ = os.Remove(sidecarPath(archiveRes.Path))
		}
		return OptiScalerBundle{}, err
	}
	bundle.MainDLL.FromCache = archiveRes.FromCache
	return bundle, nil
}

// ExtractOptiScalerDLL extracts OptiScaler.dll (or legacy nvngx.dll) from a .7z or .zip release
// archive, validates its PE architecture against arch, and writes it atomically to destPath.
func ExtractOptiScalerDLL(archivePath string, arch inspect.Arch, destPath string) (string, error) {
	if arch == "" || arch == inspect.ArchUnknown {
		arch = inspect.ArchX64
	}

	entries, closer, err := openOptiScalerArchive(archivePath)
	if err != nil {
		return "", err
	}
	defer closer.Close()

	var candidate *archiveEntry
	for i := range entries {
		base := zipEntryBaseName(entries[i].name)
		if strings.EqualFold(base, "OptiScaler.dll") {
			candidate = &entries[i]
			break
		}
		if candidate == nil && strings.EqualFold(base, "nvngx.dll") {
			candidate = &entries[i]
		}
	}
	if candidate == nil {
		return "", fmt.Errorf("%w: OptiScaler.dll in %s", ErrNotFoundInArchive, archivePath)
	}

	data, err := readArchiveEntryCapped(*candidate, maxExtractedDLLCap)
	if err != nil {
		return "", fmt.Errorf("read %s from %s: %w", candidate.name, archivePath, err)
	}
	if err := verifyPEArchBytes(data, arch); err != nil {
		return "", fmt.Errorf("validate %s from %s: %w", candidate.name, archivePath, err)
	}
	if err := writeFileAtomic(destPath, data, 0o644); err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

// ExtractOptiScalerBundle extracts OptiScaler.dll, bundled companion backend DLLs, the default
// OptiScaler.ini template, and optional bundled fakenvapi files from a .7z or .zip archive into bundleDir.
func ExtractOptiScalerBundle(archivePath string, arch inspect.Arch, bundleDir string) (OptiScalerBundle, error) {
	if arch == "" || arch == inspect.ArchUnknown {
		arch = inspect.ArchX64
	}

	entries, closer, err := openOptiScalerArchive(archivePath)
	if err != nil {
		return OptiScalerBundle{}, err
	}
	defer closer.Close()

	if err := os.MkdirAll(bundleDir, 0o755); err != nil {
		return OptiScalerBundle{}, fmt.Errorf("create bundle directory %s: %w", bundleDir, err)
	}

	var (
		mainEntry       *archiveEntry
		mainFallback    *archiveEntry
		iniEntry        *archiveEntry
		iniFallback     *archiveEntry
		fakeNVAPIEntry  *archiveEntry
		fakeNVAPIFall   *archiveEntry
		fakeNVAPIINI    *archiveEntry
		companionByName = make(map[string]archiveEntry)
	)

	for _, e := range entries {
		base := zipEntryBaseName(e.name)
		lower := strings.ToLower(base)
		switch {
		case lower == "optiscaler.dll":
			if mainEntry == nil || entryDepth(e.name) < entryDepth(mainEntry.name) {
				cp := e
				mainEntry = &cp
			}
		case lower == "nvngx.dll":
			if mainFallback == nil || entryDepth(e.name) < entryDepth(mainFallback.name) {
				cp := e
				mainFallback = &cp
			}
		case lower == "optiscaler.ini":
			if iniEntry == nil || entryDepth(e.name) < entryDepth(iniEntry.name) {
				cp := e
				iniEntry = &cp
			}
		case lower == "nvngx.ini":
			if iniFallback == nil || entryDepth(e.name) < entryDepth(iniFallback.name) {
				cp := e
				iniFallback = &cp
			}
		case lower == "nvapi64.dll":
			if fakeNVAPIEntry == nil || entryDepth(e.name) < entryDepth(fakeNVAPIEntry.name) {
				cp := e
				fakeNVAPIEntry = &cp
			}
		case lower == "fakenvapi.dll":
			if fakeNVAPIFall == nil || entryDepth(e.name) < entryDepth(fakeNVAPIFall.name) {
				cp := e
				fakeNVAPIFall = &cp
			}
		case lower == "fakenvapi.ini":
			if fakeNVAPIINI == nil || entryDepth(e.name) < entryDepth(fakeNVAPIINI.name) {
				cp := e
				fakeNVAPIINI = &cp
			}
		case isOptiScalerCompanionDLL(lower):
			if prev, exists := companionByName[lower]; !exists || entryDepth(e.name) < entryDepth(prev.name) {
				companionByName[lower] = e
			}
		}
	}

	if mainEntry == nil {
		mainEntry = mainFallback
	}
	if mainEntry == nil {
		return OptiScalerBundle{}, fmt.Errorf("%w: OptiScaler.dll in %s", ErrNotFoundInArchive, archivePath)
	}

	mainData, err := readArchiveEntryCapped(*mainEntry, maxExtractedDLLCap)
	if err != nil {
		return OptiScalerBundle{}, fmt.Errorf("read %s from %s: %w", mainEntry.name, archivePath, err)
	}
	if err := verifyPEArchBytes(mainData, arch); err != nil {
		return OptiScalerBundle{}, fmt.Errorf("validate %s from %s: %w", mainEntry.name, archivePath, err)
	}

	mainDst := filepath.Join(bundleDir, "OptiScaler.dll")
	if err := writeFileAtomic(mainDst, mainData, 0o644); err != nil {
		return OptiScalerBundle{}, err
	}
	mainSum := sha256.Sum256(mainData)
	mainSHA := hex.EncodeToString(mainSum[:])

	meta := cachedOptiScalerBundle{
		MainDLL:    "OptiScaler.dll",
		MainSHA256: mainSHA,
	}
	bundle := OptiScalerBundle{
		MainDLL: Result{
			Path:   mainDst,
			SHA256: mainSHA,
		},
	}

	// Extract bundled companion backend DLLs (libxess*, amd_fidelityfx_*).
	for _, entry := range companionByName {
		base := zipEntryBaseName(entry.name)
		if _, err := validateCacheFilename(base); err != nil {
			continue
		}
		data, readErr := readArchiveEntryCapped(entry, maxExtractedDLLCap)
		if readErr != nil {
			return OptiScalerBundle{}, fmt.Errorf("read companion %s from %s: %w", entry.name, archivePath, readErr)
		}
		if verifyPEArchBytes(data, arch) != nil {
			// Skip wrong-architecture companion binaries if an archive ships multi-arch builds.
			continue
		}
		dst := filepath.Join(bundleDir, base)
		if err := writeFileAtomic(dst, data, 0o644); err != nil {
			return OptiScalerBundle{}, err
		}
		sum := sha256.Sum256(data)
		if bundle.CompanionDLLs == nil {
			bundle.CompanionDLLs = make(map[string]string)
		}
		if meta.Companions == nil {
			meta.Companions = make(map[string]string)
		}
		bundle.CompanionDLLs[base] = dst
		meta.Companions[base] = hex.EncodeToString(sum[:])
	}

	// Extract default OptiScaler.ini template if present.
	if iniEntry == nil {
		iniEntry = iniFallback
	}
	if iniEntry != nil {
		data, readErr := readArchiveEntryCapped(*iniEntry, maxExtractedINICap)
		if readErr != nil {
			return OptiScalerBundle{}, fmt.Errorf("read %s from %s: %w", iniEntry.name, archivePath, readErr)
		}
		iniDst := filepath.Join(bundleDir, "OptiScaler.ini")
		if err := writeFileAtomic(iniDst, data, 0o644); err != nil {
			return OptiScalerBundle{}, err
		}
		sum := sha256.Sum256(data)
		bundle.DefaultINI = iniDst
		meta.DefaultINI = "OptiScaler.ini"
		meta.DefaultINISHA = hex.EncodeToString(sum[:])
	}

	// Extract bundled fakenvapi (nvapi64.dll / fakenvapi.dll + fakenvapi.ini) if present.
	if fakeNVAPIEntry == nil {
		fakeNVAPIEntry = fakeNVAPIFall
	}
	if fakeNVAPIEntry != nil {
		data, readErr := readArchiveEntryCapped(*fakeNVAPIEntry, maxExtractedDLLCap)
		if readErr != nil {
			return OptiScalerBundle{}, fmt.Errorf("read %s from %s: %w", fakeNVAPIEntry.name, archivePath, readErr)
		}
		if verifyPEArchBytes(data, arch) == nil {
			nvapiDst := filepath.Join(bundleDir, "nvapi64.dll")
			if err := writeFileAtomic(nvapiDst, data, 0o644); err != nil {
				return OptiScalerBundle{}, err
			}
			sum := sha256.Sum256(data)
			bundle.FakeNVAPIDLL = nvapiDst
			meta.FakeNVAPIDLL = "nvapi64.dll"
			meta.FakeNVAPISHA = hex.EncodeToString(sum[:])
		}
	}
	if fakeNVAPIINI != nil && bundle.FakeNVAPIDLL != "" {
		data, readErr := readArchiveEntryCapped(*fakeNVAPIINI, maxExtractedINICap)
		if readErr != nil {
			return OptiScalerBundle{}, fmt.Errorf("read %s from %s: %w", fakeNVAPIINI.name, archivePath, readErr)
		}
		dst := filepath.Join(bundleDir, "fakenvapi.ini")
		if err := writeFileAtomic(dst, data, 0o644); err != nil {
			return OptiScalerBundle{}, err
		}
		sum := sha256.Sum256(data)
		bundle.FakeNVAPIINI = dst
		meta.FakeNVAPIINI = "fakenvapi.ini"
		meta.FakeNVAPIISHA = hex.EncodeToString(sum[:])
	}

	metaBytes, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return OptiScalerBundle{}, fmt.Errorf("marshal OptiScaler bundle metadata: %w", err)
	}
	metaBytes = append(metaBytes, '\n')
	if err := writeFileAtomic(filepath.Join(bundleDir, ".bundle.json"), metaBytes, 0o644); err != nil {
		return OptiScalerBundle{}, err
	}

	return bundle, nil
}

func loadCachedOptiScalerBundle(bundleDir string, arch inspect.Arch, fromCache bool) (OptiScalerBundle, bool) {
	raw, err := os.ReadFile(filepath.Join(bundleDir, ".bundle.json"))
	if err != nil {
		return OptiScalerBundle{}, false
	}
	var meta cachedOptiScalerBundle
	if err := json.Unmarshal(raw, &meta); err != nil || meta.MainDLL == "" || meta.MainSHA256 == "" {
		return OptiScalerBundle{}, false
	}
	if _, err := validateCacheFilename(meta.MainDLL); err != nil {
		return OptiScalerBundle{}, false
	}

	mainPath := filepath.Join(bundleDir, meta.MainDLL)
	if _, err := VerifySHA256(mainPath, meta.MainSHA256); err != nil {
		return OptiScalerBundle{}, false
	}
	if verifyPEArchFile(mainPath, arch) != nil {
		return OptiScalerBundle{}, false
	}

	bundle := OptiScalerBundle{
		MainDLL: Result{
			Path:      mainPath,
			SHA256:    meta.MainSHA256,
			FromCache: fromCache,
		},
	}

	if len(meta.Companions) > 0 {
		bundle.CompanionDLLs = make(map[string]string, len(meta.Companions))
		for name, wantSHA := range meta.Companions {
			if _, err := validateCacheFilename(name); err != nil {
				return OptiScalerBundle{}, false
			}
			p := filepath.Join(bundleDir, name)
			if _, err := VerifySHA256(p, wantSHA); err != nil {
				return OptiScalerBundle{}, false
			}
			bundle.CompanionDLLs[name] = p
		}
	}

	if meta.DefaultINI != "" {
		if _, err := validateCacheFilename(meta.DefaultINI); err != nil {
			return OptiScalerBundle{}, false
		}
		p := filepath.Join(bundleDir, meta.DefaultINI)
		if _, err := VerifySHA256(p, meta.DefaultINISHA); err != nil {
			return OptiScalerBundle{}, false
		}
		bundle.DefaultINI = p
	}
	if meta.FakeNVAPIDLL != "" {
		if _, err := validateCacheFilename(meta.FakeNVAPIDLL); err != nil {
			return OptiScalerBundle{}, false
		}
		p := filepath.Join(bundleDir, meta.FakeNVAPIDLL)
		if _, err := VerifySHA256(p, meta.FakeNVAPISHA); err != nil {
			return OptiScalerBundle{}, false
		}
		bundle.FakeNVAPIDLL = p
	}
	if meta.FakeNVAPIINI != "" {
		if _, err := validateCacheFilename(meta.FakeNVAPIINI); err != nil {
			return OptiScalerBundle{}, false
		}
		p := filepath.Join(bundleDir, meta.FakeNVAPIINI)
		if _, err := VerifySHA256(p, meta.FakeNVAPIISHA); err != nil {
			return OptiScalerBundle{}, false
		}
		bundle.FakeNVAPIINI = p
	}

	return bundle, true
}

func isOptiScalerCompanionDLL(lowerBase string) bool {
	if !strings.HasSuffix(lowerBase, ".dll") {
		return false
	}
	switch lowerBase {
	case "libxess.dll", "libxess_dx11.dll", "libxess_fg.dll":
		return true
	}
	return strings.HasPrefix(lowerBase, "amd_fidelityfx_")
}

type archiveEntry struct {
	name string
	open func() (io.ReadCloser, error)
}

func openOptiScalerArchive(archivePath string) ([]archiveEntry, io.Closer, error) {
	if isSevenZipArchive(archivePath) {
		zr, err := sevenzip.OpenReader(archivePath)
		if err != nil {
			return nil, nil, fmt.Errorf("open OptiScaler archive %s as 7z: %w", archivePath, err)
		}
		entries := make([]archiveEntry, 0, len(zr.File))
		for _, f := range zr.File {
			if f.FileInfo().IsDir() {
				continue
			}
			file := f
			entries = append(entries, archiveEntry{
				name: file.Name,
				open: file.Open,
			})
		}
		return entries, zr, nil
	}
	if isZipArchive(archivePath) {
		zr, err := zip.OpenReader(archivePath)
		if err != nil {
			return nil, nil, fmt.Errorf("open OptiScaler archive %s as zip: %w", archivePath, err)
		}
		entries := make([]archiveEntry, 0, len(zr.File))
		for _, f := range zr.File {
			if f.FileInfo().IsDir() {
				continue
			}
			file := f
			entries = append(entries, archiveEntry{
				name: file.Name,
				open: file.Open,
			})
		}
		return entries, zr, nil
	}
	return nil, nil, fmt.Errorf("open OptiScaler archive %s: unsupported or corrupt archive format (expected .7z or .zip)", archivePath)
}

func readArchiveEntryCapped(e archiveEntry, limit int64) ([]byte, error) {
	rc, err := e.open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()

	data, err := io.ReadAll(io.LimitReader(rc, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("entry %s exceeds size limit of %d bytes", e.name, limit)
	}
	if len(data) == 0 {
		return nil, fmt.Errorf("entry %s is empty", e.name)
	}
	return data, nil
}

func entryDepth(name string) int {
	norm := strings.Trim(strings.ReplaceAll(name, `\`, "/"), "/")
	if norm == "" {
		return 0
	}
	return strings.Count(norm, "/")
}

func isSevenZipArchive(archivePath string) bool {
	f, err := os.Open(archivePath)
	if err != nil {
		return false
	}
	defer f.Close()

	var hdr [6]byte
	n, err := io.ReadFull(f, hdr[:])
	if err != nil || n < len(sevenZipSignature) {
		return false
	}
	return bytes.Equal(hdr[:], sevenZipSignature)
}

func urlPathBase(rawURL string) string {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return ""
	}
	if u, err := url.Parse(trimmed); err == nil && u.Path != "" {
		return path.Base(u.Path)
	}
	return path.Base(trimmed)
}
