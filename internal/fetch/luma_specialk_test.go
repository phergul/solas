package fetch

import (
	"bytes"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/phergul/solas/internal/inspect"
)

func TestExtractLumaBundleHygieneAndArchSelection(t *testing.T) {
	addon64 := buildMinimalPE(true, "LUMA-ADDON-X64")
	addon32 := buildMinimalPE(false, "LUMA-ADDON-X86")
	dxgiBytes := buildMinimalPE(true, "BUNDLED-DXGI")
	rs64Bytes := buildMinimalPE(true, "BUNDLED-RESHADE64")
	rs32Bytes := buildMinimalPE(false, "BUNDLED-RESHADE32")
	hlslBytes := []byte("float4 PS() : SV_Target { return float4(1,1,1,1); }\n")
	fxBytes := []byte("technique LumaTest {}\n")
	lutBytes := []byte("PNG-LUT-DATA")

	zipBytes := buildSFXZip(t, nil, map[string][]byte{
		"Luma-Prey.addon64":                addon64,
		"Luma-Prey.addon32":                addon32,
		"Luma/Shaders/hdr_tonemap.hlsl":    hlslBytes,
		"reshade-shaders/Shaders/Luma.fx":  fxBytes,
		"reshade-shaders/Textures/lut.png": lutBytes,
		"dxgi.dll":                         dxgiBytes,
		"ReShade64.dll":                    rs64Bytes,
		"ReShade32.dll":                    rs32Bytes,
		"ReShade.ini":                      []byte("[GENERAL]\nBundled=1\n"),
		"d3dcompiler_47.dll":               dxgiBytes,
		"README.md":                        []byte("# Luma\n"),
		"__MACOSX/._Luma-Prey.addon64":     []byte("junk"),
		"../evil_escape.hlsl":              []byte("bad"),
		"Luma/Shaders/empty_marker.txt":    {},
	})

	archivePath := filepath.Join(t.TempDir(), "Luma-Prey.zip")
	if err := os.WriteFile(archivePath, zipBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	// Extract x64 bundle.
	bundle64, err := ExtractLumaBundle(archivePath, inspect.ArchX64, filepath.Join(t.TempDir(), "x64"))
	if err != nil {
		t.Fatalf("ExtractLumaBundle(x64) failed: %v", err)
	}

	gotByRel := make(map[string]LumaFile, len(bundle64.Files))
	for _, f := range bundle64.Files {
		gotByRel[f.RelPath] = f
	}

	wantRels := map[string]string{
		"Luma-Prey.addon64":                "addon",
		"Luma/Shaders/hdr_tonemap.hlsl":    "asset",
		"reshade-shaders/Shaders/Luma.fx":  "asset",
		"reshade-shaders/Textures/lut.png": "asset",
	}
	if len(gotByRel) != len(wantRels) {
		t.Fatalf("x64 bundle file count = %d, want %d; got=%+v", len(gotByRel), len(wantRels), bundle64.Files)
	}
	for rel, wantRole := range wantRels {
		f, ok := gotByRel[rel]
		if !ok {
			t.Errorf("missing expected file %q in x64 bundle", rel)
			continue
		}
		if f.Role != wantRole {
			t.Errorf("%s Role = %q, want %q", rel, f.Role, wantRole)
		}
	}
	for _, forbidden := range []string{"dxgi.dll", "ReShade64.dll", "ReShade32.dll", "ReShade.ini", "d3dcompiler_47.dll", "Luma-Prey.addon32", "README.md"} {
		if _, exists := gotByRel[forbidden]; exists {
			t.Errorf("forbidden bundled file %q should have been stripped", forbidden)
		}
	}

	// Extract x86 bundle from the same multi-arch zip.
	bundle32, err := ExtractLumaBundle(archivePath, inspect.ArchX86, filepath.Join(t.TempDir(), "x86"))
	if err != nil {
		t.Fatalf("ExtractLumaBundle(x86) failed: %v", err)
	}
	var saw32, saw64 bool
	for _, f := range bundle32.Files {
		if f.RelPath == "Luma-Prey.addon32" && f.Role == "addon" {
			saw32 = true
		}
		if f.RelPath == "Luma-Prey.addon64" {
			saw64 = true
		}
	}
	if !saw32 || saw64 {
		t.Fatalf("x86 bundle addon selection mismatch: saw32=%v saw64=%v", saw32, saw64)
	}
}

func TestExtractLumaBundleWrapperPrefixAndErrors(t *testing.T) {
	addon64 := buildMinimalPE(true, "LUMA-WRAPPED-X64")
	wrappedZip := buildSFXZip(t, nil, map[string][]byte{
		"Luma-Prey-v1.2/Luma.addon":            addon64,
		"Luma-Prey-v1.2/Luma/Shaders/hdr.hlsl": []byte("float4 main(){return 1;}"),
		"Luma-Prey-v1.2/dxgi.dll":              buildMinimalPE(true, "RESHADE-PROXY"),
		"Luma-Prey-v1.2/ReShade.ini":           []byte("[GENERAL]\n"),
	})
	wrappedPath := filepath.Join(t.TempDir(), "wrapped.zip")
	if err := os.WriteFile(wrappedPath, wrappedZip, 0o644); err != nil {
		t.Fatal(err)
	}

	bundle, err := ExtractLumaBundle(wrappedPath, inspect.ArchX64, filepath.Join(t.TempDir(), "out"))
	if err != nil {
		t.Fatalf("ExtractLumaBundle(wrapped) failed: %v", err)
	}
	if len(bundle.Files) != 2 || bundle.Files[0].RelPath != "Luma.addon" || bundle.Files[1].RelPath != "Luma/Shaders/hdr.hlsl" {
		t.Fatalf("unexpected wrapped bundle files: %+v", bundle.Files)
	}

	// Requesting x86 from an x64-only .addon must return ErrArchMismatch.
	if _, err := ExtractLumaBundle(wrappedPath, inspect.ArchX86, filepath.Join(t.TempDir(), "x86-fail")); !errors.Is(err, ErrArchMismatch) {
		t.Fatalf("expected ErrArchMismatch for x86 on x64-only .addon, got %v", err)
	}

	// Zip with no addon must return ErrNotFoundInArchive.
	noAddonZip := buildSFXZip(t, nil, map[string][]byte{
		"Luma/Shaders/hdr.hlsl": []byte("shader"),
		"ReShade.ini":           []byte("[GENERAL]\n"),
	})
	noAddonPath := filepath.Join(t.TempDir(), "no-addon.zip")
	if err := os.WriteFile(noAddonPath, noAddonZip, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ExtractLumaBundle(noAddonPath, inspect.ArchX64, filepath.Join(t.TempDir(), "no-addon")); !errors.Is(err, ErrNotFoundInArchive) {
		t.Fatalf("expected ErrNotFoundInArchive when no Luma addon present, got %v", err)
	}
}

func TestExtractLumaBundleCompanionsAndLicenseFiltering(t *testing.T) {
	addon64 := buildMinimalPE(true, "LUMA-FF7R-ADDON-64")
	ffxLoader := buildMinimalPE(true, "LUMA-FFX-LOADER-64")
	ffxUpscaler := buildMinimalPE(true, "LUMA-FFX-UPSCALER-64")
	xess64 := buildMinimalPE(true, "LUMA-XESS-64")
	xessDX11 := buildMinimalPE(true, "LUMA-XESS-DX11-64")
	dlss64 := buildMinimalPE(true, "LUMA-DLSS-64")
	wrongArchXessFG := buildMinimalPE(false, "LUMA-XESS-FG-32")

	zipBytes := buildSFXZip(t, nil, map[string][]byte{
		"Luma-Final Fantasy VII Remake.addon":    addon64,
		"amd_fidelityfx_loader_dx12.dll":         ffxLoader,
		"amd_fidelityfx_upscaler_dx12.dll":       ffxUpscaler,
		"libxess.dll":                            xess64,
		"libxess_dx11.dll":                       xessDX11,
		"nvngx_dlss.dll":                         dlss64,
		"Luma/d3dcompiler_47.dll":                buildMinimalPE(true, "LUMA-FXC-64"),
		"libxess_fg.dll":                         wrongArchXessFG,
		"dxgi.dll":                               buildMinimalPE(true, "LUMA-RESHADE-DXGI"),
		"d3dcompiler_47.dll":                     buildMinimalPE(true, "LUMA-ROOT-D3DC"),
		"random_helper.dll":                      buildMinimalPE(true, "UNLISTED-DLL"),
		"Luma/other.dll":                         buildMinimalPE(true, "UNLISTED-SUB-DLL"),
		"Licenses/XeSS_LICENSE.txt":              []byte("XeSS license text"),
		"Licenses/XeSS_third-party-programs.txt": []byte("third party text"),
		"Docs/notes.txt":                         []byte("docs text"),
		"Luma/Global/Luma_Copy_PS.hlsl":          []byte("float4 main(){return 1;}"),
	})

	archivePath := filepath.Join(t.TempDir(), "Luma-Final_Fantasy_VII_Remake.zip")
	if err := os.WriteFile(archivePath, zipBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	bundle, err := ExtractLumaBundle(archivePath, inspect.ArchX64, filepath.Join(t.TempDir(), "x64"))
	if err != nil {
		t.Fatalf("ExtractLumaBundle failed: %v", err)
	}

	got := make(map[string]LumaFile, len(bundle.Files))
	for _, f := range bundle.Files {
		got[f.RelPath] = f
	}

	wantRoles := map[string]string{
		"Luma-Final Fantasy VII Remake.addon": "addon",
		"amd_fidelityfx_loader_dx12.dll":      "companion",
		"amd_fidelityfx_upscaler_dx12.dll":    "companion",
		"libxess.dll":                         "companion",
		"libxess_dx11.dll":                    "companion",
		"nvngx_dlss.dll":                      "companion",
		"Luma/d3dcompiler_47.dll":             "companion",
		"Luma/Global/Luma_Copy_PS.hlsl":       "asset",
	}
	if len(got) != len(wantRoles) {
		t.Fatalf("extracted file count = %d, want %d; files=%+v", len(got), len(wantRoles), bundle.Files)
	}
	for rel, wantRole := range wantRoles {
		f, ok := got[rel]
		if !ok {
			t.Errorf("missing expected file %q", rel)
			continue
		}
		if f.Role != wantRole {
			t.Errorf("%s role = %q, want %q", rel, f.Role, wantRole)
		}
	}
	for _, forbidden := range []string{
		"dxgi.dll",
		"d3dcompiler_47.dll",
		"random_helper.dll",
		"Luma/other.dll",
		"libxess_fg.dll",
		"Licenses/XeSS_LICENSE.txt",
		"Licenses/XeSS_third-party-programs.txt",
		"Docs/notes.txt",
	} {
		if _, exists := got[forbidden]; exists {
			t.Errorf("unexpected file %q should have been stripped", forbidden)
		}
	}
}

func TestClientEnsureLumaBundleCacheReuse(t *testing.T) {
	zipBytes := buildSFXZip(t, nil, map[string][]byte{
		"Luma-Prey.addon64":              buildMinimalPE(true, "LUMA-CACHED-X64"),
		"amd_fidelityfx_loader_dx12.dll": buildMinimalPE(true, "LUMA-CACHED-FFX-64"),
		"Luma/Shaders/tone.hlsl":         []byte("hlsl-code"),
		"ReShade.ini":                    []byte("[GENERAL]\n"),
	})
	var hits atomic.Int32
	client := newTestClient(t, func(_ *http.Request) (*http.Response, error) {
		hits.Add(1)
		return responseBytes(http.StatusOK, zipBytes), nil
	})

	spec, err := LumaSpec("Luma-Prey.zip", "https://example.invalid/Luma-Prey.zip", sha256Hex(zipBytes))
	if err != nil {
		t.Fatalf("LumaSpec failed: %v", err)
	}

	extractDir := t.TempDir()
	b1, err := client.EnsureLumaBundle(t.Context(), spec, inspect.ArchX64, extractDir)
	if err != nil {
		t.Fatalf("EnsureLumaBundle first call failed: %v", err)
	}
	if b1.FromCache || len(b1.Files) != 3 {
		t.Fatalf("unexpected first bundle: %+v", b1)
	}
	if _, err := os.Stat(filepath.Join(client.CacheDir, "extracted")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected no persistent CacheDir/extracted directory, stat err=%v", err)
	}

	b2, err := client.EnsureLumaBundle(t.Context(), spec, inspect.ArchX64, extractDir)
	if err != nil {
		t.Fatalf("EnsureLumaBundle second call failed: %v", err)
	}
	if !b2.FromCache || hits.Load() != 1 || len(b2.Files) != 3 {
		t.Fatalf("expected cached second bundle with 1 HTTP hit, got fromCache=%v hits=%d files=%d", b2.FromCache, hits.Load(), len(b2.Files))
	}

	sum, err := client.InspectCache()
	if err != nil {
		t.Fatalf("InspectCache failed: %v", err)
	}
	if len(sum.Files) != 1 || sum.Files[0].Kind != "Luma" {
		t.Fatalf("expected Luma cache entry, got %+v", sum.Files)
	}
}

func TestEnsureSpecialKSevenZipArchSelectionAndCache(t *testing.T) {
	fixturePath := filepath.Join("testdata", "specialk_v26.7z")
	archiveBytes, err := os.ReadFile(fixturePath)
	if err != nil {
		t.Fatalf("read Special K fixture: %v", err)
	}

	var hits atomic.Int32
	client := newTestClient(t, func(_ *http.Request) (*http.Response, error) {
		hits.Add(1)
		return responseBytes(http.StatusOK, archiveBytes), nil
	})

	spec, err := SpecialKSpec("SK_26_5_15", "https://example.invalid/SpecialK.7z", sha256Hex(archiveBytes))
	if err != nil {
		t.Fatalf("SpecialKSpec failed: %v", err)
	}

	// Extract x64 SpecialK64.dll.
	extractDir := t.TempDir()
	res64, err := client.EnsureSpecialK(t.Context(), spec, inspect.ArchX64, extractDir)
	if err != nil {
		t.Fatalf("EnsureSpecialK(x64) failed: %v", err)
	}
	raw64, err := os.ReadFile(res64.Path)
	if err != nil || !bytes.Contains(raw64, []byte("SPECIALK-64-V26")) {
		t.Fatalf("expected SpecialK64.dll payload, err=%v", err)
	}

	// Extract x86 SpecialK32.dll from the same cached .7z without re-downloading.
	res32, err := client.EnsureSpecialK(t.Context(), spec, inspect.ArchX86, extractDir)
	if err != nil {
		t.Fatalf("EnsureSpecialK(x86) failed: %v", err)
	}
	if !res32.FromCache || hits.Load() != 1 {
		t.Fatalf("expected x86 extraction to reuse cached .7z (fromCache=%v hits=%d)", res32.FromCache, hits.Load())
	}
	raw32, err := os.ReadFile(res32.Path)
	if err != nil || !bytes.Contains(raw32, []byte("SPECIALK-32-V26")) {
		t.Fatalf("expected SpecialK32.dll payload, err=%v", err)
	}

	sum, err := client.InspectCache()
	if err != nil {
		t.Fatalf("InspectCache failed: %v", err)
	}
	if len(sum.SpecialKVersions) != 1 || sum.SpecialKVersions[0] != "SK_26_5_15" {
		t.Fatalf("expected SpecialKVersions=[SK_26_5_15], got %+v", sum.SpecialKVersions)
	}
	if cachedPath, ok := client.FindCachedSpecialK("sk_26_5_15"); !ok || cachedPath == "" {
		t.Fatalf("FindCachedSpecialK failed to find cached SK_26_5_15")
	}

	// Single-arch archive returns ErrArchMismatch for the missing arch.
	x64OnlyZip := buildSFXZip(t, nil, map[string][]byte{
		"SpecialK64.dll": buildMinimalPE(true, "SK-ONLY-64"),
	})
	x64OnlyPath := filepath.Join(t.TempDir(), "sk64.zip")
	if err := os.WriteFile(x64OnlyPath, x64OnlyZip, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ExtractSpecialKDLL(x64OnlyPath, inspect.ArchX86, filepath.Join(t.TempDir(), "out32.dll")); !errors.Is(err, ErrArchMismatch) {
		t.Fatalf("expected ErrArchMismatch when only SpecialK64.dll is present, got %v", err)
	}
}
