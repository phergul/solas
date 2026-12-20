package apply

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/phergul/solas/internal/catalog"
	"github.com/phergul/solas/internal/config"
	"github.com/phergul/solas/internal/fetch"
	"github.com/phergul/solas/internal/inspect"
	"github.com/phergul/solas/internal/planner"
)

type matrixHarness struct {
	t               *testing.T
	gameDir         string
	prefixDir       string
	userRegPath     string
	backupsDir      string
	mgr             *Manager
	optiProvider    *OptiScalerProvider
	analysis        inspect.Analysis
	origDXGI        []byte
	origLibXeSS     []byte
	reshadeStd64    []byte
	reshadeAddon64  []byte
	d3dcomp64       []byte
	renodxAddon64   []byte
	opti77DLL       []byte
	opti76DLL       []byte
	opti77LibXeSS   []byte
	opti77FFXDX12   []byte
	opti77FFXVK     []byte
	opti77FakeNVAPI []byte
}

func newMatrixHarness(t *testing.T) *matrixHarness {
	t.Helper()

	root := t.TempDir()
	gameDir := filepath.Join(root, "game", "bin", "x64")
	prefixDir := filepath.Join(root, "compatdata", "1091500", "pfx")
	backupsDir := filepath.Join(root, "backups")
	shadersDir := filepath.Join(root, "shaders")
	cacheDir := filepath.Join(root, "cache")
	catalogPath := filepath.Join(root, "catalog.json")

	if err := os.MkdirAll(gameDir, 0o755); err != nil {
		t.Fatalf("mkdir gameDir: %v", err)
	}
	if err := os.MkdirAll(prefixDir, 0o755); err != nil {
		t.Fatalf("mkdir prefixDir: %v", err)
	}

	// Pre-existing vendor dxgi.dll and vendor libxess.dll in gameDir to test safe backup/restore of companions too.
	origDXGI := []byte("ORIGINAL-VENDOR-DXGI-DLL")
	origLibXeSS := []byte("ORIGINAL-VENDOR-LIBXESS-DLL")
	origUserReg := "WINE REGISTRY Version 2\n\n#arch=win64\n\n[Software\\\\Wine\\\\DllOverrides] 1700000000\n\"d3d11\"=\"native,builtin\"\n\"dxgi\"=\"builtin\"\n"
	if err := os.WriteFile(filepath.Join(gameDir, "dxgi.dll"), origDXGI, 0o644); err != nil {
		t.Fatalf("write orig dxgi.dll: %v", err)
	}
	if err := os.WriteFile(filepath.Join(gameDir, "libxess.dll"), origLibXeSS, 0o644); err != nil {
		t.Fatalf("write orig libxess.dll: %v", err)
	}
	userRegPath := filepath.Join(prefixDir, "user.reg")
	if err := os.WriteFile(userRegPath, []byte(origUserReg), 0o644); err != nil {
		t.Fatalf("write user.reg: %v", err)
	}

	opti77Archive, err := os.ReadFile(filepath.Join("testdata", "optiscaler_v0.7.7.7z"))
	if err != nil {
		t.Fatalf("read testdata optiscaler_v0.7.7.7z: %v", err)
	}
	opti76Archive, err := os.ReadFile(filepath.Join("testdata", "optiscaler_v0.7.6.7z"))
	if err != nil {
		t.Fatalf("read testdata optiscaler_v0.7.6.7z: %v", err)
	}

	reshadeStd64 := buildTestPE(true, "reshade-std-64-v6.5.0")
	reshadeAddon64 := buildTestPE(true, "reshade-addon-64-v6.5.0")
	d3dcomp64 := buildTestPE(true, "d3dcompiler-47-x64")
	renodxAddon64 := buildTestPE(true, "renodx-cp2077-addon64")
	opti77DLL := buildTestPE(true, "optiscaler-x64-v0.7.7")
	opti76DLL := buildTestPE(true, "optiscaler-x64-v0.7.6")
	opti77LibXeSS := buildTestPE(true, "libxess-x64-v0.7.7")
	opti77FFXDX12 := buildTestPE(true, "ffx-dx12-x64-v0.7.7")
	opti77FFXVK := buildTestPE(true, "ffx-vk-x64-v0.7.7")
	opti77FakeNVAPI := buildTestPE(true, "fakenvapi-x64-v0.7.7")

	sfxStd := buildTestSFXZip(t, map[string][]byte{
		"ReShade64.dll": reshadeStd64,
		"ReShade32.dll": buildTestPE(false, "reshade-std-32-v6.5.0"),
	})
	sfxAddon := buildTestSFXZip(t, map[string][]byte{
		"ReShade64.dll": reshadeAddon64,
		"ReShade32.dll": buildTestPE(false, "reshade-addon-32-v6.5.0"),
	})

	catClient := catalog.NewClient(catalogPath)
	if err := catClient.Save(catalog.Index{
		UpdatedAt: time.Now().UTC(),
		ReShade:   []catalog.Release{{Version: "6.5.0"}},
		OptiScaler: []catalog.Release{
			{Version: "v0.7.7", AssetURL: "https://example.invalid/OptiScaler_v0.7.7.7z"},
			{Version: "v0.7.6", AssetURL: "https://example.invalid/OptiScaler_v0.7.6.7z"},
		},
		RenoDX: []catalog.RenoDXMod{
			{
				GameName:   "Cyberpunk 2077",
				SteamAppID: "1091500",
				Addon64:    "renodx-cp2077.addon64",
				Addon64URL: "https://example.invalid/renodx-cp2077.addon64",
			},
		},
		RenoDXAssets: []catalog.RenoDXAsset{
			{
				Name:        "renodx-cp2077.addon64",
				DownloadURL: "https://example.invalid/renodx-cp2077.addon64",
				SHA256:      shaHex(renodxAddon64),
			},
		},
	}); err != nil {
		t.Fatalf("save catalog: %v", err)
	}

	fetchClient := fetch.NewClient(cacheDir)
	fetchClient.HTTPClient = &http.Client{
		Transport: testRoundTripper(func(r *http.Request) (*http.Response, error) {
			switch r.URL.Path {
			case "/ReShade_Setup_6.5.0.exe":
				return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(sfxStd)), Header: make(http.Header)}, nil
			case "/ReShade_Setup_6.5.0_Addon.exe":
				return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(sfxAddon)), Header: make(http.Header)}, nil
			case "/d3dcompiler_47_x64.dll":
				return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(d3dcomp64)), Header: make(http.Header)}, nil
			case "/renodx-cp2077.addon64":
				return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(renodxAddon64)), Header: make(http.Header)}, nil
			case "/OptiScaler_v0.7.7.7z":
				return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(opti77Archive)), Header: make(http.Header)}, nil
			case "/OptiScaler_v0.7.6.7z":
				return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(opti76Archive)), Header: make(http.Header)}, nil
			default:
				return &http.Response{StatusCode: 404, Body: io.NopCloser(strings.NewReader("not found: " + r.URL.Path)), Header: make(http.Header)}, nil
			}
		}),
	}

	registry := NewDefaultRegistry(RegistryOptions{
		Client:  fetchClient,
		Catalog: catClient,
		ReShadeSpec: &fetch.ArtifactSpec{
			Name:   "ReShade_Setup_6.5.0.exe",
			URL:    "https://example.invalid/ReShade_Setup_6.5.0.exe",
			SHA256: shaHex(sfxStd),
		},
		ReShadeAddonSpec: &fetch.ArtifactSpec{
			Name:   "ReShade_Setup_6.5.0_Addon.exe",
			URL:    "https://example.invalid/ReShade_Setup_6.5.0_Addon.exe",
			SHA256: shaHex(sfxAddon),
		},
		D3DCompiler47X64Spec: &fetch.ArtifactSpec{
			Name:   "d3dcompiler_47_x64.dll",
			URL:    "https://example.invalid/d3dcompiler_47_x64.dll",
			SHA256: shaHex(d3dcomp64),
		},
	})
	optiProvRaw, _ := registry.Lookup(planner.ProviderIDOptiScaler)
	optiProv := optiProvRaw.(*OptiScalerProvider)

	mgr := NewManager(backupsDir, shadersDir, registry)
	mgr.Now = func() time.Time { return time.Unix(1750000000, 0) }

	return &matrixHarness{
		t:               t,
		gameDir:         gameDir,
		prefixDir:       prefixDir,
		userRegPath:     userRegPath,
		backupsDir:      backupsDir,
		mgr:             mgr,
		optiProvider:    optiProv,
		origDXGI:        origDXGI,
		origLibXeSS:     origLibXeSS,
		reshadeStd64:    reshadeStd64,
		reshadeAddon64:  reshadeAddon64,
		d3dcomp64:       d3dcomp64,
		renodxAddon64:   renodxAddon64,
		opti77DLL:       opti77DLL,
		opti76DLL:       opti76DLL,
		opti77LibXeSS:   opti77LibXeSS,
		opti77FFXDX12:   opti77FFXDX12,
		opti77FFXVK:     opti77FFXVK,
		opti77FakeNVAPI: opti77FakeNVAPI,
		analysis: inspect.Analysis{
			TargetDir:    gameDir,
			Arch:         inspect.ArchX64,
			GraphicsAPIs: []inspect.GraphicsAPI{inspect.APIDX12},
		},
	}
}

