package fetch

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/phergul/solas/internal/inspect"
)

const (
	defaultD3DCompiler47X64URL    = "https://lutris.net/files/tools/dll/d3dcompiler_47.dll"
	defaultD3DCompiler47X64SHA256 = "e994847e01a6f1e4cbdc5a864616ac262f67ee4f14db194984661a8d927ab7f4"
)

// D3DCompiler47CacheName returns the canonical cache filename for arch.
func D3DCompiler47CacheName(arch inspect.Arch) string {
	if arch == inspect.ArchX86 {
		return "d3dcompiler_47_x86.dll"
	}
	return "d3dcompiler_47_x64.dll"
}

// DefaultD3DCompiler47Spec builds the default ArtifactSpec for d3dcompiler_47.dll,
// honoring optional SOLAS_D3DCOMPILER_47_{X64,X86}_{PATH,URL,SHA256} overrides.
func DefaultD3DCompiler47Spec(arch inspect.Arch) ArtifactSpec {
	envPrefix := "SOLAS_D3DCOMPILER_47_X64"
	if arch == inspect.ArchX86 {
		envPrefix = "SOLAS_D3DCOMPILER_47_X86"
	}

	customURL := strings.TrimSpace(os.Getenv(envPrefix + "_URL"))
	customSHA := strings.TrimSpace(os.Getenv(envPrefix + "_SHA256"))
	customPath := strings.TrimSpace(os.Getenv(envPrefix + "_PATH"))

	spec := ArtifactSpec{
		Name:      D3DCompiler47CacheName(arch),
		URL:       customURL,
		SHA256:    customSHA,
		LocalPath: customPath,
	}
	if arch != inspect.ArchX86 && customURL == "" && customPath == "" {
		spec.URL = defaultD3DCompiler47X64URL
		if customSHA == "" {
			spec.SHA256 = defaultD3DCompiler47X64SHA256
		}
	}
	return spec
}

// EnsureD3DCompiler47 guarantees a verified x64 or x86 d3dcompiler_47.dll is cached and ready.
// Supports both raw PE DLL artifacts and ZIP archives containing d3dcompiler_47.dll.
func (c *Client) EnsureD3DCompiler47(ctx context.Context, spec ArtifactSpec, arch inspect.Arch) (Result, error) {
	if arch == "" || arch == inspect.ArchUnknown {
		arch = inspect.ArchX64
	}
	if strings.TrimSpace(spec.Name) == "" {
		spec.Name = D3DCompiler47CacheName(arch)
	}

	res, err := c.Ensure(ctx, spec)
	if err != nil {
		return Result{}, err
	}

	// If the cached/downloaded artifact is a ZIP (or SFX ZIP), extract the matching arch DLL without double-opening.
	if zr, zipErr := zip.OpenReader(res.Path); zipErr == nil {
		defer zr.Close()

		prefix := res.SHA256
		if len(prefix) > 16 {
			prefix = prefix[:16]
		}
		extractedPath := filepath.Join(c.CacheDir, "extracted", prefix+"-"+D3DCompiler47CacheName(arch))

		if fi, statErr := os.Stat(extractedPath); statErr == nil && !fi.IsDir() && fi.Size() > 0 {
			if actual, hashErr := SHA256File(extractedPath); hashErr == nil {
				if sidecar, ok := readSidecarSHA256(extractedPath); !ok || sidecar == actual {
					if verifyPEArchFile(extractedPath, arch) == nil {
						return Result{
							Path:      extractedPath,
							SHA256:    actual,
							FromCache: res.FromCache,
						}, nil
					}
				}
			}
		}

		dllSHA, err := extractD3DCompiler47FromZipReader(zr, res.Path, arch, extractedPath)
		if err != nil {
			return Result{}, err
		}
		_ = writeSidecarSHA256(extractedPath, dllSHA)

		return Result{
			Path:      extractedPath,
			SHA256:    dllSHA,
			FromCache: res.FromCache,
		}, nil
	}

	// Direct PE DLL: verify architecture matches requested arch.
	if err := verifyPEArchFile(res.Path, arch); err != nil {
		return Result{}, fmt.Errorf("validate d3dcompiler_47.dll (%s): %w", res.Path, err)
	}

	return res, nil
}

// ExtractD3DCompiler47FromZip extracts a d3dcompiler_47.dll entry matching arch from archivePath
// and writes it atomically to destPath, returning its SHA256 hex digest.
func ExtractD3DCompiler47FromZip(archivePath string, arch inspect.Arch, destPath string) (string, error) {
	if arch == "" || arch == inspect.ArchUnknown {
		arch = inspect.ArchX64
	}

	zr, err := zip.OpenReader(archivePath)
	if err != nil {
		return "", fmt.Errorf("open archive %s as zip: %w", archivePath, err)
	}
	defer zr.Close()

	return extractD3DCompiler47FromZipReader(zr, archivePath, arch, destPath)
}

func extractD3DCompiler47FromZipReader(zr *zip.ReadCloser, archivePath string, arch inspect.Arch, destPath string) (string, error) {
	var foundWrongArch bool
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		if !strings.EqualFold(zipEntryBaseName(f.Name), "d3dcompiler_47.dll") {
			continue
		}

		rc, err := f.Open()
		if err != nil {
			return "", fmt.Errorf("read %s from %s: %w", f.Name, archivePath, err)
		}
		sha, err := extractReaderAtomic(rc, f.Name, destPath, maxExtractedDLLCap, &arch)
		_ = rc.Close()
		if err != nil {
			if errors.Is(err, ErrArchMismatch) || strings.Contains(err.Error(), "invalid PE binary") {
				foundWrongArch = true
				continue
			}
			return "", fmt.Errorf("extract %s from %s: %w", f.Name, archivePath, err)
		}
		return sha, nil
	}

	if foundWrongArch {
		return "", fmt.Errorf("%w: no %s d3dcompiler_47.dll found in %s", ErrArchMismatch, arch, archivePath)
	}
	return "", fmt.Errorf("%w: d3dcompiler_47.dll in %s", ErrNotFoundInArchive, archivePath)
}
