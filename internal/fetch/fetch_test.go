package fetch

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"debug/pe"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/phergul/solas/internal/inspect"
	"github.com/phergul/solas/internal/safeio"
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

func TestEnsureRenoDXVerificationAndCacheInspect(t *testing.T) {
	addon64 := buildMinimalPE(true, "renodx-cp2077-x64")
	addon32 := buildMinimalPE(false, "renodx-bioshock-x86")
	var hits atomic.Int32

	client := newTestClient(t, func(r *http.Request) (*http.Response, error) {
		hits.Add(1)
		switch r.URL.Path {
		case "/renodx-cp2077.addon64":
			return responseBytes(http.StatusOK, addon64), nil
		case "/renodx-bioshock.addon32":
			return responseBytes(http.StatusOK, addon32), nil
		case "/renodx-corrupt.addon64":
			return responseBytes(http.StatusOK, []byte("<html>not a PE binary</html>")), nil
		default:
			return responseBytes(http.StatusNotFound, []byte("missing")), nil
		}
	})

	// 1. Download, verify SHA256 + x64 PE, and cache hit on second call.
	spec64, err := RenoDXSpec("renodx-cp2077.addon64", "https://example.invalid/renodx-cp2077.addon64", sha256Hex(addon64))
	if err != nil {
		t.Fatalf("RenoDXSpec(x64) failed: %v", err)
	}
	res1, err := client.EnsureRenoDX(t.Context(), spec64, inspect.ArchX64)
	if err != nil {
		t.Fatalf("EnsureRenoDX(x64) failed: %v", err)
	}
	if res1.FromCache || res1.SHA256 != sha256Hex(addon64) {
		t.Errorf("unexpected first EnsureRenoDX result: %+v", res1)
	}

	res2, err := client.EnsureRenoDX(t.Context(), spec64, inspect.ArchX64)
	if err != nil || !res2.FromCache {
		t.Fatalf("expected second EnsureRenoDX to hit cache, got (%+v, %v)", res2, err)
	}
	if hits.Load() != 1 {
		t.Errorf("HTTP hits = %d, want 1", hits.Load())
	}

	// 2. Requesting x86 arch with .addon64 must fail with ErrArchMismatch.
	if _, err := client.EnsureRenoDX(t.Context(), spec64, inspect.ArchX86); !errors.Is(err, ErrArchMismatch) {
		t.Errorf("EnsureRenoDX(addon64, x86) err = %v, want ErrArchMismatch", err)
	}

	// 3. Download x86 .addon32 and verify InspectCache classifies both as RenoDX.
	spec32, err := RenoDXSpec("renodx-bioshock.addon32", "https://example.invalid/renodx-bioshock.addon32", sha256Hex(addon32))
	if err != nil {
		t.Fatalf("RenoDXSpec(x86) failed: %v", err)
	}
	if _, err := client.EnsureRenoDX(t.Context(), spec32, inspect.ArchX86); err != nil {
		t.Fatalf("EnsureRenoDX(x86) failed: %v", err)
	}

	summary, err := client.InspectCache()
	if err != nil {
		t.Fatalf("InspectCache failed: %v", err)
	}
	renodxCount := 0
	for _, f := range summary.Files {
		if f.Kind == "RenoDX" {
			renodxCount++
		}
	}
	if renodxCount != 2 {
		t.Errorf("expected 2 cached RenoDX files in InspectCache, got %d (%+v)", renodxCount, summary.Files)
	}

	// 4. Non-PE download fails validation and must not remain in cache.
	badSpec, err := RenoDXSpec("renodx-corrupt.addon64", "https://example.invalid/renodx-corrupt.addon64", "")
	if err != nil {
		t.Fatalf("RenoDXSpec(corrupt) failed: %v", err)
	}
	if _, err := client.EnsureRenoDX(t.Context(), badSpec, inspect.ArchX64); err == nil {
		t.Fatalf("expected non-PE .addon64 download to fail validation")
	}
	if _, statErr := os.Stat(filepath.Join(client.CacheDir, "renodx-corrupt.addon64")); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("invalid .addon64 download must be evicted from cache, statErr=%v", statErr)
	}

	// 5. Wildcard addon name is rejected by RenoDXSpec.
	if _, err := RenoDXSpec("renodx-*.addon64", "https://example.invalid/x.addon64", ""); err == nil {
		t.Errorf("expected RenoDXSpec to reject wildcard filename")
	}
}

