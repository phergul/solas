package fetch

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"debug/pe"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/phergul/solas/internal/inspect"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func newTestClient(t *testing.T, fn roundTripFunc) *Client {
	t.Helper()
	c := NewClient(t.TempDir())
	c.HTTPClient = &http.Client{Transport: fn}
	return c
}

func responseBytes(status int, body []byte) *http.Response {
	return &http.Response{
		StatusCode: status,
		Body:       io.NopCloser(bytes.NewReader(body)),
		Header:     make(http.Header),
	}
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// buildMinimalPE creates a minimal valid x64 or x86 Windows PE binary parseable by debug/pe.
func buildMinimalPE(is64 bool, tag string) []byte {
	const peOffset = 0x80
	var machine uint16 = pe.IMAGE_FILE_MACHINE_I386
	var optMagic uint16 = 0x10b
	var optSize uint16 = 0xe0
	if is64 {
		machine = pe.IMAGE_FILE_MACHINE_AMD64
		optMagic = 0x20b
		optSize = 0xf0
	}

	totalSize := peOffset + 4 + 20 + int(optSize) + len(tag) + 16
	buf := make([]byte, totalSize)

	// DOS header: "MZ" + e_lfanew at 0x3c.
	buf[0] = 'M'
	buf[1] = 'Z'
	binary.LittleEndian.PutUint32(buf[0x3c:0x40], peOffset)

	// PE signature + COFF FileHeader.
	copy(buf[peOffset:], []byte{'P', 'E', 0, 0})
	coff := buf[peOffset+4:]
	binary.LittleEndian.PutUint16(coff[0:2], machine)
	binary.LittleEndian.PutUint16(coff[2:4], 0) // NumberOfSections
	binary.LittleEndian.PutUint16(coff[16:18], optSize)
	binary.LittleEndian.PutUint16(coff[18:20], pe.IMAGE_FILE_DLL|pe.IMAGE_FILE_EXECUTABLE_IMAGE)

	// OptionalHeader magic + NumberOfRvaAndSizes (16 data directories = 128 bytes).
	opt := buf[peOffset+4+20:]
	binary.LittleEndian.PutUint16(opt[0:2], optMagic)
	if is64 {
		binary.LittleEndian.PutUint32(opt[108:112], 16)
	} else {
		binary.LittleEndian.PutUint32(opt[92:96], 16)
	}

	// Embed distinct tag bytes so each fixture has a unique SHA256.
	copy(buf[peOffset+4+20+int(optSize):], []byte(tag))
	return buf
}

// buildSFXZip creates a ZIP archive optionally prefixed with a fake PE stub (like ReShade_Setup_*_Addon.exe).
func buildSFXZip(t *testing.T, prefix []byte, files map[string][]byte) []byte {
	t.Helper()
	var zipBuf bytes.Buffer
	zw := zip.NewWriter(&zipBuf)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("create zip entry %s: %v", name, err)
		}
		if _, err := w.Write(content); err != nil {
			t.Fatalf("write zip entry %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip writer: %v", err)
	}

	out := make([]byte, 0, len(prefix)+zipBuf.Len())
	out = append(out, prefix...)
	out = append(out, zipBuf.Bytes()...)
	return out
}

