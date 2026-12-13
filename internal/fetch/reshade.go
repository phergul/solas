package fetch

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"debug/pe"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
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

	var name string
	if ver != "" {
		if addon {
			name = fmt.Sprintf("ReShade_Setup_%s_Addon.exe", ver)
		} else {
			name = fmt.Sprintf("ReShade_Setup_%s.exe", ver)
		}
	} else if customURL != "" {
		name = path.Base(customURL)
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
			return Result{}, err
		}
		return archiveRes, nil
	}

	dllName := ReShadeDLLName(arch)
	prefix := archiveRes.SHA256
	if len(prefix) > 16 {
		prefix = prefix[:16]
	}
	extractedPath := filepath.Join(c.CacheDir, "extracted", prefix+"-"+dllName)

	if fi, statErr := os.Stat(extractedPath); statErr == nil && !fi.IsDir() && fi.Size() > 0 {
		if actual, hashErr := SHA256File(extractedPath); hashErr == nil {
			if sidecar, ok := readSidecarSHA256(extractedPath); !ok || sidecar == actual {
				if verifyPEArchFile(extractedPath, arch) == nil {
					return Result{
						Path:      extractedPath,
						SHA256:    actual,
						FromCache: archiveRes.FromCache,
					}, nil
				}
			}
		}
	}

	dllSHA, err := ExtractReShadeDLL(archiveRes.Path, arch, extractedPath)
	if err != nil {
		return Result{}, err
	}
	_ = writeSidecarSHA256(extractedPath, dllSHA)

	return Result{
		Path:      extractedPath,
		SHA256:    dllSHA,
		FromCache: archiveRes.FromCache,
	}, nil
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

func zipEntryBaseName(name string) string {
	normalized := strings.ReplaceAll(name, `\`, "/")
	return path.Base(normalized)
}

// extractReaderAtomic streams r into a temp file beside destPath while computing SHA256,
// optionally verifies PE architecture directly on the temp file, and atomically renames to destPath.
func extractReaderAtomic(r io.Reader, entryName, destPath string, limit int64, verifyArch *inspect.Arch) (string, error) {
	if err := os.MkdirAll(filepath.Dir(destPath), 0o755); err != nil {
		return "", fmt.Errorf("create extract directory: %w", err)
	}

	tmp, err := os.CreateTemp(filepath.Dir(destPath), ".solas-extract-*.tmp")
	if err != nil {
		return "", fmt.Errorf("create temp extract file: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()

	hasher := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, hasher), io.LimitReader(r, limit+1))
	if err != nil {
		_ = tmp.Close()
		return "", err
	}
	if n > limit {
		_ = tmp.Close()
		return "", fmt.Errorf("entry %s exceeds size limit of %d bytes", entryName, limit)
	}
	if n == 0 {
		_ = tmp.Close()
		return "", fmt.Errorf("entry %s is empty", entryName)
	}

	if verifyArch != nil {
		pf, peErr := pe.NewFile(tmp)
		if peErr != nil {
			_ = tmp.Close()
			return "", fmt.Errorf("invalid PE binary: %w", peErr)
		}
		if archErr := checkPEMachine(pf.FileHeader.Machine, *verifyArch); archErr != nil {
			_ = tmp.Close()
			return "", archErr
		}
	}

	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		return "", err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	if err := os.Rename(tmpName, destPath); err != nil {
		return "", err
	}
	cleanup = false
	return hex.EncodeToString(hasher.Sum(nil)), nil
}

func verifyPEArchFile(path string, want inspect.Arch) error {
	f, err := pe.Open(path)
	if err != nil {
		return fmt.Errorf("invalid PE binary %s: %w", path, err)
	}
	defer f.Close()
	return checkPEMachine(f.FileHeader.Machine, want)
}

func checkPEMachine(machine uint16, want inspect.Arch) error {
	var got inspect.Arch
	switch machine {
	case pe.IMAGE_FILE_MACHINE_AMD64:
		got = inspect.ArchX64
	case pe.IMAGE_FILE_MACHINE_I386:
		got = inspect.ArchX86
	case pe.IMAGE_FILE_MACHINE_ARM64:
		got = inspect.ArchARM64
	default:
		got = inspect.ArchUnknown
	}
	if want != "" && want != inspect.ArchUnknown && got != want {
		return fmt.Errorf("%w: got %s want %s", ErrArchMismatch, got, want)
	}
	return nil
}
