package fetch

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/phergul/solas/internal/inspect"
)

// SpecialKSpec returns the ArtifactSpec for a Special K .7z or .zip release archive.
// Environment overrides (SOLAS_SPECIALK_PATH, _URL, _SHA256) take precedence when set.
func SpecialKSpec(version, assetURL, expectedSHA256 string) (ArtifactSpec, error) {
	localPath := strings.TrimSpace(os.Getenv("SOLAS_SPECIALK_PATH"))
	customURL := strings.TrimSpace(os.Getenv("SOLAS_SPECIALK_URL"))
	customSHA := strings.TrimSpace(os.Getenv("SOLAS_SPECIALK_SHA256"))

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
		return ArtifactSpec{}, fmt.Errorf("%w: Special K version or download URL is not specified", ErrMissingSource)
	}
	if ver != "" && !isSafeVersionToken(ver) {
		return ArtifactSpec{}, fmt.Errorf("invalid Special K version %q", version)
	}

	ext := ".7z"
	if strings.HasSuffix(strings.ToLower(urlPathBase(dlURL)), ".zip") {
		ext = ".zip"
	}

	var name string
	switch {
	case ver != "":
		name = fmt.Sprintf("SpecialK_%s%s", ver, ext)
	case dlURL != "":
		base := urlPathBase(dlURL)
		if base == "" || base == "." || base == "/" {
			name = "SpecialK_custom" + ext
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

// SpecialKDLLName returns the expected DLL filename inside a Special K archive for arch.
func SpecialKDLLName(arch inspect.Arch) string {
	if arch == inspect.ArchX86 {
		return "SpecialK32.dll"
	}
	return "SpecialK64.dll"
}

// FindCachedSpecialK looks for an already-cached Special K archive in CacheDir matching version
// (case-insensitive, ignoring optional leading "v").
func (c *Client) FindCachedSpecialK(version string) (string, bool) {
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
		if kind != "Special K" {
			continue
		}
		got := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(ver), "v"))
		if got == want {
			return filepath.Join(c.CacheDir, name), true
		}
	}
	return "", false
}

// EnsureSpecialK downloads/caches a verified Special K .7z (or .zip) release into CacheDir
// and extracts SpecialK64.dll or SpecialK32.dll matching arch.
func (c *Client) EnsureSpecialK(ctx context.Context, spec ArtifactSpec, arch inspect.Arch) (Result, error) {
	if arch == "" || arch == inspect.ArchUnknown {
		arch = inspect.ArchX64
	}

	archiveRes, err := c.Ensure(ctx, spec)
	if err != nil {
		return Result{}, err
	}

	// Allow callers to pass an already-extracted SpecialK DLL directly via LocalPath.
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

	res, err := c.ensureExtractedDLL(archiveRes, SpecialKDLLName(arch), arch, func(destPath string) (string, error) {
		return ExtractSpecialKDLL(archiveRes.Path, arch, destPath)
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

// ExtractSpecialKDLL extracts SpecialK64.dll (x64) or SpecialK32.dll (x86) from a .7z or .zip
// release archive, validates its PE architecture against arch, and writes it atomically to destPath.
func ExtractSpecialKDLL(archivePath string, arch inspect.Arch, destPath string) (string, error) {
	if arch == "" || arch == inspect.ArchUnknown {
		arch = inspect.ArchX64
	}

	entries, closer, err := openArchiveEntries("Special K", archivePath)
	if err != nil {
		return "", err
	}
	defer closer.Close()

	wantName := SpecialKDLLName(arch)
	otherName := "SpecialK32.dll"
	if arch == inspect.ArchX86 {
		otherName = "SpecialK64.dll"
	}

	var matched, fallback []archiveEntry
	var foundOther bool
	for _, e := range entries {
		base := zipEntryBaseName(e.name)
		switch {
		case strings.EqualFold(base, wantName):
			matched = append(matched, e)
		case strings.EqualFold(base, "SpecialK.dll"):
			fallback = append(fallback, e)
		case strings.EqualFold(base, otherName):
			foundOther = true
		}
	}

	candidates := append(sortArchCandidates(matched, arch), sortArchCandidates(fallback, arch)...)
	if len(candidates) == 0 {
		if foundOther {
			return "", fmt.Errorf("%w: %s not found in %s (only %s present)", ErrArchMismatch, wantName, archivePath, otherName)
		}
		return "", fmt.Errorf("%w: %s in %s", ErrNotFoundInArchive, wantName, archivePath)
	}

	var lastErr error
	for _, cand := range candidates {
		sha, extErr := extractArchiveEntryAtomic(cand, archivePath, destPath, maxExtractedDLLCap, &arch)
		if extErr == nil {
			return sha, nil
		}
		lastErr = extErr
		if !errors.Is(extErr, ErrArchMismatch) && !errors.Is(extErr, ErrInvalidPE) {
			return "", extErr
		}
	}
	return "", lastErr
}