func TestEnsureOptiScaler7zExtractionAndVerification(t *testing.T) {
	archive77, err := os.ReadFile(filepath.Join("testdata", "optiscaler_v0.7.7.7z"))
	if err != nil {
		t.Fatalf("read testdata 7z v0.7.7: %v", err)
	}
	archive76, err := os.ReadFile(filepath.Join("testdata", "optiscaler_v0.7.6_nested.7z"))
	if err != nil {
		t.Fatalf("read testdata 7z v0.7.6: %v", err)
	}

	wantDLL77 := buildMinimalPE(true, "optiscaler-x64-v0.7.7")
	wantDLL76 := buildMinimalPE(true, "optiscaler-x64-v0.7.6")
	zipDLL := buildMinimalPE(true, "optiscaler-x64-zip")
	zipArchive := buildSFXZip(t, nil, map[string][]byte{
		"OptiScaler_zip/OptiScaler.dll": zipDLL,
	})

	var hits atomic.Int32
	client := newTestClient(t, func(r *http.Request) (*http.Response, error) {
		hits.Add(1)
		switch r.URL.Path {
		case "/OptiScaler_v0.7.7.7z":
			return responseBytes(http.StatusOK, archive77), nil
		case "/OptiScaler_v0.7.6.7z":
			return responseBytes(http.StatusOK, archive76), nil
		case "/OptiScaler_v0.7.5.zip":
			return responseBytes(http.StatusOK, zipArchive), nil
		case "/OptiScaler_corrupt.7z":
			return responseBytes(http.StatusOK, []byte("not-a-valid-archive")), nil
		default:
			return responseBytes(http.StatusNotFound, []byte("missing")), nil
		}
	})

	// 1. Download, SHA256-verify, and extract OptiScaler bundle (main DLL, companion backend DLLs,
	// default OptiScaler.ini template, and bundled fakenvapi) from real .7z archive.
	spec77, err := OptiScalerSpec("v0.7.7", "https://example.invalid/OptiScaler_v0.7.7.7z", sha256Hex(archive77))
	if err != nil {
		t.Fatalf("OptiScalerSpec(v0.7.7) failed: %v", err)
	}
	bundle1, err := client.EnsureOptiScalerBundle(t.Context(), spec77, inspect.ArchX64)
	if err != nil {
		t.Fatalf("EnsureOptiScalerBundle(v0.7.7) failed: %v", err)
	}
	if bundle1.MainDLL.FromCache {
		t.Errorf("first EnsureOptiScalerBundle FromCache = true, want false")
	}
	if bundle1.MainDLL.SHA256 != sha256Hex(wantDLL77) {
		t.Errorf("extracted OptiScaler.dll SHA256 = %s, want %s", bundle1.MainDLL.SHA256, sha256Hex(wantDLL77))
	}
	gotBytes, err := os.ReadFile(bundle1.MainDLL.Path)
	if err != nil || !bytes.Equal(gotBytes, wantDLL77) {
		t.Fatalf("extracted OptiScaler.dll bytes mismatch (err=%v)", err)
	}
	wantCompanions := map[string][]byte{
		"libxess.dll":                      buildMinimalPE(true, "libxess-x64-v0.7.7"),
		"libxess_dx11.dll":                 buildMinimalPE(true, "libxess-dx11-x64-v0.7.7"),
		"amd_fidelityfx_dx12.dll":          buildMinimalPE(true, "ffx-dx12-x64-v0.7.7"),
		"amd_fidelityfx_vk.dll":            buildMinimalPE(true, "ffx-vk-x64-v0.7.7"),
		"amd_fidelityfx_upscaler_dx12.dll": buildMinimalPE(true, "ffx-upscaler-dx12-x64-v0.7.7"),
	}
	if len(bundle1.CompanionDLLs) != len(wantCompanions) {
		t.Fatalf("CompanionDLLs len = %d, want %d (%v)", len(bundle1.CompanionDLLs), len(wantCompanions), bundle1.CompanionDLLs)
	}
	for name, wantData := range wantCompanions {
		p, ok := bundle1.CompanionDLLs[name]
		if !ok {
			t.Errorf("missing companion DLL %s in bundle", name)
			continue
		}
		got, err := os.ReadFile(p)
		if err != nil || !bytes.Equal(got, wantData) {
			t.Errorf("companion DLL %s bytes mismatch (err=%v)", name, err)
		}
	}
	if bundle1.DefaultINI == "" {
		t.Fatalf("expected DefaultINI extracted from OptiScaler .7z")
	}
	if iniRaw, err := os.ReadFile(bundle1.DefaultINI); err != nil || !bytes.Contains(iniRaw, []byte("Dxgi=auto")) {
		t.Errorf("extracted OptiScaler.ini template unexpected (err=%v): %s", err, string(iniRaw))
	}
	if bundle1.FakeNVAPIDLL == "" || bundle1.FakeNVAPIINI == "" {
		t.Fatalf("expected bundled fakenvapi DLL and INI extracted, got dll=%q ini=%q", bundle1.FakeNVAPIDLL, bundle1.FakeNVAPIINI)
	}
	if gotNV, err := os.ReadFile(bundle1.FakeNVAPIDLL); err != nil || !bytes.Equal(gotNV, buildMinimalPE(true, "fakenvapi-x64-v0.7.7")) {
		t.Errorf("extracted fakenvapi DLL bytes mismatch (err=%v)", err)
	}

	// Second call hits cache with zero extra HTTP requests and returns full bundle.
	bundle2, err := client.EnsureOptiScalerBundle(t.Context(), spec77, inspect.ArchX64)
	if err != nil || !bundle2.MainDLL.FromCache || bundle2.MainDLL.Path != bundle1.MainDLL.Path {
		t.Fatalf("second EnsureOptiScalerBundle = (%+v, %v), want cache hit", bundle2, err)
	}
	if len(bundle2.CompanionDLLs) != len(wantCompanions) || bundle2.DefaultINI == "" || bundle2.FakeNVAPIDLL == "" {
		t.Errorf("cached bundle lost companion/template metadata: %+v", bundle2)
	}
	if hits.Load() != 1 {
		t.Errorf("HTTP hits = %d, want 1", hits.Load())
	}

	// 2. Requesting x86 arch against x64 OptiScaler archive fails with ErrArchMismatch and keeps valid archive cached.
	if _, err := client.EnsureOptiScaler(t.Context(), spec77, inspect.ArchX86); !errors.Is(err, ErrArchMismatch) {
		t.Errorf("EnsureOptiScaler(x86) err = %v, want ErrArchMismatch", err)
	}

	// 3. Extract OptiScaler.dll from nested subdirectory inside real .7z archive.
	spec76, err := OptiScalerSpec("v0.7.6", "https://example.invalid/OptiScaler_v0.7.6.7z", sha256Hex(archive76))
	if err != nil {
		t.Fatalf("OptiScalerSpec(v0.7.6) failed: %v", err)
	}
	res76, err := client.EnsureOptiScaler(t.Context(), spec76, inspect.ArchX64)
	if err != nil {
		t.Fatalf("EnsureOptiScaler(v0.7.6 nested) failed: %v", err)
	}
	if res76.SHA256 != sha256Hex(wantDLL76) {
		t.Errorf("nested OptiScaler.dll SHA256 = %s, want %s", res76.SHA256, sha256Hex(wantDLL76))
	}

	// 4. Support .zip release fallback as well.
	specZip, err := OptiScalerSpec("v0.7.5", "https://example.invalid/OptiScaler_v0.7.5.zip", sha256Hex(zipArchive))
	if err != nil {
		t.Fatalf("OptiScalerSpec(zip) failed: %v", err)
	}
	resZip, err := client.EnsureOptiScaler(t.Context(), specZip, inspect.ArchX64)
	if err != nil || resZip.SHA256 != sha256Hex(zipDLL) {
		t.Fatalf("EnsureOptiScaler(zip) = (%+v, %v), want SHA %s", resZip, err, sha256Hex(zipDLL))
	}

	// 5. InspectCache & FindCachedOptiScaler discover cached OptiScaler versions cleanly.
	summary, err := client.InspectCache()
	if err != nil {
		t.Fatalf("InspectCache failed: %v", err)
	}
	if len(summary.OptiScalerVersions) != 3 {
		t.Errorf("InspectCache OptiScalerVersions = %v, want 3 versions", summary.OptiScalerVersions)
	}
	if cachedPath, ok := client.FindCachedOptiScaler("0.7.6"); !ok || filepath.Base(cachedPath) != "OptiScaler_v0.7.6.7z" {
		t.Errorf("FindCachedOptiScaler(0.7.6) = (%q, %v), want OptiScaler_v0.7.6.7z", cachedPath, ok)
	}

	// 6. Corrupt archive fails extraction and is evicted from cache.
	badSpec, err := OptiScalerSpec("v0.0.0-bad", "https://example.invalid/OptiScaler_corrupt.7z", "")
	if err != nil {
		t.Fatalf("OptiScalerSpec(bad) failed: %v", err)
	}
	if _, err := client.EnsureOptiScaler(t.Context(), badSpec, inspect.ArchX64); err == nil {
		t.Fatalf("expected corrupt OptiScaler archive to fail")
	}
	if _, statErr := os.Stat(filepath.Join(client.CacheDir, "OptiScaler_v0.0.0-bad.7z")); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("corrupt OptiScaler download must be evicted from cache, statErr=%v", statErr)
	}
}

