package fetch

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/phergul/solas/internal/inspect"
)

// ReShadeSpec returns the ArtifactSpec for the standard or Addon ReShade installer of version.
// Environment overrides (SOLAS_RESHADE[_ADDON]_PATH, _URL, _SHA256) take precedence when set.
func ReShadeSpec(version string, addon bool) (ArtifactSpec, error) {
	envPrefix := "SOLAS_RESHADE"
	if addon {
		envPrefix = "SOLAS_RESHADE_ADDON"
	}

	localPath := strings.TrimSpace(os.Getenv(envPrefix + "_PATH"))
	customURL := strings.TrimSpace(os.Getenv(envPrefix + "_URL"))
	customSHA := strings.TrimSpace(os.Getenv(envPrefix + "_SHA256"))

	ver := strings.TrimPrefix(strings.TrimSpace(version), "v")
	if ver == "" && localPath == "" && customURL == "" {
		return ArtifactSpec{}, fmt.Errorf("%w: ReShade version is not specified", ErrMissingSource)
	}
	if ver != "" && !isSafeVersionToken(ver) {
		return ArtifactSpec{}, fmt.Errorf("invalid ReShade version %q", version)
	}

	var name string
	if ver != "" {
		if addon {
			name = fmt.Sprintf("ReShade_Setup_%s_Addon.exe", ver)
		} else {
			name = fmt.Sprintf("ReShade_Setup_%s.exe", ver)
		}
	} else if customURL != "" {
		name = urlPathBase(customURL)
		if name == "" || name == "." || name == "/" {
			if addon {
				name = "ReShade_Setup_custom_Addon.exe"
			} else {
				name = "ReShade_Setup_custom.exe"
			}
		}
	}

	spec := ArtifactSpec{
		Name:      name,
		SHA256:    customSHA,
		LocalPath: localPath,
	}
	if customURL != "" {
		spec.URL = customURL
	} else if name != "" {
		spec.URL = "https://reshade.me/downloads/" + name
	}
	return spec, nil
}

// ReShadeDLLName returns the expected DLL filename inside a ReShade archive for arch.
func ReShadeDLLName(arch inspect.Arch) string {
	if arch == inspect.ArchX86 {
		return "ReShade32.dll"
	}
	return "ReShade64.dll"
}

// EnsureReShade fetches/caches the ReShade SFX installer (or uses a pre-extracted DLL)
// and extracts ReShade64.dll or ReShade32.dll for arch using stdlib archive/zip.
func (c *Client) EnsureReShade(ctx context.Context, spec ArtifactSpec, arch inspect.Arch) (Result, error) {
	if arch == "" || arch == inspect.ArchUnknown {
		arch = inspect.ArchX64
	}

	archiveRes, err := c.Ensure(ctx, spec)
	if err != nil {
		return Result{}, err
	}

	// Allow callers to pass an already-extracted ReShade DLL directly via LocalPath.
	if strings.HasSuffix(strings.ToLower(archiveRes.Path), ".dll") {
		if err := verifyPEArchFile(archiveRes.Path, arch); err != nil {
			if !archiveRes.FromCache && strings.TrimSpace(spec.LocalPath) == "" && !errors.Is(err, ErrArchMismatch) {
				_ = os.Remove(archiveRes.Path)
				_ = os.Remove(sidecarPath(archiveRes.Path))
			}
			return Result{}, err
		}
		return archiveRes, nil
	}

	res, err := c.ensureExtractedDLL(archiveRes, ReShadeDLLName(arch), arch, func(destPath string) (string, error) {
		return ExtractReShadeDLL(archiveRes.Path, arch, destPath)
	})
	if err != nil {
		if !archiveRes.FromCache && strings.TrimSpace(spec.LocalPath) == "" && !errors.Is(err, ErrArchMismatch) {
			_ = os.Remove(archiveRes.Path)
			_ = os.Remove(sidecarPath(archiveRes.Path))
		}
		return Result{}, err
	}
	return res, nil
}

// ExtractReShadeDLL extracts ReShade64.dll or ReShade32.dll from a ReShade SFX .exe or .zip
// archive and writes it atomically to destPath, returning its SHA256 hex digest.
func ExtractReShadeDLL(archivePath string, arch inspect.Arch, destPath string) (string, error) {
	if arch == "" || arch == inspect.ArchUnknown {
		arch = inspect.ArchX64
	}

	zr, err := zip.OpenReader(archivePath)
	if err != nil {
		return "", fmt.Errorf("open ReShade archive %s as zip: %w", archivePath, err)
	}
	defer zr.Close()

	wantName := ReShadeDLLName(arch)
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		base := zipEntryBaseName(f.Name)
		if !strings.EqualFold(base, wantName) {
			continue
		}

		rc, err := f.Open()
		if err != nil {
			return "", fmt.Errorf("read %s from %s: %w", f.Name, archivePath, err)
		}
		sha, err := extractReaderAtomic(rc, f.Name, destPath, maxExtractedDLLCap, &arch)
		_ = rc.Close()
		if err != nil {
			return "", fmt.Errorf("extract %s from %s: %w", f.Name, archivePath, err)
		}
		return sha, nil
	}

	return "", fmt.Errorf("%w: %s in %s", ErrNotFoundInArchive, wantName, archivePath)
}
