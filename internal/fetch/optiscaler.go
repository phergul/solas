package fetch

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/phergul/solas/internal/config"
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
	if want == "" || c.CacheDir == "" {
		return "", false
	}

	entries, err := os.ReadDir(c.CacheDir)
	if err != nil {
		return "", false
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if strings.HasPrefix(name, ".") || strings.HasSuffix(name, ".sha256") {
			continue
		}
		kind, ver := classifyCachedArtifact(name)
		if kind != "OptiScaler" {
			continue
		}
		got := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(ver), "v"))
		if got == want {
			return filepath.Join(c.CacheDir, name), true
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

	lockPath := filepath.Join(c.CacheDir, ".locks", fmt.Sprintf("bundle-%s-%s.lock", prefix, arch))
	if unlock, lockErr := config.AcquireFileLock(lockPath); lockErr == nil {
		defer unlock()
	}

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

	return extractArchiveEntryAtomic(*candidate, archivePath, destPath, maxExtractedDLLCap, &arch)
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
	if iniEntry == nil {
		iniEntry = iniFallback
	}
	if fakeNVAPIEntry == nil {
		fakeNVAPIEntry = fakeNVAPIFall
	}

	type extractKind uint8
	const (
		kindMain extractKind = iota
		kindCompanion
		kindINI
		kindFakeNVAPI
		kindFakeNVAPIINI
	)
	type plannedExtract struct {
		kind  extractKind
		base  string
		entry archiveEntry
	}

	plan := make([]plannedExtract, 0, 4+len(companionByName))
	plan = append(plan, plannedExtract{kind: kindMain, base: "OptiScaler.dll", entry: *mainEntry})
	for _, entry := range companionByName {
		base := zipEntryBaseName(entry.name)
		if _, err := validateCacheFilename(base); err != nil {
			continue
		}
		plan = append(plan, plannedExtract{kind: kindCompanion, base: base, entry: entry})
	}
	if iniEntry != nil {
		plan = append(plan, plannedExtract{kind: kindINI, base: "OptiScaler.ini", entry: *iniEntry})
	}
	if fakeNVAPIEntry != nil {
		plan = append(plan, plannedExtract{kind: kindFakeNVAPI, base: "nvapi64.dll", entry: *fakeNVAPIEntry})
		if fakeNVAPIINI != nil {
			plan = append(plan, plannedExtract{kind: kindFakeNVAPIINI, base: "fakenvapi.ini", entry: *fakeNVAPIINI})
		}
	}

	// Extract in archive order so solid .7z blocks stream sequentially instead of re-decompressing.
	slices.SortFunc(plan, func(a, b plannedExtract) int {
		return cmp.Compare(a.entry.index, b.entry.index)
	})

	slog.Info("extracting OptiScaler bundle", "archive", archivePath, "arch", arch, "entries", len(plan))

	var (
		meta            cachedOptiScalerBundle
		bundle          OptiScalerBundle
		fakeNVAPIINIDst string
		fakeNVAPIINISHA string
	)

	for _, item := range plan {
		dst := filepath.Join(bundleDir, item.base)
		switch item.kind {
		case kindMain:
			mainSHA, extErr := extractArchiveEntryAtomic(item.entry, archivePath, dst, maxExtractedDLLCap, &arch)
			if extErr != nil {
				return OptiScalerBundle{}, extErr
			}
			meta.MainDLL = item.base
			meta.MainSHA256 = mainSHA
			bundle.MainDLL = Result{
				Path:   dst,
				SHA256: mainSHA,
			}

		case kindCompanion:
			sha, extErr := extractArchiveEntryAtomic(item.entry, archivePath, dst, maxExtractedDLLCap, &arch)
			if extErr != nil {
				// Skip wrong-architecture or non-PE companion binaries if an archive ships multi-arch builds.
				if errors.Is(extErr, ErrArchMismatch) || strings.Contains(extErr.Error(), "invalid PE binary") {
					slog.Debug("skipping OptiScaler companion DLL", "entry", item.entry.name, "reason", extErr)
					continue
				}
				return OptiScalerBundle{}, fmt.Errorf("companion DLL: %w", extErr)
			}
			if bundle.CompanionDLLs == nil {
				bundle.CompanionDLLs = make(map[string]string)
			}
			if meta.Companions == nil {
				meta.Companions = make(map[string]string)
			}
			bundle.CompanionDLLs[item.base] = dst
			meta.Companions[item.base] = sha

		case kindINI:
			sha, extErr := extractArchiveEntryAtomic(item.entry, archivePath, dst, maxExtractedINICap, nil)
			if extErr != nil {
				return OptiScalerBundle{}, extErr
			}
			bundle.DefaultINI = dst
			meta.DefaultINI = item.base
			meta.DefaultINISHA = sha

		case kindFakeNVAPI:
			sha, extErr := extractArchiveEntryAtomic(item.entry, archivePath, dst, maxExtractedDLLCap, &arch)
			if extErr == nil {
				bundle.FakeNVAPIDLL = dst
				meta.FakeNVAPIDLL = item.base
				meta.FakeNVAPISHA = sha
			} else if !errors.Is(extErr, ErrArchMismatch) && !strings.Contains(extErr.Error(), "invalid PE binary") {
				return OptiScalerBundle{}, extErr
			}

		case kindFakeNVAPIINI:
			sha, extErr := extractArchiveEntryAtomic(item.entry, archivePath, dst, maxExtractedINICap, nil)
			if extErr != nil {
				return OptiScalerBundle{}, extErr
			}
			fakeNVAPIINIDst = dst
			fakeNVAPIINISHA = sha
		}
	}

	if fakeNVAPIINIDst != "" {
		if bundle.FakeNVAPIDLL != "" {
			bundle.FakeNVAPIINI = fakeNVAPIINIDst
			meta.FakeNVAPIINI = "fakenvapi.ini"
			meta.FakeNVAPIISHA = fakeNVAPIINISHA
		} else {
			_ = os.Remove(fakeNVAPIINIDst)
		}
	}

	metaBytes, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return OptiScalerBundle{}, fmt.Errorf("marshal OptiScaler bundle metadata: %w", err)
	}
	metaBytes = append(metaBytes, '\n')
	if err := config.WriteFileAtomic(filepath.Join(bundleDir, ".bundle.json"), metaBytes, 0o644); err != nil {
		return OptiScalerBundle{}, err
	}

	slog.Info("extracted OptiScaler bundle", "archive", filepath.Base(archivePath), "companions", len(bundle.CompanionDLLs), "default_ini", bundle.DefaultINI != "", "fakenvapi", bundle.FakeNVAPIDLL != "")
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
	case "libxess.dll", "libxess_dx11.dll", "libxess_fg.dll", "libxell.dll":
		return true
	}
	return strings.HasPrefix(lowerBase, "amd_fidelityfx_")
}