func TestLoadCachedOptiScalerBundleRejectsTraversalFilenames(t *testing.T) {
	root := t.TempDir()
	bundleDir := filepath.Join(root, "bundle")
	if err := os.MkdirAll(bundleDir, 0o755); err != nil {
		t.Fatalf("mkdir bundleDir: %v", err)
	}

	peBytes := buildMinimalPE(true, "optiscaler-main")
	iniBytes := []byte("[OptiScaler]\n")
	outsideDLL := filepath.Join(root, "outside.dll")
	outsideINI := filepath.Join(root, "outside.ini")
	if err := os.WriteFile(outsideDLL, peBytes, 0o644); err != nil {
		t.Fatalf("write outside.dll: %v", err)
	}
	if err := os.WriteFile(outsideINI, iniBytes, 0o644); err != nil {
		t.Fatalf("write outside.ini: %v", err)
	}
	if err := os.WriteFile(filepath.Join(bundleDir, "OptiScaler.dll"), peBytes, 0o644); err != nil {
		t.Fatalf("write OptiScaler.dll: %v", err)
	}

	peSHA := sha256Hex(peBytes)
	iniSHA := sha256Hex(iniBytes)

	cases := []struct {
		name string
		meta cachedOptiScalerBundle
	}{
		{
			name: "MainDLL traversal",
			meta: cachedOptiScalerBundle{MainDLL: "../outside.dll", MainSHA256: peSHA},
		},
		{
			name: "DefaultINI traversal",
			meta: cachedOptiScalerBundle{
				MainDLL:       "OptiScaler.dll",
				MainSHA256:    peSHA,
				DefaultINI:    "../outside.ini",
				DefaultINISHA: iniSHA,
			},
		},
		{
			name: "FakeNVAPIDLL traversal",
			meta: cachedOptiScalerBundle{
				MainDLL:      "OptiScaler.dll",
				MainSHA256:   peSHA,
				FakeNVAPIDLL: "../outside.dll",
				FakeNVAPISHA: peSHA,
			},
		},
		{
			name: "FakeNVAPIINI traversal",
			meta: cachedOptiScalerBundle{
				MainDLL:       "OptiScaler.dll",
				MainSHA256:    peSHA,
				FakeNVAPIINI:  "../outside.ini",
				FakeNVAPIISHA: iniSHA,
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := json.Marshal(tc.meta)
			if err != nil {
				t.Fatalf("marshal meta: %v", err)
			}
			if err := os.WriteFile(filepath.Join(bundleDir, ".bundle.json"), raw, 0o644); err != nil {
				t.Fatalf("write .bundle.json: %v", err)
			}
			if _, ok := loadCachedOptiScalerBundle(bundleDir, inspect.ArchX64, true); ok {
				t.Fatalf("expected loadCachedOptiScalerBundle to reject %s", tc.name)
			}
		})
	}
}