func (h *matrixHarness) apply(mods config.ModsConfig) ApplyResult {
	h.t.Helper()
	cfg := config.DefaultGameConfig("1091500")
	cfg.Mods = mods
	plan := planner.Build(cfg, h.analysis)
	res, err := h.mgr.Apply(h.t.Context(), Request{
		AppID:      "1091500",
		GameName:   "Cyberpunk 2077",
		TargetDir:  h.gameDir,
		PrefixPath: h.prefixDir,
		Arch:       inspect.ArchX64,
		Analysis:   h.analysis,
		Plan:       plan,
	})
	if err != nil {
		h.t.Fatalf("Apply(%+v) failed: %v", mods, err)
	}
	return res
}

func (h *matrixHarness) assertFileBytes(name string, want []byte) {
	h.t.Helper()
	got, err := os.ReadFile(filepath.Join(h.gameDir, name))
	if err != nil {
		h.t.Fatalf("expected %s to exist: %v", name, err)
	}
	if !bytes.Equal(got, want) {
		h.t.Errorf("file %s content mismatch (got sha=%s, want sha=%s)", name, shaHex(got), shaHex(want))
	}
}

func (h *matrixHarness) assertFileMissing(name string) {
	h.t.Helper()
	if _, err := os.Stat(filepath.Join(h.gameDir, name)); !errors.Is(err, os.ErrNotExist) {
		h.t.Errorf("expected %s to be absent, err=%v", name, err)
	}
}

