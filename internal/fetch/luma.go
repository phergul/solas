package fetch

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/phergul/solas/internal/inspect"
)

// LumaFile describes one extracted Luma Framework addon, companion upscaler DLL, or shader/asset file.
type LumaFile struct {
	RelPath string // validated relative subpath inside TargetDir
	Path    string // extracted cached file path on disk
	SHA256  string
	Role    string // "addon", "companion", or "asset"
}

// LumaBundle describes the validated extracted files from a Luma Framework .zip release.
type LumaBundle struct {
	Files     []LumaFile
	FromCache bool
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
// validated Luma addons (.addon/.addon64/.addon32) and shader/asset subpaths into destDir,
// stripping bundled ReShade binaries and ReShade.ini.
func (c *Client) EnsureLumaBundle(ctx context.Context, spec ArtifactSpec, arch inspect.Arch, destDir string) (LumaBundle, error) {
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
			evictFreshDownload(archiveRes, spec, err, true)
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

	bundleDir, err := makeTempExtractSubdir(destDir, "luma")
	if err != nil {
		return LumaBundle{}, err
	}

	bundle, err := extractLumaBundleContext(ctx, archiveRes.Path, arch, bundleDir)
	if err != nil {
		_ = os.RemoveAll(bundleDir)
		evictFreshDownload(archiveRes, spec, err, true)
		return LumaBundle{}, err
	}
	bundle.FromCache = archiveRes.FromCache
	return bundle, nil
}
