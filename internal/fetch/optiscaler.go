package fetch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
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
	if ver != "" && !isSafeVersionToken(ver) {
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
			if !archiveRes.FromCache && strings.TrimSpace(spec.LocalPath) == "" && !errors.Is(err, ErrArchMismatch) {
				_ = os.Remove(archiveRes.Path)
				_ = os.Remove(sidecarPath(archiveRes.Path))
			}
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
	} else {
		slog.Warn("failed to acquire OptiScaler bundle lock; continuing unlocked", "path", lockPath, "err", lockErr)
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