func TestOptiScalerBundleIncludesXeLLAndSizeLimits(t *testing.T) {
	// Ensure extraction cap accommodates modern XeSS 2.x DLLs (>70 MiB).
	if maxExtractedDLLCap < 128<<20 {
		t.Fatalf("maxExtractedDLLCap = %d, want at least 128 MiB for modern libxess.dll", maxExtractedDLLCap)
	}
	if defaultMaxBytes < 256<<20 {
		t.Fatalf("defaultMaxBytes = %d, want at least 256 MiB for modern OptiScaler archives", defaultMaxBytes)
	}

	optiDLL := buildMinimalPE(true, "optiscaler-v0.9.5")
	libXeSS := buildMinimalPE(true, "libxess-v2")
	libXeLL := buildMinimalPE(true, "libxell-v2")
	archive := buildSFXZip(t, nil, map[string][]byte{
		"OptiScaler.dll": optiDLL,
		"libxess.dll":    libXeSS,
		"libxell.dll":    libXeLL,
	})

	archivePath := filepath.Join(t.TempDir(), "OptiScaler_v0.9.5.zip")
	if err := os.WriteFile(archivePath, archive, 0o644); err != nil {
		t.Fatalf("write archive: %v", err)
	}

	bundle, err := ExtractOptiScalerBundle(archivePath, inspect.ArchX64, filepath.Join(t.TempDir(), "bundle"))
	if err != nil {
		t.Fatalf("ExtractOptiScalerBundle failed: %v", err)
	}
	if _, ok := bundle.CompanionDLLs["libxess.dll"]; !ok {
		t.Errorf("expected libxess.dll in CompanionDLLs: %+v", bundle.CompanionDLLs)
	}
	if _, ok := bundle.CompanionDLLs["libxell.dll"]; !ok {
		t.Errorf("expected libxell.dll in CompanionDLLs: %+v", bundle.CompanionDLLs)
	}
}

