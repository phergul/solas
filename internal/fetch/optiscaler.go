package fetch

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/phergul/solas/internal/inspect"
)

const maxExtractedINICap = 2 << 20 // 2 MiB cap for extracted INI templates

// OptiScalerBundle describes the extracted OptiScaler main DLL, bundled companion upscaler
// backend DLLs, optional default OptiScaler.ini template, and optional bundled fakenvapi files.
type OptiScalerBundle struct {
	MainDLL       Result
	CompanionDLLs map[string]string // target filename -> extracted file path
	DefaultINI    string            // extracted OptiScaler.ini template path, if present
	FakeNVAPIDLL  string            // extracted nvapi64.dll / fakenvapi.dll path, if present
	FakeNVAPIINI  string            // extracted fakenvapi.ini path, if present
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
	return c.findCachedByKind("OptiScaler", version)
}

// EnsureOptiScaler downloads/caches a verified OptiScaler .7z (or .zip) release into CacheDir
// and extracts OptiScaler.dll into destDir, validating its PE architecture matches arch.
func (c *Client) EnsureOptiScaler(ctx context.Context, spec ArtifactSpec, arch inspect.Arch, destDir string) (Result, error) {
	bundle, err := c.EnsureOptiScalerBundle(ctx, spec, arch, destDir)
	if err != nil {
		return Result{}, err
	}
	return bundle.MainDLL, nil
}

// EnsureOptiScalerBundle downloads/caches a verified OptiScaler .7z (or .zip) release into CacheDir
// and extracts OptiScaler.dll, bundled companion backend DLLs (libxess*, amd_fidelityfx_*),
// the default OptiScaler.ini template, and optional bundled fakenvapi files into destDir.
func (c *Client) EnsureOptiScalerBundle(ctx context.Context, spec ArtifactSpec, arch inspect.Arch, destDir string) (OptiScalerBundle, error) {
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
			evictFreshDownload(archiveRes, spec, err, true)
			return OptiScalerBundle{}, err
		}
		return OptiScalerBundle{MainDLL: archiveRes}, nil
	}

	bundleDir, err := makeTempExtractSubdir(destDir, "optiscaler")
	if err != nil {
		return OptiScalerBundle{}, err
	}

	bundle, err := extractOptiScalerBundleContext(ctx, archiveRes.Path, arch, bundleDir)
	if err != nil {
		_ = os.RemoveAll(bundleDir)
		evictFreshDownload(archiveRes, spec, err, true)
		return OptiScalerBundle{}, err
	}
	bundle.MainDLL.FromCache = archiveRes.FromCache
	return bundle, nil
}