func TestClientEnsureCacheAndSHA256(t *testing.T) {
	payload := []byte("verified-artifact-payload-v1")
	expectedHash := sha256Hex(payload)
	var hits atomic.Int32

	client := newTestClient(t, func(r *http.Request) (*http.Response, error) {
		hits.Add(1)
		return responseBytes(http.StatusOK, payload), nil
	})

	spec := ArtifactSpec{
		Name:   "artifact.bin",
		URL:    "https://example.invalid/artifact.bin",
		SHA256: expectedHash,
	}

	// First fetch downloads and caches.
	res1, err := client.Ensure(t.Context(), spec)
	if err != nil {
		t.Fatalf("Ensure first call failed: %v", err)
	}
	if res1.FromCache {
		t.Errorf("first call FromCache = true, want false")
	}
	if res1.SHA256 != expectedHash {
		t.Errorf("SHA256 = %s, want %s", res1.SHA256, expectedHash)
	}
	if hits.Load() != 1 {
		t.Errorf("HTTP hits = %d, want 1", hits.Load())
	}

	// Second fetch hits cache without network.
	res2, err := client.Ensure(t.Context(), spec)
	if err != nil {
		t.Fatalf("Ensure second call failed: %v", err)
	}
	if !res2.FromCache {
		t.Errorf("second call FromCache = false, want true")
	}
	if res2.Path != res1.Path {
		t.Errorf("cached Path = %q, want %q", res2.Path, res1.Path)
	}
	if hits.Load() != 1 {
		t.Errorf("HTTP hits after cache hit = %d, want 1", hits.Load())
	}

	// Corrupt cached file -> self-heals via re-download.
	if err := os.WriteFile(res1.Path, []byte("corrupted"), 0o644); err != nil {
		t.Fatalf("corrupt cache file: %v", err)
	}
	res3, err := client.Ensure(t.Context(), spec)
	if err != nil {
		t.Fatalf("Ensure after cache corruption failed: %v", err)
	}
	if res3.FromCache {
		t.Errorf("re-download FromCache = true, want false")
	}
	if hits.Load() != 2 {
		t.Errorf("HTTP hits after corruption = %d, want 2", hits.Load())
	}
}

func TestClientEnsureRejectsChecksumMismatchAndTraversal(t *testing.T) {
	payload := []byte("tampered-bytes")
	client := newTestClient(t, func(r *http.Request) (*http.Response, error) {
		return responseBytes(http.StatusOK, payload), nil
	})

	spec := ArtifactSpec{
		Name:   "bad.bin",
		URL:    "https://example.invalid/bad.bin",
		SHA256: sha256Hex([]byte("expected-different-bytes")),
	}

	_, err := client.Ensure(t.Context(), spec)
	if !errors.Is(err, ErrChecksumMismatch) {
		t.Fatalf("err = %v, want ErrChecksumMismatch", err)
	}
	if _, statErr := os.Stat(filepath.Join(client.CacheDir, "bad.bin")); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("mismatched file must not be committed to cache")
	}

	if _, err := client.ArtifactPath("../escape.dll"); err == nil {
		t.Errorf("ArtifactPath accepted path traversal")
	}
}

func TestEnsureReShadeSFXExtraction(t *testing.T) {
	reshade64 := buildMinimalPE(true, "reshade-64-addon")
	reshade32 := buildMinimalPE(false, "reshade-32-addon")
	stubPrefix := buildMinimalPE(true, "reshade-sfx-installer-stub")

	sfxArchive := buildSFXZip(t, stubPrefix, map[string][]byte{
		"ReShade64.dll": reshade64,
		"ReShade32.dll": reshade32,
		"LICENSE.txt":   []byte("BSD"),
	})
	sfxHash := sha256Hex(sfxArchive)

	var hits atomic.Int32
	client := newTestClient(t, func(r *http.Request) (*http.Response, error) {
		hits.Add(1)
		return responseBytes(http.StatusOK, sfxArchive), nil
	})

	spec := ArtifactSpec{
		Name:   "ReShade_Setup_6.4.1_Addon.exe",
		URL:    "https://example.invalid/ReShade_Setup_6.4.1_Addon.exe",
		SHA256: sfxHash,
	}

	// Extract x64 DLL from SFX .exe.
	res64, err := client.EnsureReShade(t.Context(), spec, inspect.ArchX64)
	if err != nil {
		t.Fatalf("EnsureReShade(x64) failed: %v", err)
	}
	if res64.SHA256 != sha256Hex(reshade64) {
		t.Errorf("x64 SHA256 = %s, want %s", res64.SHA256, sha256Hex(reshade64))
	}
	got64, err := os.ReadFile(res64.Path)
	if err != nil {
		t.Fatalf("read extracted x64 DLL: %v", err)
	}
	if !bytes.Equal(got64, reshade64) {
		t.Errorf("extracted x64 DLL bytes mismatch")
	}

	// Extract x86 DLL from same cached SFX .exe without a second HTTP download.
	res32, err := client.EnsureReShade(t.Context(), spec, inspect.ArchX86)
	if err != nil {
		t.Fatalf("EnsureReShade(x86) failed: %v", err)
	}
	if !res32.FromCache {
		t.Errorf("x86 extraction should reuse cached archive")
	}
	if res32.SHA256 != sha256Hex(reshade32) {
		t.Errorf("x86 SHA256 = %s, want %s", res32.SHA256, sha256Hex(reshade32))
	}
	if hits.Load() != 1 {
		t.Errorf("HTTP hits = %d, want 1", hits.Load())
	}
}