func TestCachePoisoningEvictionAndValidation(t *testing.T) {
	// 1. Corrupt fresh download for ReShade (e.g. HTML error page with HTTP 200) must be evicted.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("<html>Cloudflare challenge</html>"))
	}))
	defer srv.Close()

	cacheDir := t.TempDir()
	client := NewClient(cacheDir)
	client.HTTPClient = srv.Client()

	rsSpec := ArtifactSpec{
		Name: "ReShade_Setup_6.5.1.exe",
		URL:  srv.URL + "/reshade.exe",
	}
	if _, err := client.EnsureReShade(t.Context(), rsSpec, inspect.ArchX64); err == nil {
		t.Fatalf("expected EnsureReShade to fail on HTML body")
	}
	rsPath, _ := client.ArtifactPath(rsSpec.Name)
	if _, err := os.Stat(rsPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected poisoned ReShade download %s to be evicted", rsPath)
	}

	// 2. Corrupt fresh download for d3dcompiler_47 must be evicted.
	d3dSpec := ArtifactSpec{
		Name: "d3dcompiler_47_x64.dll",
		URL:  srv.URL + "/d3d.dll",
	}
	if _, err := client.EnsureD3DCompiler47(t.Context(), d3dSpec, inspect.ArchX64); err == nil {
		t.Fatalf("expected EnsureD3DCompiler47 to fail on HTML body")
	}
	d3dPath, _ := client.ArtifactPath(d3dSpec.Name)
	if _, err := os.Stat(d3dPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected poisoned d3dcompiler_47 download %s to be evicted", d3dPath)
	}

	// 3. Invalid expected SHA256 format must fail before deleting existing cached file.
	goodPath, _ := client.ArtifactPath("good.bin")
	if err := os.WriteFile(goodPath, []byte("good-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Ensure(t.Context(), ArtifactSpec{
		Name:   "good.bin",
		URL:    srv.URL + "/good.bin",
		SHA256: "not-a-valid-hex-digest",
	}); !errors.Is(err, ErrChecksumMismatch) {
		t.Fatalf("expected ErrChecksumMismatch for malformed SHA256, got %v", err)
	}
	if _, err := os.Stat(goodPath); err != nil {
		t.Fatalf("valid cached file was deleted on malformed SHA256: %v", err)
	}

	// 4. Plain non-loopback HTTP URLs must be rejected.
	if _, err := client.Ensure(t.Context(), ArtifactSpec{
		Name: "insecure.bin",
		URL:  "http://example.com/insecure.bin",
	}); err == nil {
		t.Fatalf("expected insecure non-loopback HTTP download URL to be rejected")
	}
}