func (h *matrixHarness) readGameFile(name string) string {
	h.t.Helper()
	raw, err := os.ReadFile(filepath.Join(h.gameDir, name))
	if err != nil {
		h.t.Fatalf("read %s: %v", name, err)
	}
	return string(raw)
}

func (h *matrixHarness) readUserReg() string {
	h.t.Helper()
	raw, err := os.ReadFile(h.userRegPath)
	if err != nil {
		h.t.Fatalf("read user.reg: %v", err)
	}
	return string(raw)
}

func TestDLLChainingMatrixAllFiveRowsAndTransitions(t *testing.T) {
	t.Run("Row 1 ReShade alone and restore", func(t *testing.T) {
		h := newMatrixHarness(t)
		h.apply(config.ModsConfig{ReShade: config.ReShadeStandard})

		h.assertFileBytes("dxgi.dll", h.reshadeStd64)
		h.assertFileBytes("d3dcompiler_47.dll", h.d3dcomp64)
		h.assertFileBytes("libxess.dll", h.origLibXeSS)
		h.assertFileMissing("ReShade64.dll")
		h.assertFileMissing("OptiScaler.ini")
		h.assertFileMissing("winmm.dll")

		ini := h.readGameFile("ReShade.ini")
		if !strings.Contains(ini, "EffectSearchPaths=.\\,Z:") || strings.Contains(ini, "[ADDON]") {
			t.Errorf("unexpected Row 1 ReShade.ini:\n%s", ini)
		}
		reg := h.readUserReg()
		if !strings.Contains(reg, `"dxgi"="native,builtin"`) ||
			!strings.Contains(reg, `"d3dcompiler_47"="native"`) ||
			strings.Contains(reg, `"winmm"`) {
			t.Errorf("unexpected Row 1 user.reg:\n%s", reg)
		}

		if _, err := h.mgr.Restore("1091500"); err != nil {
			t.Fatalf("Restore failed: %v", err)
		}
		h.assertFileBytes("dxgi.dll", h.origDXGI)
		h.assertFileMissing("d3dcompiler_47.dll")
		h.assertFileMissing("ReShade.ini")
	})

	t.Run("Row 2 RenoDX alone and restore", func(t *testing.T) {
		h := newMatrixHarness(t)
		h.apply(config.ModsConfig{
			RenoDX:      true,
			RenoDXAddon: "renodx-cp2077.addon64",
		})

		h.assertFileBytes("dxgi.dll", h.reshadeAddon64)
		h.assertFileBytes("d3dcompiler_47.dll", h.d3dcomp64)
		h.assertFileBytes("renodx-cp2077.addon64", h.renodxAddon64)
		h.assertFileMissing("ReShade64.dll")
		h.assertFileMissing("OptiScaler.ini")

		ini := h.readGameFile("ReShade.ini")
		if !strings.Contains(ini, "[ADDON]") || !strings.Contains(ini, `AddonPath=.\`) {
			t.Errorf("Row 2 ReShade.ini missing [ADDON]:\n%s", ini)
		}
		reg := h.readUserReg()
		if !strings.Contains(reg, `"dxgi"="native,builtin"`) || !strings.Contains(reg, `"d3dcompiler_47"="native"`) {
			t.Errorf("unexpected Row 2 user.reg:\n%s", reg)
		}

		if _, err := h.mgr.Restore("1091500"); err != nil {
			t.Fatalf("Restore failed: %v", err)
		}
		h.assertFileBytes("dxgi.dll", h.origDXGI)
		h.assertFileMissing("renodx-cp2077.addon64")
		h.assertFileMissing("d3dcompiler_47.dll")
		h.assertFileMissing("ReShade.ini")
	})

	t.Run("Row 3 OptiScaler alone companions template DLSS spoofing pinned version and restore", func(t *testing.T) {
		h := newMatrixHarness(t)

		// Default dxgi.dll + companions + default OptiScaler.ini template (no fakenvapi when DLSSSpoofing=false).
		h.apply(config.ModsConfig{OptiScaler: true})

		h.assertFileBytes("dxgi.dll", h.opti77DLL)
		h.assertFileBytes("libxess.dll", h.opti77LibXeSS)
		h.assertFileBytes("amd_fidelityfx_dx12.dll", h.opti77FFXDX12)
		h.assertFileBytes("amd_fidelityfx_vk.dll", h.opti77FFXVK)
		h.assertFileMissing("winmm.dll")
		h.assertFileMissing("nvapi64.dll")
		h.assertFileMissing("fakenvapi.ini")
		h.assertFileMissing("setup_linux.sh")

		// Seeded from template: preserves [Spoofing] Dxgi=auto and [Upscalers] defaults, sets LoadReshade=false.
		optiINI := h.readGameFile("OptiScaler.ini")
		for _, want := range []string{
			"; OptiScaler default template",
			"[Spoofing]",
			"Dxgi=auto",
			"[Plugins]",
			"LoadReshade=false",
		} {
			if !strings.Contains(optiINI, want) {
				t.Errorf("Row 3 OptiScaler.ini missing %q:\n%s", want, optiINI)
			}
		}

		// Enable DLSSSpoofing -> deploys bundled fakenvapi (nvapi64.dll + fakenvapi.ini) + nvapi64 override.
		h.apply(config.ModsConfig{OptiScaler: true, DLSSSpoofing: true})
		h.assertFileBytes("nvapi64.dll", h.opti77FakeNVAPI)
		if fnINI := h.readGameFile("fakenvapi.ini"); !strings.Contains(fnINI, "[FakeNVAPI]") {
			t.Errorf("expected fakenvapi.ini deployed, got: %s", fnINI)
		}
		if regSpoof := h.readUserReg(); !strings.Contains(regSpoof, `"nvapi64"="native,builtin"`) {
			t.Errorf("expected nvapi64 override in user.reg:\n%s", regSpoof)
		}

		// Pin OptiScalerVersion to v0.7.6 + switch to winmm.dll AltProxyFallback + disable DLSSSpoofing.
		// Vendor dxgi.dll must be restored, nvapi64.dll/fakenvapi.ini and removed v0.7.7-only companions cleaned up.
		h.optiProvider.Version = "v0.7.6"
		h.apply(config.ModsConfig{
			OptiScaler:       true,
			AltProxyFallback: true,
			DLSSSpoofing:     false,
		})

		h.assertFileBytes("dxgi.dll", h.origDXGI)
		h.assertFileBytes("winmm.dll", h.opti76DLL)
		h.assertFileMissing("nvapi64.dll")
		h.assertFileMissing("fakenvapi.ini")
		h.assertFileMissing("amd_fidelityfx_vk.dll")

		reg2 := h.readUserReg()
		if !strings.Contains(reg2, `"dxgi"="builtin"`) ||
			!strings.Contains(reg2, `"winmm"="native,builtin"`) ||
			strings.Contains(reg2, `"nvapi64"`) {
			t.Errorf("Row 3 winmm user.reg unexpected:\n%s", reg2)
		}

		if _, err := h.mgr.Restore("1091500"); err != nil {
			t.Fatalf("Restore failed: %v", err)
		}
		h.assertFileBytes("dxgi.dll", h.origDXGI)
		h.assertFileBytes("libxess.dll", h.origLibXeSS)
		for _, gone := range []string{"winmm.dll", "OptiScaler.ini", "amd_fidelityfx_dx12.dll", "libxess_dx11.dll"} {
			h.assertFileMissing(gone)
		}
	})

	t.Run("Row 4 and Row 5 OptiScaler+RenoDX -> AltProxy -> OptiScaler OFF -> Restore Vanilla", func(t *testing.T) {
		h := newMatrixHarness(t)

		// Step 1: Row 4 - OptiScaler + RenoDX (dxgi=OptiScaler, ReShade64=Addon, companions, d3dcompiler_47, .addon64, LoadReshade=true).
		resRow4 := h.apply(config.ModsConfig{
			OptiScaler:  true,
			RenoDX:      true,
			RenoDXAddon: "renodx-cp2077.addon64",
		})
		if !resRow4.Changed || !resRow4.UserRegUpdated {
			t.Errorf("Row 4 unexpected ApplyResult: %+v", resRow4)
		}

		h.assertFileBytes("dxgi.dll", h.opti77DLL)
		h.assertFileBytes("ReShade64.dll", h.reshadeAddon64)
		h.assertFileBytes("d3dcompiler_47.dll", h.d3dcomp64)
		h.assertFileBytes("renodx-cp2077.addon64", h.renodxAddon64)
		h.assertFileBytes("libxess.dll", h.opti77LibXeSS)
		h.assertFileBytes("amd_fidelityfx_dx12.dll", h.opti77FFXDX12)
		h.assertFileBytes("amd_fidelityfx_vk.dll", h.opti77FFXVK)
		h.assertFileMissing("winmm.dll")

		optiINI := h.readGameFile("OptiScaler.ini")
		if !strings.Contains(optiINI, "LoadReshade=true") || !strings.Contains(optiINI, "Dxgi=auto") {
			t.Errorf("Row 4 OptiScaler.ini unexpected:\n%s", optiINI)
		}

		// Simulate user switching upscaler in-game via Insert overlay and saving OptiScaler.ini!
		userSavedINI := strings.Replace(optiINI, "Dx12Upscaler=auto", "Dx12Upscaler=fsr31", 1)
		if err := os.WriteFile(filepath.Join(h.gameDir, "OptiScaler.ini"), []byte(userSavedINI), 0o644); err != nil {
			t.Fatalf("simulate in-game OptiScaler.ini save: %v", err)
		}

		// Step 2: Row 5 - Enable AltProxyFallback (dxgi=ReShade Addon, winmm=OptiScaler, ReShade64 removed, LoadReshade=false).
		// Must preserve user's in-game Dx12Upscaler=fsr31 while surgically flipping LoadReshade=false!
		resRow5 := h.apply(config.ModsConfig{
			OptiScaler:       true,
			AltProxyFallback: true,
			RenoDX:           true,
			RenoDXAddon:      "renodx-cp2077.addon64",
		})
		if !resRow5.Changed || !resRow5.UserRegUpdated {
			t.Errorf("Row 5 unexpected ApplyResult: %+v", resRow5)
		}

		h.assertFileBytes("dxgi.dll", h.reshadeAddon64)
		h.assertFileBytes("winmm.dll", h.opti77DLL)
		h.assertFileBytes("d3dcompiler_47.dll", h.d3dcomp64)
		h.assertFileBytes("renodx-cp2077.addon64", h.renodxAddon64)
		h.assertFileMissing("ReShade64.dll")

		optiINI5 := h.readGameFile("OptiScaler.ini")
		if !strings.Contains(optiINI5, "Dx12Upscaler=fsr31") || !strings.Contains(optiINI5, "LoadReshade=false") {
			t.Errorf("Row 5 OptiScaler.ini clobbered in-game setting or missed LoadReshade=false:\n%s", optiINI5)
		}
		regRow5 := h.readUserReg()
		if !strings.Contains(regRow5, `"dxgi"="native,builtin"`) ||
			!strings.Contains(regRow5, `"winmm"="native,builtin"`) ||
			!strings.Contains(regRow5, `"d3dcompiler_47"="native"`) {
			t.Errorf("Row 5 user.reg missing expected overrides:\n%s", regRow5)
		}

		// Step 3: Transition back to Row 4 (OptiScaler+RenoDX primary chain) before testing OptiScaler OFF.
		h.apply(config.ModsConfig{
			OptiScaler:  true,
			RenoDX:      true,
			RenoDXAddon: "renodx-cp2077.addon64",
		})
		h.assertFileBytes("dxgi.dll", h.opti77DLL)
		h.assertFileBytes("ReShade64.dll", h.reshadeAddon64)
		h.assertFileMissing("winmm.dll")
		if optiBack4 := h.readGameFile("OptiScaler.ini"); !strings.Contains(optiBack4, "Dx12Upscaler=fsr31") || !strings.Contains(optiBack4, "LoadReshade=true") {
			t.Errorf("Row 5 -> Row 4 OptiScaler.ini unexpected:\n%s", optiBack4)
		}
		if regBack4 := h.readUserReg(); strings.Contains(regBack4, `"winmm"`) {
			t.Errorf("expected winmm override removed on Row 5 -> Row 4 transition:\n%s", regBack4)
		}

		// Step 4: Turn OptiScaler OFF while RenoDX stays ON (Row 4 -> Row 2).
		// ReShade Addon re-promoted to dxgi.dll; ReShade64.dll, OptiScaler.ini, and created companions removed;
		// pre-existing vendor libxess.dll restored byte-for-byte!
		resOptiOff := h.apply(config.ModsConfig{
			OptiScaler:  false,
			RenoDX:      true,
			RenoDXAddon: "renodx-cp2077.addon64",
		})
		if !resOptiOff.Changed {
			t.Errorf("expected Changed=true when turning OptiScaler OFF")
		}

		h.assertFileBytes("dxgi.dll", h.reshadeAddon64)
		h.assertFileBytes("d3dcompiler_47.dll", h.d3dcomp64)
		h.assertFileBytes("renodx-cp2077.addon64", h.renodxAddon64)
		h.assertFileBytes("libxess.dll", h.origLibXeSS)
		for _, gone := range []string{
			"ReShade64.dll",
			"OptiScaler.ini",
			"winmm.dll",
			"libxess_dx11.dll",
			"amd_fidelityfx_dx12.dll",
			"amd_fidelityfx_vk.dll",
			"amd_fidelityfx_upscaler_dx12.dll",
		} {
			h.assertFileMissing(gone)
		}

		regOptiOff := h.readUserReg()
		if !strings.Contains(regOptiOff, `"dxgi"="native,builtin"`) ||
			!strings.Contains(regOptiOff, `"d3dcompiler_47"="native"`) ||
			strings.Contains(regOptiOff, `"winmm"`) {
			t.Errorf("user.reg after OptiScaler OFF unexpected:\n%s", regOptiOff)
		}

		// Simulate an unrelated runtime key added to user.reg while playing.
		withRuntime := regOptiOff + "\n[Software\\\\CyberpunkRuntime] 1750000100\n\"Seen\"=\"1\"\n"
		if err := os.WriteFile(h.userRegPath, []byte(withRuntime), 0o644); err != nil {
			t.Fatalf("append runtime section: %v", err)
		}

		// Step 5: Restore Vanilla -> vendor dxgi.dll and libxess.dll intact, all mod files removed,
		// user.reg surgically reverted (preserving pre-existing keys and runtime section), backups deleted.
		restoreRes, err := h.mgr.Restore("1091500")
		if err != nil {
			t.Fatalf("Restore Vanilla failed: %v", err)
		}
		if !restoreRes.Restored || !restoreRes.UserRegReverted {
			t.Errorf("unexpected RestoreResult: %+v", restoreRes)
		}

		h.assertFileBytes("dxgi.dll", h.origDXGI)
		h.assertFileBytes("libxess.dll", h.origLibXeSS)
		for _, gone := range []string{"ReShade64.dll", "winmm.dll", "d3dcompiler_47.dll", "renodx-cp2077.addon64", "ReShade.ini", "OptiScaler.ini"} {
			h.assertFileMissing(gone)
		}

		finalReg := h.readUserReg()
		if !strings.Contains(finalReg, `"dxgi"="builtin"`) ||
			!strings.Contains(finalReg, `"d3d11"="native,builtin"`) ||
			!strings.Contains(finalReg, `[Software\\CyberpunkRuntime]`) ||
			strings.Contains(finalReg, `"d3dcompiler_47"`) ||
			strings.Contains(finalReg, `"winmm"`) {
			t.Errorf("final user.reg after Restore Vanilla unexpected:\n%s", finalReg)
		}

		if _, statErr := os.Stat(filepath.Join(h.backupsDir, "1091500")); !errors.Is(statErr, os.ErrNotExist) {
			t.Errorf("expected backup directory removed after Restore Vanilla, statErr=%v", statErr)
		}
	})

	t.Run("OptiScaler+ReShade Standard -> OptiScaler OFF re-promotes ReShade Standard", func(t *testing.T) {
		h := newMatrixHarness(t)

		h.apply(config.ModsConfig{
			OptiScaler: true,
			ReShade:    config.ReShadeStandard,
		})
		h.assertFileBytes("dxgi.dll", h.opti77DLL)
		h.assertFileBytes("ReShade64.dll", h.reshadeStd64)
		h.assertFileBytes("d3dcompiler_47.dll", h.d3dcomp64)
		h.assertFileBytes("amd_fidelityfx_dx12.dll", h.opti77FFXDX12)

		h.apply(config.ModsConfig{
			OptiScaler: false,
			ReShade:    config.ReShadeStandard,
		})
		h.assertFileBytes("dxgi.dll", h.reshadeStd64)
		h.assertFileBytes("d3dcompiler_47.dll", h.d3dcomp64)
		h.assertFileBytes("libxess.dll", h.origLibXeSS)
		h.assertFileMissing("ReShade64.dll")
		h.assertFileMissing("OptiScaler.ini")
		h.assertFileMissing("amd_fidelityfx_dx12.dll")

		if _, err := h.mgr.Restore("1091500"); err != nil {
			t.Fatalf("Restore failed: %v", err)
		}
		h.assertFileBytes("dxgi.dll", h.origDXGI)
		h.assertFileBytes("libxess.dll", h.origLibXeSS)
		h.assertFileMissing("d3dcompiler_47.dll")
		h.assertFileMissing("ReShade.ini")
	})
}
