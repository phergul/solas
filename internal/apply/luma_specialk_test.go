package apply

import (
	"archive/zip"
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/phergul/solas/internal/config"
	"github.com/phergul/solas/internal/fetch"
	"github.com/phergul/solas/internal/inspect"
	"github.com/phergul/solas/internal/planner"
)

func writeTestZip(t *testing.T, dstPath string, files map[string][]byte) {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zip create %s: %v", name, err)
		}
		if _, err := w.Write(content); err != nil {
			t.Fatalf("zip write %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	if err := os.WriteFile(dstPath, buf.Bytes(), 0o644); err != nil {
		t.Fatalf("write zip %s: %v", dstPath, err)
	}
}

func TestLumaApplyDriftAndRestoreLifecycle(t *testing.T) {
	tmp := t.TempDir()
	gameDir := filepath.Join(tmp, "game")
	backupsDir := filepath.Join(tmp, "backups")
	shadersDir := filepath.Join(tmp, "shaders")
	cacheDir := filepath.Join(tmp, "cache")
	srcDir := filepath.Join(tmp, "src")
	for _, d := range []string{gameDir, srcDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	rsAddonBytes := buildTestPE(true, "SOLAS-RESHADE-ADDON-64")
	d3dcBytes := buildTestPE(true, "SOLAS-D3DC-64")
	lumaAddonBytes := buildTestPE(true, "LUMA-PREY-ADDON-64")
	lumaShaderBytes := []byte("float4 LumaHDR() : SV_Target { return 1; }\n")
	lumaFXBytes := []byte("technique LumaPost {}\n")

	rsSrc := filepath.Join(srcDir, "ReShade64.dll")
	d3dcSrc := filepath.Join(srcDir, "d3dcompiler_47.dll")
	lumaZipPath := filepath.Join(srcDir, "Luma-Prey.zip")
	if err := os.WriteFile(rsSrc, rsAddonBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(d3dcSrc, d3dcBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	writeTestZip(t, lumaZipPath, map[string][]byte{
		"Luma-Prey.addon64":               lumaAddonBytes,
		"Luma/Shaders/hdr.hlsl":           lumaShaderBytes,
		"reshade-shaders/Shaders/Luma.fx": lumaFXBytes,
		// Bundled ReShade files must be stripped so reshade-addon owns dxgi.dll and ReShade.ini.
		"dxgi.dll":      buildTestPE(true, "BUNDLED-DXGI-BAD"),
		"ReShade64.dll": buildTestPE(true, "BUNDLED-RS64-BAD"),
		"ReShade.ini":   []byte("[GENERAL]\nBundledLumaINI=1\n"),
	})

	registry := NewDefaultRegistry(RegistryOptions{
		Client:   fetch.NewClient(cacheDir),
		LumaSpec: &fetch.ArtifactSpec{Name: "Luma-Prey.zip", LocalPath: lumaZipPath},
		LocalOverrides: map[string]string{
			planner.ProviderIDReShadeAddon: rsSrc,
			planner.ProviderIDD3DCompiler:  d3dcSrc,
		},
	})
	mgr := NewManager(backupsDir, shadersDir, registry)

	cfg := config.DefaultGameConfig("480490")
	cfg.Mods.Luma = true
	cfg.Mods.LumaMod = "Luma-Prey.zip"
	analysis := inspect.Analysis{Arch: inspect.ArchX64, GraphicsAPIs: []inspect.GraphicsAPI{inspect.APIDX11}}
	plan := planner.Build(cfg, analysis)

	res, err := mgr.Apply(t.Context(), Request{
		AppID:     "480490",
		GameName:  "Prey",
		TargetDir: gameDir,
		Arch:      inspect.ArchX64,
		Analysis:  analysis,
		Plan:      plan,
	})
	if err != nil {
		t.Fatalf("Luma Apply failed: %v", err)
	}
	if !res.Changed {
		t.Errorf("expected Changed=true on initial Luma apply")
	}

	// Verify dxgi.dll is Solas's ReShade Addon (not bundled Luma dxgi.dll) and ReShade.ini is owned by reshade-addon.
	gotDXGI, err := os.ReadFile(filepath.Join(gameDir, "dxgi.dll"))
	if err != nil || !bytes.Equal(gotDXGI, rsAddonBytes) {
		t.Fatalf("dxgi.dll mismatch: err=%v", err)
	}
	gotINI, err := os.ReadFile(filepath.Join(gameDir, "ReShade.ini"))
	if err != nil {
		t.Fatalf("read ReShade.ini: %v", err)
	}
	if strings.Contains(string(gotINI), "BundledLumaINI") || !strings.Contains(string(gotINI), "AddonPath=.\\") {
		t.Fatalf("ReShade.ini should be owned by reshade-addon with AddonPath, got:\n%s", gotINI)
	}
	if _, err := os.Stat(filepath.Join(gameDir, "ReShade64.dll")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("bundled ReShade64.dll must not be deployed")
	}

	// Verify Luma addon and nested shader subpaths were deployed.
	for rel, want := range map[string][]byte{
		"Luma-Prey.addon64":               lumaAddonBytes,
		"Luma/Shaders/hdr.hlsl":           lumaShaderBytes,
		"reshade-shaders/Shaders/Luma.fx": lumaFXBytes,
	} {
		got, err := os.ReadFile(filepath.Join(gameDir, filepath.FromSlash(rel)))
		if err != nil || !bytes.Equal(got, want) {
			t.Errorf("%s mismatch: err=%v", rel, err)
		}
	}

	// Idempotent re-apply.
	res2, err := mgr.Apply(t.Context(), Request{
		AppID:     "480490",
		GameName:  "Prey",
		TargetDir: gameDir,
		Arch:      inspect.ArchX64,
		Analysis:  analysis,
		Plan:      plan,
	})
	if err != nil || res2.Changed {
		t.Fatalf("re-Apply = (changed=%v, err=%v), want (false, nil)", res2.Changed, err)
	}

	// Tamper with a nested Luma shader -> drift must detect it.
	if err := os.WriteFile(filepath.Join(gameDir, "Luma", "Shaders", "hdr.hlsl"), []byte("TAMPERED"), 0o644); err != nil {
		t.Fatal(err)
	}
	st, err := mgr.Status("480490")
	if err != nil || !st.IsDrifted() || !strings.Contains(st.Drift.Summary(), "Modified: Luma/Shaders/hdr.hlsl") {
		t.Fatalf("expected drift on Luma/Shaders/hdr.hlsl, got state=%+v err=%v", st, err)
	}

	// Restore removes all Luma subpaths and prunes empty Luma/ and reshade-shaders/ directories.
	if _, err := mgr.Restore("480490"); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	for _, rel := range []string{"dxgi.dll", "d3dcompiler_47.dll", "ReShade.ini", "Luma-Prey.addon64", "Luma", "reshade-shaders"} {
		if _, err := os.Stat(filepath.Join(gameDir, rel)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("expected %s removed after restore, stat err=%v", rel, err)
		}
	}
}

func TestSpecialKDynamicINIReShadePluginThreeModAndRestore(t *testing.T) {
	tmp := t.TempDir()
	gameDir := filepath.Join(tmp, "game")
	backupsDir := filepath.Join(tmp, "backups")
	shadersDir := filepath.Join(tmp, "shaders")
	cacheDir := filepath.Join(tmp, "cache")
	srcDir := filepath.Join(tmp, "src")
	for _, d := range []string{gameDir, srcDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	// Pre-existing user d3d11.ini comment must be preserved surgically.
	origINI := "; User Special K notes\n[Render.FrameRate]\nTargetFPS=120\n"
	if err := os.WriteFile(filepath.Join(gameDir, "d3d11.ini"), []byte(origINI), 0o644); err != nil {
		t.Fatal(err)
	}

	rsAddonBytes := buildTestPE(true, "RS-ADDON-64")
	d3dcBytes := buildTestPE(true, "D3DC-64")
	rsSrc := filepath.Join(srcDir, "ReShade64.dll")
	d3dcSrc := filepath.Join(srcDir, "d3dcompiler_47.dll")
	if err := os.WriteFile(rsSrc, rsAddonBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(d3dcSrc, d3dcBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	skFixture := filepath.Join("testdata", "specialk_v26.7z")
	optiFixture := filepath.Join("testdata", "optiscaler_v0.7.7.7z")

	registry := NewDefaultRegistry(RegistryOptions{
		Client:          fetch.NewClient(cacheDir),
		SpecialKVersion: "SK_26_5_15",
		SpecialKSpec:    &fetch.ArtifactSpec{Name: "SpecialK_SK_26_5_15.7z", LocalPath: skFixture},
		OptiScalerSpec:  &fetch.ArtifactSpec{Name: "OptiScaler_v0.7.7.7z", LocalPath: optiFixture},
		LocalOverrides: map[string]string{
			planner.ProviderIDReShadeAddon: rsSrc,
			planner.ProviderIDD3DCompiler:  d3dcSrc,
		},
	})
	mgr := NewManager(backupsDir, shadersDir, registry)

	// 3-mod chain: Special K (d3d11.dll) + OptiScaler (winmm.dll) + ReShade Addon (PlugIns/ThirdParty/ReShade/ReShade64.dll).
	cfg := config.DefaultGameConfig("9001")
	cfg.Mods.SpecialK = true
	cfg.Mods.OptiScaler = true
	cfg.Mods.ReShade = config.ReShadeAddon
	cfg.Mods.ProxyDLL = "d3d11.dll"
	analysis := inspect.Analysis{Arch: inspect.ArchX64, GraphicsAPIs: []inspect.GraphicsAPI{inspect.APIDX11}}
	plan := planner.Build(cfg, analysis)

	res, err := mgr.Apply(t.Context(), Request{
		AppID:     "9001",
		GameName:  "Special K 3-Mod Game",
		TargetDir: gameDir,
		Arch:      inspect.ArchX64,
		Analysis:  analysis,
		Plan:      plan,
	})
	if err != nil {
		t.Fatalf("Special K 3-mod Apply failed: %v", err)
	}
	if !res.Changed {
		t.Errorf("expected Changed=true")
	}

	// Verify SpecialK64.dll deployed to d3d11.dll.
	gotProxy, err := os.ReadFile(filepath.Join(gameDir, "d3d11.dll"))
	if err != nil || !bytes.Contains(gotProxy, []byte("SPECIALK-64-V26")) {
		t.Fatalf("d3d11.dll does not contain SpecialK64 payload: err=%v", err)
	}

	// Verify ReShade deployed under PlugIns/ThirdParty/ReShade/ReShade64.dll.
	gotRS, err := os.ReadFile(filepath.Join(gameDir, "PlugIns", "ThirdParty", "ReShade", "ReShade64.dll"))
	if err != nil || !bytes.Equal(gotRS, rsAddonBytes) {
		t.Fatalf("ReShade plugin subpath mismatch: err=%v", err)
	}

	// Verify OptiScaler deployed to winmm.dll with LoadReshade=false.
	if _, err := os.Stat(filepath.Join(gameDir, "winmm.dll")); err != nil {
		t.Fatalf("expected winmm.dll deployed for OptiScaler: %v", err)
	}
	gotOptiINI, err := os.ReadFile(filepath.Join(gameDir, "OptiScaler.ini"))
	if err != nil || !strings.Contains(string(gotOptiINI), "LoadReshade=false") {
		t.Fatalf("expected OptiScaler.ini with LoadReshade=false, got (%q, %v)", gotOptiINI, err)
	}

	// Verify dynamic d3d11.ini preserved user settings and added [Plugin.System] + [Import.ReShade64].
	gotSKINI, err := os.ReadFile(filepath.Join(gameDir, "d3d11.ini"))
	if err != nil {
		t.Fatalf("read d3d11.ini: %v", err)
	}
	skINIText := string(gotSKINI)
	for _, want := range []string{
		"; User Special K notes",
		"TargetFPS=120",
		"[Plugin.System]",
		"LoadPlugins=true",
		"[Import.ReShade64]",
		"Architecture=x64",
		`Filename=PlugIns\ThirdParty\ReShade\ReShade64.dll`,
	} {
		if !strings.Contains(skINIText, want) {
			t.Errorf("d3d11.ini missing %q; full content:\n%s", want, skINIText)
		}
	}

	// Modifying mutable d3d11.ini on disk (e.g. via Special K overlay) must NOT trigger drift.
	if err := os.WriteFile(filepath.Join(gameDir, "d3d11.ini"), []byte(skINIText+"\n[Window.System]\nBorderless=true\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	st, err := mgr.Status("9001")
	if err != nil || !st.Applied || st.IsDrifted() {
		t.Fatalf("expected mutable d3d11.ini edit not to trigger drift, got state=%+v err=%v", st, err)
	}
	// Versioned pending check matches SK_26_5_15 and flags change for SK_26_6_0.
	if plan.HasPendingChanges(true, st.Manifest.ApplySignature, st.Manifest.PlanSummary, map[string]string{planner.ProviderIDSpecialK: "SK_26_5_15"}) {
		t.Errorf("expected HasPendingChanges=false for matching SpecialK version")
	}
	if !plan.HasPendingChanges(true, st.Manifest.ApplySignature, st.Manifest.PlanSummary, map[string]string{planner.ProviderIDSpecialK: "SK_26_6_0"}) {
		t.Errorf("expected HasPendingChanges=true when SpecialK version changes")
	}

	// Deleting d3d11.ini MUST trigger Missing drift.
	if err := os.Remove(filepath.Join(gameDir, "d3d11.ini")); err != nil {
		t.Fatal(err)
	}
	stMissing, err := mgr.Status("9001")
	if err != nil || !stMissing.IsDrifted() || !strings.Contains(stMissing.Drift.Summary(), "Missing: d3d11.ini") {
		t.Fatalf("expected Missing: d3d11.ini drift, got state=%+v err=%v", stMissing, err)
	}

	// Transition to Special K only: prunes PlugIns/ThirdParty/ReShade, removes winmm.dll, sets LoadPlugins=false.
	cfgSKOnly := config.DefaultGameConfig("9001")
	cfgSKOnly.Mods.SpecialK = true
	cfgSKOnly.Mods.ProxyDLL = "d3d11.dll"
	planSKOnly := planner.Build(cfgSKOnly, analysis)
	if _, err := mgr.Apply(t.Context(), Request{
		AppID:     "9001",
		GameName:  "Special K 3-Mod Game",
		TargetDir: gameDir,
		Arch:      inspect.ArchX64,
		Analysis:  analysis,
		Plan:      planSKOnly,
	}); err != nil {
		t.Fatalf("transition to Special K only failed: %v", err)
	}
	for _, removed := range []string{"PlugIns", "winmm.dll", "OptiScaler.ini", "ReShade.ini", "d3dcompiler_47.dll"} {
		if _, statErr := os.Stat(filepath.Join(gameDir, removed)); !errors.Is(statErr, os.ErrNotExist) {
			t.Errorf("expected %s cleaned up after switching to Special K only, stat err=%v", removed, statErr)
		}
	}
	gotSKOnlyINI, err := os.ReadFile(filepath.Join(gameDir, "d3d11.ini"))
	if err != nil || !strings.Contains(string(gotSKOnlyINI), "LoadPlugins=false") {
		t.Fatalf("expected LoadPlugins=false after disabling ReShade, got (%q, %v)", gotSKOnlyINI, err)
	}

	// Full Restore reverts d3d11.ini to original pre-Solas content and removes d3d11.dll.
	if _, err := mgr.Restore("9001"); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(gameDir, "d3d11.dll")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("expected d3d11.dll removed after restore, err=%v", err)
	}
	restoredINI, err := os.ReadFile(filepath.Join(gameDir, "d3d11.ini"))
	if err != nil || string(restoredINI) != origINI {
		t.Errorf("restored d3d11.ini = (%q, %v), want %q", restoredINI, err, origINI)
	}
}

func TestSpecialKX86ReShadePluginApply(t *testing.T) {
	tmp := t.TempDir()
	gameDir := filepath.Join(tmp, "game")
	backupsDir := filepath.Join(tmp, "backups")
	cacheDir := filepath.Join(tmp, "cache")
	srcDir := filepath.Join(tmp, "src")
	for _, d := range []string{gameDir, srcDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	rs32 := buildTestPE(false, "RS-32")
	d3dc32 := buildTestPE(false, "D3DC-32")
	rsSrc := filepath.Join(srcDir, "ReShade32.dll")
	d3dcSrc := filepath.Join(srcDir, "d3dcompiler_47.dll")
	if err := os.WriteFile(rsSrc, rs32, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(d3dcSrc, d3dc32, 0o644); err != nil {
		t.Fatal(err)
	}

	registry := NewDefaultRegistry(RegistryOptions{
		Client:       fetch.NewClient(cacheDir),
		SpecialKSpec: &fetch.ArtifactSpec{Name: "SpecialK_SK_26_5_15.7z", LocalPath: filepath.Join("testdata", "specialk_v26.7z")},
		LocalOverrides: map[string]string{
			planner.ProviderIDReShade:     rsSrc,
			planner.ProviderIDD3DCompiler: d3dcSrc,
		},
	})
	mgr := NewManager(backupsDir, filepath.Join(tmp, "shaders"), registry)

	cfg := config.DefaultGameConfig("9002")
	cfg.Mods.SpecialK = true
	cfg.Mods.ReShade = config.ReShadeStandard
	analysis := inspect.Analysis{Arch: inspect.ArchX86, GraphicsAPIs: []inspect.GraphicsAPI{inspect.APIDX9}}
	plan := planner.Build(cfg, analysis)

	if _, err := mgr.Apply(t.Context(), Request{
		AppID:     "9002",
		GameName:  "DX9 x86 Game",
		TargetDir: gameDir,
		Arch:      inspect.ArchX86,
		Analysis:  analysis,
		Plan:      plan,
	}); err != nil {
		t.Fatalf("Special K x86 Apply failed: %v", err)
	}

	gotProxy, err := os.ReadFile(filepath.Join(gameDir, "d3d9.dll"))
	if err != nil || !bytes.Contains(gotProxy, []byte("SPECIALK-32-V26")) {
		t.Fatalf("d3d9.dll missing SpecialK32 payload: err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(gameDir, "PlugIns", "ThirdParty", "ReShade", "ReShade32.dll")); err != nil {
		t.Fatalf("missing x86 ReShade plugin subpath: %v", err)
	}
	gotINI, err := os.ReadFile(filepath.Join(gameDir, "d3d9.ini"))
	if err != nil {
		t.Fatalf("read d3d9.ini: %v", err)
	}
	for _, want := range []string{
		"[Plugin.System]",
		"LoadPlugins=true",
		"[Import.ReShade32]",
		"Architecture=Win32",
		`Filename=PlugIns\ThirdParty\ReShade\ReShade32.dll`,
	} {
		if !strings.Contains(string(gotINI), want) {
			t.Errorf("d3d9.ini missing %q; content:\n%s", want, gotINI)
		}
	}
}

func TestOptiScalerPlusLumaCompanionDeduplicationAndRestore(t *testing.T) {
	tmp := t.TempDir()
	gameDir := filepath.Join(tmp, "game")
	backupsDir := filepath.Join(tmp, "backups")
	shadersDir := filepath.Join(tmp, "shaders")
	cacheDir := filepath.Join(tmp, "cache")
	srcDir := filepath.Join(tmp, "src")
	for _, d := range []string{gameDir, srcDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	optiMain := buildTestPE(true, "OPTISCALER-MAIN-64")
	optiFFX := buildTestPE(true, "OPTISCALER-FFX-DX12")
	optiUpscaler := buildTestPE(true, "OPTISCALER-FFX-UPSCALER")
	optiXeSS := buildTestPE(true, "OPTISCALER-XESS")
	rsAddon := buildTestPE(true, "SOLAS-RESHADE-ADDON-64")
	d3dc := buildTestPE(true, "SOLAS-D3DC-64")

	lumaAddon := buildTestPE(true, "LUMA-FF7R-ADDON-64")
	lumaFFXLoader := buildTestPE(true, "LUMA-FFX-LOADER-DX12")
	lumaUpscaler := buildTestPE(true, "LUMA-FFX-UPSCALER-OVERLAP")
	lumaXeSS := buildTestPE(true, "LUMA-XESS-OVERLAP")
	lumaDLSS := buildTestPE(true, "LUMA-NVNGX-DLSS")
	lumaFXC := buildTestPE(true, "LUMA-D3DCOMPILER-47")
	lumaShader := []byte("float4 PS() : SV_Target { return 1; }\n")

	optiZip := filepath.Join(srcDir, "OptiScaler_v0.7.9.zip")
	writeTestZip(t, optiZip, map[string][]byte{
		"OptiScaler.dll":                   optiMain,
		"amd_fidelityfx_dx12.dll":          optiFFX,
		"amd_fidelityfx_upscaler_dx12.dll": optiUpscaler,
		"libxess.dll":                      optiXeSS,
		"OptiScaler.ini":                   []byte("[Plugins]\nLoadReshade=false\n"),
	})

	lumaZip := filepath.Join(srcDir, "Luma-FF7R.zip")
	writeTestZip(t, lumaZip, map[string][]byte{
		"Luma-FF7R.addon":                  lumaAddon,
		"amd_fidelityfx_loader_dx12.dll":   lumaFFXLoader,
		"amd_fidelityfx_upscaler_dx12.dll": lumaUpscaler,
		"libxess.dll":                      lumaXeSS,
		"nvngx_dlss.dll":                   lumaDLSS,
		"Luma/d3dcompiler_47.dll":          lumaFXC,
		"Luma/Shaders/hdr.hlsl":            lumaShader,
		"Licenses/XeSS_LICENSE.txt":        []byte("license junk"),
		"dxgi.dll":                         buildTestPE(true, "LUMA-BUNDLED-DXGI"),
	})

	rsSrc := filepath.Join(srcDir, "ReShade64.dll")
	d3dcSrc := filepath.Join(srcDir, "d3dcompiler_47.dll")
	if err := os.WriteFile(rsSrc, rsAddon, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(d3dcSrc, d3dc, 0o644); err != nil {
		t.Fatal(err)
	}

	registry := NewDefaultRegistry(RegistryOptions{
		Client:         fetch.NewClient(cacheDir),
		OptiScalerSpec: &fetch.ArtifactSpec{Name: "OptiScaler_v0.7.9.zip", LocalPath: optiZip},
		LumaSpec:       &fetch.ArtifactSpec{Name: "Luma-FF7R.zip", LocalPath: lumaZip},
		LocalOverrides: map[string]string{
			planner.ProviderIDReShadeAddon: rsSrc,
			planner.ProviderIDD3DCompiler:  d3dcSrc,
		},
	})
	mgr := NewManager(backupsDir, shadersDir, registry)

	cfg := config.DefaultGameConfig("1462040")
	cfg.Mods.OptiScaler = true
	cfg.Mods.Luma = true
	cfg.Mods.LumaMod = "Luma-FF7R.zip"
	analysis := inspect.Analysis{Arch: inspect.ArchX64, GraphicsAPIs: []inspect.GraphicsAPI{inspect.APIDX12, inspect.APIDX11}}
	plan := planner.Build(cfg, analysis)

	if _, err := mgr.Apply(t.Context(), Request{
		AppID:     "1462040",
		GameName:  "FF7 Remake",
		TargetDir: gameDir,
		Arch:      inspect.ArchX64,
		Analysis:  analysis,
		Plan:      plan,
	}); err != nil {
		t.Fatalf("Apply OptiScaler + Luma failed: %v", err)
	}

	// Shared companion DLLs must be owned by OptiScaler; unique Luma companions must also be deployed.
	for rel, want := range map[string][]byte{
		"dxgi.dll":                         optiMain,
		"amd_fidelityfx_dx12.dll":          optiFFX,
		"amd_fidelityfx_upscaler_dx12.dll": optiUpscaler,
		"libxess.dll":                      optiXeSS,
		"amd_fidelityfx_loader_dx12.dll":   lumaFFXLoader,
		"nvngx_dlss.dll":                   lumaDLSS,
		"Luma/d3dcompiler_47.dll":          lumaFXC,
		"Luma-FF7R.addon":                  lumaAddon,
		"Luma/Shaders/hdr.hlsl":            lumaShader,
	} {
		got, err := os.ReadFile(filepath.Join(gameDir, filepath.FromSlash(rel)))
		if err != nil || !bytes.Equal(got, want) {
			t.Errorf("%s mismatch: err=%v", rel, err)
		}
	}
	if _, err := os.Stat(filepath.Join(gameDir, "Licenses")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Licenses directory must not be deployed, err=%v", err)
	}

	// Restore must cleanly remove every deployed file and Luma/ directory.
	if _, err := mgr.Restore("1462040"); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	entries, err := os.ReadDir(gameDir)
	if err != nil {
		t.Fatalf("ReadDir(gameDir): %v", err)
	}
	if len(entries) != 0 {
		t.Errorf("expected empty gameDir after restore, found %d entries", len(entries))
	}
}