func TestInspectCacheIncludesExtractedBytes(t *testing.T) {
	cacheDir := t.TempDir()
	client := NewClient(cacheDir)

	if err := os.WriteFile(filepath.Join(cacheDir, "ReShade_Setup_6.5.1.exe"), make([]byte, 100), 0o644); err != nil {
		t.Fatal(err)
	}
	extDir := filepath.Join(cacheDir, "extracted", "abc123-optiscaler-x64")
	if err := os.MkdirAll(extDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(extDir, "OptiScaler.dll"), make([]byte, 250), 0o644); err != nil {
		t.Fatal(err)
	}

	summary, err := client.InspectCache()
	if err != nil {
		t.Fatalf("InspectCache failed: %v", err)
	}
	if summary.TotalBytes != 350 {
		t.Fatalf("TotalBytes = %d, want 350 (100 top-level + 250 extracted)", summary.TotalBytes)
	}
}

func TestEnsureExtractedDLLRequiresValidSidecar(t *testing.T) {
	dllBytes := buildMinimalPE(true, "reshade-64-sidecar-test")
	client := NewClient(t.TempDir())
	archiveRes := Result{
		Path:      filepath.Join(client.CacheDir, "dummy.exe"),
		SHA256:    sha256Hex([]byte("archive-content")),
		FromCache: true,
	}

	var extractCalls atomic.Int32
	extractFn := func(destPath string) (string, error) {
		extractCalls.Add(1)
		return extractReaderAtomic(bytes.NewReader(dllBytes), "ReShade64.dll", destPath, maxExtractedDLLCap, nil)
	}

	// 1. Initial extraction writes DLL and sidecar.
	res1, err := client.ensureExtractedDLL(archiveRes, "ReShade64.dll", inspect.ArchX64, extractFn)
	if err != nil {
		t.Fatalf("initial ensureExtractedDLL failed: %v", err)
	}
	if extractCalls.Load() != 1 {
		t.Fatalf("extractCalls = %d, want 1", extractCalls.Load())
	}

	// 2. Valid sidecar hits cache without re-extracting.
	if _, err := client.ensureExtractedDLL(archiveRes, "ReShade64.dll", inspect.ArchX64, extractFn); err != nil {
		t.Fatalf("cached ensureExtractedDLL failed: %v", err)
	}
	if extractCalls.Load() != 1 {
		t.Fatalf("extractCalls after cache hit = %d, want 1", extractCalls.Load())
	}

	// 3. Missing sidecar MUST trigger re-extraction.
	if err := os.Remove(sidecarPath(res1.Path)); err != nil {
		t.Fatalf("remove sidecar: %v", err)
	}
	if _, err := client.ensureExtractedDLL(archiveRes, "ReShade64.dll", inspect.ArchX64, extractFn); err != nil {
		t.Fatalf("ensureExtractedDLL after missing sidecar failed: %v", err)
	}
	if extractCalls.Load() != 2 {
		t.Fatalf("extractCalls after missing sidecar = %d, want 2", extractCalls.Load())
	}

	// 4. Tampered sidecar MUST trigger re-extraction.
	if err := os.WriteFile(sidecarPath(res1.Path), []byte(sha256Hex([]byte("wrong"))+"\n"), 0o644); err != nil {
		t.Fatalf("tamper sidecar: %v", err)
	}
	if _, err := client.ensureExtractedDLL(archiveRes, "ReShade64.dll", inspect.ArchX64, extractFn); err != nil {
		t.Fatalf("ensureExtractedDLL after tampered sidecar failed: %v", err)
	}
	if extractCalls.Load() != 3 {
		t.Fatalf("extractCalls after tampered sidecar = %d, want 3", extractCalls.Load())
	}
}