func TestEnsureD3DCompiler47DirectAndMultiArchZip(t *testing.T) {
	dll64 := buildMinimalPE(true, "d3dcompiler-47-x64")
	dll32 := buildMinimalPE(false, "d3dcompiler-47-x86")

	t.Run("direct PE DLL and arch mismatch guard", func(t *testing.T) {
		client := newTestClient(t, func(r *http.Request) (*http.Response, error) {
			return responseBytes(http.StatusOK, dll64), nil
		})

		spec := ArtifactSpec{
			Name:   "d3dcompiler_47_x64.dll",
			URL:    "https://example.invalid/d3dcompiler_47_x64.dll",
			SHA256: sha256Hex(dll64),
		}

		res, err := client.EnsureD3DCompiler47(t.Context(), spec, inspect.ArchX64)
		if err != nil {
			t.Fatalf("EnsureD3DCompiler47(x64) failed: %v", err)
		}
		if res.SHA256 != sha256Hex(dll64) {
			t.Errorf("SHA256 = %s, want %s", res.SHA256, sha256Hex(dll64))
		}

		// Asking for x86 with an x64 PE binary must fail with ErrArchMismatch.
		_, err = client.EnsureD3DCompiler47(t.Context(), spec, inspect.ArchX86)
		if !errors.Is(err, ErrArchMismatch) {
			t.Errorf("err = %v, want ErrArchMismatch", err)
		}
	})

	t.Run("multi-arch zip picks matching PE architecture", func(t *testing.T) {
		bundle := buildSFXZip(t, nil, map[string][]byte{
			"x86/d3dcompiler_47.dll": dll32,
			"x64/d3dcompiler_47.dll": dll64,
		})
		client := newTestClient(t, func(r *http.Request) (*http.Response, error) {
			return responseBytes(http.StatusOK, bundle), nil
		})
		spec := ArtifactSpec{
			Name:   "d3dcompiler_bundle.zip",
			URL:    "https://example.invalid/d3dcompiler_bundle.zip",
			SHA256: sha256Hex(bundle),
		}

		res64, err := client.EnsureD3DCompiler47(t.Context(), spec, inspect.ArchX64)
		if err != nil {
			t.Fatalf("zip x64 failed: %v", err)
		}
		if res64.SHA256 != sha256Hex(dll64) {
			t.Errorf("zip x64 SHA256 = %s, want %s", res64.SHA256, sha256Hex(dll64))
		}

		res32, err := client.EnsureD3DCompiler47(t.Context(), spec, inspect.ArchX86)
		if err != nil {
			t.Fatalf("zip x86 failed: %v", err)
		}
		if res32.SHA256 != sha256Hex(dll32) {
			t.Errorf("zip x86 SHA256 = %s, want %s", res32.SHA256, sha256Hex(dll32))
		}
	})
}

func TestEnsureShadersLayout(t *testing.T) {
	root := filepath.Join(t.TempDir(), "shaders")
	paths, err := EnsureShadersLayout(root)
	if err != nil {
		t.Fatalf("EnsureShadersLayout failed: %v", err)
	}
	for _, dir := range []string{paths.Shaders, paths.Textures} {
		fi, err := os.Stat(dir)
		if err != nil || !fi.IsDir() {
			t.Errorf("expected directory %s to exist, err=%v", dir, err)
		}
	}
}
