package fetch

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/phergul/solas/internal/inspect"
)

// RenoDXSpec builds an ArtifactSpec for a matched RenoDX .addon64 or .addon32 file,
// honoring optional SOLAS_RENODX_PATH, SOLAS_RENODX_URL, and SOLAS_RENODX_SHA256 overrides.
func RenoDXSpec(addonName, downloadURL, expectedSHA256 string) (ArtifactSpec, error) {
	cleanName, err := validateRenoDXAddonName(addonName)
	if err != nil {
		return ArtifactSpec{}, err
	}

	localPath := strings.TrimSpace(os.Getenv("SOLAS_RENODX_PATH"))
	customURL := strings.TrimSpace(os.Getenv("SOLAS_RENODX_URL"))
	customSHA := strings.TrimSpace(os.Getenv("SOLAS_RENODX_SHA256"))

	url := strings.TrimSpace(downloadURL)
	if customURL != "" {
		url = customURL
	}
	sha := strings.TrimSpace(expectedSHA256)
	if customSHA != "" {
		sha = customSHA
	}

	return ArtifactSpec{
		Name:      cleanName,
		URL:       url,
		SHA256:    sha,
		LocalPath: localPath,
	}, nil
}

// EnsureRenoDX downloads/caches a RenoDX .addon64 or .addon32 binary, verifies SHA256
// (via expected digest or sidecar) and validates its PE binary architecture matches arch.
func (c *Client) EnsureRenoDX(ctx context.Context, spec ArtifactSpec, arch inspect.Arch) (Result, error) {
	nameForExt := strings.TrimSpace(spec.Name)
	if nameForExt == "" {
		nameForExt = strings.TrimSpace(spec.LocalPath)
	}
	extArch := renoDXAddonArch(nameForExt)

	if arch == "" || arch == inspect.ArchUnknown {
		if extArch != "" {
			arch = extArch
		} else {
			arch = inspect.ArchX64
		}
	}
	if extArch != "" && extArch != arch {
		return Result{}, fmt.Errorf("%w: addon %q targets %s but game requires %s", ErrArchMismatch, nameForExt, extArch, arch)
	}

	res, err := c.Ensure(ctx, spec)
	if err != nil {
		return Result{}, err
	}

	if err := verifyPEArchFile(res.Path, arch); err != nil {
		// Evict freshly downloaded invalid/wrong-arch files so the cache is never poisoned.
		if !res.FromCache && strings.TrimSpace(spec.LocalPath) == "" {
			_ = os.Remove(res.Path)
			_ = os.Remove(sidecarPath(res.Path))
		}
		return Result{}, fmt.Errorf("validate RenoDX addon (%s): %w", res.Path, err)
	}

	return res, nil
}

func validateRenoDXAddonName(name string) (string, error) {
	clean, err := validateCacheFilename(name)
	if err != nil {
		return "", err
	}
	if strings.ContainsAny(clean, "*?") {
		return "", fmt.Errorf("unresolved RenoDX addon wildcard %q", name)
	}
	if renoDXAddonArch(clean) == "" {
		return "", fmt.Errorf("RenoDX addon %q must end with .addon64 or .addon32", name)
	}
	return clean, nil
}

func renoDXAddonArch(name string) inspect.Arch {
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