func TestNoDowngradeHTTPClientWrapsCallerCheckRedirectAndCacheValidation(t *testing.T) {
	// 1. Control characters must be rejected in validateCacheFilename.
	for _, bad := range []string{"bad\x00name.dll", "bad\x1fname.dll", "bad\x7fname.dll"} {
		if _, err := validateCacheFilename(bad); err == nil {
			t.Errorf("validateCacheFilename(%q) succeeded, want error", bad)
		}
	}

	// 2. Caller's custom CheckRedirect must not bypass HTTPS downgrade rejection.
	var customCalled atomic.Bool
	baseClient := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			switch r.URL.String() {
			case "https://example.invalid/downgrade":
				resp := responseBytes(http.StatusFound, nil)
				resp.Header.Set("Location", "http://example.invalid/insecure")
				return resp, nil
			case "https://example.invalid/ok":
				resp := responseBytes(http.StatusFound, nil)
				resp.Header.Set("Location", "https://cdn.example.invalid/final")
				return resp, nil
			case "https://cdn.example.invalid/final":
				return responseBytes(http.StatusOK, []byte("ok-payload")), nil
			default:
				return responseBytes(http.StatusNotFound, nil), nil
			}
		}),
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			customCalled.Store(true)
			return nil
		},
	}

	wrapped := safeio.NoDowngradeClient(baseClient)
	reqDown, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://example.invalid/downgrade", nil)
	if resp, err := wrapped.Do(reqDown); err == nil {
		resp.Body.Close()
		t.Fatalf("expected HTTPS downgrade redirect to be rejected even with custom CheckRedirect")
	}

	reqOK, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://example.invalid/ok", nil)
	respOK, err := wrapped.Do(reqOK)
	if err != nil {
		t.Fatalf("valid HTTPS redirect failed: %v", err)
	}
	respOK.Body.Close()
	if !customCalled.Load() {
		t.Fatalf("expected caller CheckRedirect to be invoked on valid HTTPS redirect")
	}

	// 3. EnsureOptiScalerBundle must evict freshly downloaded invalid direct .dll.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("not-a-valid-pe-binary"))
	}))
	defer srv.Close()

	client := NewClient(t.TempDir())
	client.HTTPClient = srv.Client()
	spec := ArtifactSpec{
		Name: "OptiScaler.dll",
		URL:  srv.URL + "/OptiScaler.dll",
	}
	if _, err := client.EnsureOptiScalerBundle(t.Context(), spec, inspect.ArchX64); !errors.Is(err, ErrInvalidPE) {
		t.Fatalf("expected ErrInvalidPE for corrupt direct OptiScaler.dll, got %v", err)
	}
	dllPath, _ := client.ArtifactPath(spec.Name)
	if _, err := os.Stat(dllPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected invalid direct OptiScaler.dll %s to be evicted from cache", dllPath)
	}
}
