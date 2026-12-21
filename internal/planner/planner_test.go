package planner

import (
	"reflect"
	"strings"
	"testing"

	"github.com/phergul/solas/internal/config"
	"github.com/phergul/solas/internal/host"
	"github.com/phergul/solas/internal/inspect"
	"github.com/phergul/solas/internal/tweaks"
)

func TestBuildDLLChainingMatrix(t *testing.T) {
	dx12x64 := inspect.Analysis{
		Arch:         inspect.ArchX64,
		GraphicsAPIs: []inspect.GraphicsAPI{inspect.APIDX12},
	}
	dx9x86 := inspect.Analysis{
		Arch:         inspect.ArchX86,
		GraphicsAPIs: []inspect.GraphicsAPI{inspect.APIDX9},
	}
	glx64 := inspect.Analysis{
		Arch:         inspect.ArchX64,
		GraphicsAPIs: []inspect.GraphicsAPI{inspect.APIOpenGL},
	}

	tests := []struct {
		name           string
		mods           config.ModsConfig
		analysis       inspect.Analysis
		wantPrimary    string
		wantPrimaryPrv string
		wantChained    []string
		wantOverrides  string
		wantINIFiles   []string
	}{
		{
			name:        "no mods",
			mods:        config.ModsConfig{},
			analysis:    dx12x64,
			wantPrimary: "",
		},
		{
			name:           "reshade standard DX12",
			mods:           config.ModsConfig{ReShade: config.ReShadeStandard},
			analysis:       dx12x64,
			wantPrimary:    "dxgi.dll",
			wantPrimaryPrv: "ReShade",
			wantChained:    []string{"d3dcompiler_47.dll"},
			wantOverrides:  "dxgi=n,b;d3dcompiler_47=n",
			wantINIFiles:   []string{"ReShade.ini"},
		},
		{
			name:           "reshade addon standalone DX12",
			mods:           config.ModsConfig{ReShade: config.ReShadeAddon},
			analysis:       dx12x64,
			wantPrimary:    "dxgi.dll",
			wantPrimaryPrv: "ReShade Addon",
			wantChained:    []string{"d3dcompiler_47.dll"},
			wantOverrides:  "dxgi=n,b;d3dcompiler_47=n",
			wantINIFiles:   []string{"ReShade.ini"},
		},
		{
			name:           "renodx DX12",
			mods:           config.ModsConfig{RenoDX: true},
			analysis:       dx12x64,
			wantPrimary:    "dxgi.dll",
			wantPrimaryPrv: "ReShade Addon",
			wantChained:    []string{"d3dcompiler_47.dll", "renodx-*.addon64"},
			wantOverrides:  "dxgi=n,b;d3dcompiler_47=n",
			wantINIFiles:   []string{"ReShade.ini"},
		},
		{
			name:           "optiscaler only DX12",
			mods:           config.ModsConfig{OptiScaler: true},
			analysis:       dx12x64,
			wantPrimary:    "dxgi.dll",
			wantPrimaryPrv: "OptiScaler",
			wantChained:    nil,
			wantOverrides:  "dxgi=n,b",
			wantINIFiles:   []string{"OptiScaler.ini"},
		},
		{
			name:           "optiscaler only alt proxy winmm",
			mods:           config.ModsConfig{OptiScaler: true, AltProxyFallback: true},
			analysis:       dx12x64,
			wantPrimary:    "winmm.dll",
			wantPrimaryPrv: "OptiScaler",
			wantChained:    nil,
			wantOverrides:  "winmm=n,b",
			wantINIFiles:   []string{"OptiScaler.ini"},
		},
		{
			name:           "optiscaler + reshade standard chain",
			mods:           config.ModsConfig{OptiScaler: true, ReShade: config.ReShadeStandard},
			analysis:       dx12x64,
			wantPrimary:    "dxgi.dll",
			wantPrimaryPrv: "OptiScaler",
			wantChained:    []string{"ReShade64.dll", "d3dcompiler_47.dll"},
			wantOverrides:  "dxgi=n,b;d3dcompiler_47=n",
			wantINIFiles:   []string{"OptiScaler.ini", "ReShade.ini"},
		},
		{
			name:           "optiscaler + renodx standard chain",
			mods:           config.ModsConfig{OptiScaler: true, RenoDX: true, RenoDXAddon: "renodx-cp2077.addon64"},
			analysis:       dx12x64,
			wantPrimary:    "dxgi.dll",
			wantPrimaryPrv: "OptiScaler",
			wantChained:    []string{"ReShade64.dll", "d3dcompiler_47.dll", "renodx-cp2077.addon64"},
			wantOverrides:  "dxgi=n,b;d3dcompiler_47=n",
			wantINIFiles:   []string{"OptiScaler.ini", "ReShade.ini"},
		},
		{
			name:           "alt proxy fallback + reshade + renodx",
			mods:           config.ModsConfig{OptiScaler: true, ReShade: config.ReShadeStandard, RenoDX: true, AltProxyFallback: true},
			analysis:       dx12x64,
			wantPrimary:    "dxgi.dll",
			wantPrimaryPrv: "ReShade Addon",
			wantChained:    []string{"winmm.dll", "d3dcompiler_47.dll", "renodx-*.addon64"},
			wantOverrides:  "dxgi=n,b;winmm=n,b;d3dcompiler_47=n",
			wantINIFiles:   []string{"OptiScaler.ini", "ReShade.ini"},
		},
		{
			name:           "DX9 x86 reshade + optiscaler",
			mods:           config.ModsConfig{OptiScaler: true, ReShade: config.ReShadeStandard},
			analysis:       dx9x86,
			wantPrimary:    "d3d9.dll",
			wantPrimaryPrv: "OptiScaler",
			wantChained:    []string{"ReShade32.dll", "d3dcompiler_47.dll"},
			wantOverrides:  "d3d9=n,b;d3dcompiler_47=n",
			wantINIFiles:   []string{"OptiScaler.ini", "ReShade.ini"},
		},
		{
			name:           "OpenGL reshade",
			mods:           config.ModsConfig{ReShade: config.ReShadeStandard},
			analysis:       glx64,
			wantPrimary:    "opengl32.dll",
			wantPrimaryPrv: "ReShade",
			wantChained:    []string{"d3dcompiler_47.dll"},
			wantOverrides:  "opengl32=n,b;d3dcompiler_47=n",
			wantINIFiles:   []string{"ReShade.ini"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := config.DefaultGameConfig("1091500")
			cfg.Mods = tc.mods
			plan := Build(cfg, tc.analysis)

			if plan.PrimaryProxy.Filename != tc.wantPrimary {
				t.Errorf("PrimaryProxy.Filename = %q, want %q", plan.PrimaryProxy.Filename, tc.wantPrimary)
			}
			if tc.wantPrimaryPrv != "" && plan.PrimaryProxy.Provider != tc.wantPrimaryPrv {
				t.Errorf("PrimaryProxy.Provider = %q, want %q", plan.PrimaryProxy.Provider, tc.wantPrimaryPrv)
			}

			var gotChained []string
			for _, f := range plan.ChainedFiles {
				gotChained = append(gotChained, f.Filename)
			}
			if !reflect.DeepEqual(gotChained, tc.wantChained) {
				t.Errorf("ChainedFiles = %v, want %v", gotChained, tc.wantChained)
			}

			if plan.WineDLLOverrides != tc.wantOverrides {
				t.Errorf("WineDLLOverrides = %q, want %q", plan.WineDLLOverrides, tc.wantOverrides)
			}
			if tc.wantOverrides != "" && plan.Env["WINEDLLOVERRIDES"] != tc.wantOverrides {
				t.Errorf("Env[WINEDLLOVERRIDES] = %q, want %q", plan.Env["WINEDLLOVERRIDES"], tc.wantOverrides)
			}

			var gotINI []string
			for _, e := range plan.INIEdits {
				gotINI = append(gotINI, e.File)
			}
			if !reflect.DeepEqual(gotINI, tc.wantINIFiles) {
				t.Errorf("INIEdits = %v, want %v", gotINI, tc.wantINIFiles)
			}
		})
	}
}

func TestResolvePrimaryProxyAPIPriority(t *testing.T) {
	tests := []struct {
		name string
		apis []inspect.GraphicsAPI
		want string
	}{
		{"DX12 beats DX9 and OpenGL", []inspect.GraphicsAPI{inspect.APIOpenGL, inspect.APIDX9, inspect.APIDX12}, "dxgi.dll"},
		{"DX11 beats DX9 and OpenGL", []inspect.GraphicsAPI{inspect.APIOpenGL, inspect.APIDX9, inspect.APIDX11}, "dxgi.dll"},
		{"DX10 uses dxgi", []inspect.GraphicsAPI{inspect.APIDX10, inspect.APIDX9}, "dxgi.dll"},
		{"DX9 beats OpenGL", []inspect.GraphicsAPI{inspect.APIOpenGL, inspect.APIDX9}, "d3d9.dll"},
		{"OpenGL only", []inspect.GraphicsAPI{inspect.APIOpenGL}, "opengl32.dll"},
		{"Vulkan defaults to dxgi", []inspect.GraphicsAPI{inspect.APIVulkan}, "dxgi.dll"},
		{"Empty defaults to dxgi", nil, "dxgi.dll"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := ResolvePrimaryProxy(config.DefaultGameConfig("1"), inspect.Analysis{GraphicsAPIs: tc.apis})
			if got != tc.want {
				t.Errorf("ResolvePrimaryProxy(%v) = %q, want %q", tc.apis, got, tc.want)
			}
		})
	}
}

func TestBuildHDRRuntimeEnvAndWrapperOrder(t *testing.T) {
	tests := []struct {
		name         string
		cfg          config.GameConfig
		wantEnv      map[string]string
		wantWrappers []string
	}{
		{
			name: "Wayland HDR + NTSync + FSR4 + LSFG",
			cfg: config.GameConfig{
				AppID: "1",
				Tweaks: map[string]any{
					"hdr_mode":     "wayland",
					"ntsync":       true,
					"fsr4_upgrade": true,
					"lsfg_vk":      true,
				},
			},
			wantEnv: map[string]string{
				"PROTON_ENABLE_WAYLAND": "1",
				"PROTON_ENABLE_HDR":     "1",
				"DXVK_HDR":              "1",
				"PROTON_USE_NTSYNC":     "1",
				"PROTON_FSR4_UPGRADE":   "1",
				"ENABLE_LSFG":           "1",
			},
		},
		{
			name: "Gamescope HDR + VRR + GameMode + MangoHud ordering",
			cfg: config.GameConfig{
				AppID: "2",
				Tweaks: map[string]any{
					"hdr_mode":               "gamescope",
					"gamescope.width":        2560,
					"gamescope.height":       1440,
					"gamescope.refresh_rate": 144,
					"gamescope.vrr":          true,
					"gamemode":               true,
					"mangohud":               true,
				},
			},
			wantEnv: map[string]string{
				"DXVK_HDR": "1",
			},
			wantWrappers: []string{
				"gamescope", "-W", "2560", "-H", "1440", "-r", "144", "-f", "--hdr-enabled", "--adaptive-sync", "--",
				"gamemoderun",
				"mangohud",
			},
		},
		{
			name: "Standalone SDR Gamescope + MangoHud",
			cfg: config.GameConfig{
				AppID: "3",
				Tweaks: map[string]any{
					"gamescope":        true,
					"gamescope.width":  1920,
					"gamescope.height": 1080,
					"mangohud":         true,
				},
			},
			wantEnv: nil,
			wantWrappers: []string{
				"gamescope", "-W", "1920", "-H", "1080", "-f", "--",
				"mangohud",
			},
		},
		{
			name: "Gamescope with fullscreen toggled off omits -f",
			cfg: config.GameConfig{
				AppID: "3b",
				Tweaks: map[string]any{
					"gamescope":            true,
					"gamescope.width":      1920,
					"gamescope.height":     1080,
					"gamescope.fullscreen": false,
				},
			},
			wantEnv: nil,
			wantWrappers: []string{
				"gamescope", "-W", "1920", "-H", "1080", "--",
			},
		},
		{
			name: "Standalone HDR backing toggles without HDR Mode",
			cfg: config.GameConfig{
				AppID: "3c",
				Tweaks: map[string]any{
					"dxvk_hdr":      true,
					"proton_hdr":    true,
					"gamescope":     true,
					"gamescope.hdr": true,
				},
			},
			wantEnv: map[string]string{
				"DXVK_HDR":          "1",
				"PROTON_ENABLE_HDR": "1",
			},
			wantWrappers: []string{
				"gamescope", "-f", "--hdr-enabled", "--",
			},
		},
		{
			name: "Wayland driver without HDR",
			cfg: config.GameConfig{
				AppID: "4",
				Tweaks: map[string]any{
					"wayland_driver": true,
				},
			},
			wantEnv: map[string]string{
				"PROTON_ENABLE_WAYLAND": "1",
			},
		},
		{
			name: "ExtraEnv merges WINEDLLOVERRIDES",
			cfg: config.GameConfig{
				AppID: "5",
				Mods:  config.ModsConfig{ReShade: config.ReShadeStandard},
				ExtraEnv: map[string]string{
					"WINEDLLOVERRIDES": "nvapi64=n;dxgi=n,b",
					"PROTON_LOG":       "1",
				},
			},
			wantEnv: map[string]string{
				"WINEDLLOVERRIDES": "dxgi=n,b;d3dcompiler_47=n;nvapi64=n",
				"PROTON_LOG":       "1",
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			plan := Build(tc.cfg, inspect.Analysis{GraphicsAPIs: []inspect.GraphicsAPI{inspect.APIDX12}})
			if !reflect.DeepEqual(plan.Env, tc.wantEnv) {
				t.Errorf("Env =\n  %v\nwant:\n  %v", plan.Env, tc.wantEnv)
			}
			if !reflect.DeepEqual(plan.Wrappers, tc.wantWrappers) {
				t.Errorf("Wrappers = %v, want %v", plan.Wrappers, tc.wantWrappers)
			}
		})
	}
}

func TestBuildWarnings(t *testing.T) {
	eacAnalysis := inspect.Analysis{
		Arch:         inspect.ArchX64,
		GraphicsAPIs: []inspect.GraphicsAPI{inspect.APIDX12},
		AntiCheat:    []inspect.AntiCheat{inspect.AntiCheatEAC, inspect.AntiCheatBattlEye},
	}

	// No DLL mods -> no anti-cheat DLL injection warning.
	safeCfg := config.DefaultGameConfig("100")
	safeCfg.SetTweak("hdr_mode", "wayland")
	safePlan := Build(safeCfg, eacAnalysis)
	if safePlan.HasWarningCode(WarnAntiCheatDLLInjection) {
		t.Errorf("unexpected anti-cheat DLL injection warning when no mods are enabled")
	}

	// Enabling a DLL mod triggers Danger anti-cheat warning.
	modCfg := config.DefaultGameConfig("100")
	modCfg.Mods.ReShade = config.ReShadeStandard
	modPlan := Build(modCfg, eacAnalysis)
	if !modPlan.HasWarningCode(WarnAntiCheatDLLInjection) {
		t.Fatalf("expected anti_cheat_dll_injection warning, got %+v", modPlan.Warnings)
	}
	if modPlan.Warnings[0].Severity != SeverityDanger {
		t.Errorf("anti-cheat warning severity = %q, want %q", modPlan.Warnings[0].Severity, SeverityDanger)
	}

	// Native Linux + DLL mod warns.
	linuxPlan := Build(modCfg, inspect.Analysis{IsNativeLinux: true})
	if !linuxPlan.HasWarningCode("native_linux_dll_mods") {
		t.Errorf("expected native_linux_dll_mods warning, got %+v", linuxPlan.Warnings)
	}

	// Gamescope + WaylandDriver warns across direct and HDR-implied combinations.
	for _, tc := range []struct {
		name   string
		tweaks map[string]any
	}{
		{"HDRGamescope + WaylandDriver", map[string]any{"hdr_mode": "gamescope", "wayland_driver": true}},
		{"HDRWayland + Gamescope", map[string]any{"hdr_mode": "wayland", "gamescope": true}},
		{"Direct WaylandDriver + Gamescope", map[string]any{"wayland_driver": true, "gamescope": true}},
	} {
		conflictCfg := config.GameConfig{AppID: "200", Tweaks: tc.tweaks}
		conflictPlan := Build(conflictCfg, inspect.Analysis{})
		if !conflictPlan.HasWarningCode(WarnWaylandWithGamescope) {
			t.Errorf("%s: expected wayland_with_gamescope warning, got %+v", tc.name, conflictPlan.Warnings)
		}
	}
}

func TestPlanPreviewAndSummary(t *testing.T) {
	cfg := config.GameConfig{
		AppID: "1091500",
		Tweaks: map[string]any{
			"hdr_mode": "wayland",
			"gamemode": true,
		},
		Mods:      config.ModsConfig{OptiScaler: true, RenoDX: true},
		ExtraArgs: []string{"--launcher-skip"},
	}
	plan := Build(cfg, inspect.Analysis{
		Arch:         inspect.ArchX64,
		GraphicsAPIs: []inspect.GraphicsAPI{inspect.APIDX12},
	})

	wantSummary := "dxgi.dll (OptiScaler) → ReShade64.dll (ReShade Addon) + d3dcompiler_47.dll + renodx-*.addon64"
	if got := plan.DLLChainSummary(); got != wantSummary {
		t.Errorf("DLLChainSummary() = %q, want %q", got, wantSummary)
	}

	wantOverview := "3 env vars, gamemoderun, dxgi.dll (OptiScaler + ReShade Addon + RenoDX), 1 game arg"
	if got := plan.Summary(); got != wantOverview {
		t.Errorf("Summary() = %q, want %q", got, wantOverview)
	}

	cfgAlt := cfg
	cfgAlt.Mods.AltProxyFallback = true
	planAlt := Build(cfgAlt, inspect.Analysis{
		Arch:         inspect.ArchX64,
		GraphicsAPIs: []inspect.GraphicsAPI{inspect.APIDX12},
	})
	wantAltOverview := "3 env vars, gamemoderun, dxgi.dll (ReShade Addon + RenoDX), winmm.dll (OptiScaler), 1 game arg"
	if got := planAlt.Summary(); got != wantAltOverview {
		t.Errorf("alt proxy Summary() = %q, want %q", got, wantAltOverview)
	}

	wantCmd := `DXVK_HDR=1 PROTON_ENABLE_HDR=1 PROTON_ENABLE_WAYLAND=1 WINEDLLOVERRIDES="dxgi=n,b;d3dcompiler_47=n" gamemoderun %command% --launcher-skip`
	if got := plan.CommandPreview(); got != wantCmd {
		t.Errorf("CommandPreview() =\n  %q\nwant:\n  %q", got, wantCmd)
	}
}

func TestOptiScalerChainingDLSSSpoofingAndWarnings(t *testing.T) {
	dx12x64 := inspect.Analysis{
		Arch:         inspect.ArchX64,
		GraphicsAPIs: []inspect.GraphicsAPI{inspect.APIDX12},
	}

	cfgSolo := config.DefaultGameConfig("1091500")
	cfgSolo.Mods.OptiScaler = true
	planSolo := Build(cfgSolo, dx12x64)
	if planSolo.OptiScalerLoadReShade {
		t.Errorf("OptiScalerLoadReShade = true for OptiScaler alone, want false")
	}
	if planSolo.OptiScalerDLSSSpoof {
		t.Errorf("OptiScalerDLSSSpoof = true when disabled, want false")
	}

	// Enabling DLSSSpoofing adds PROTON_ENABLE_NVAPI=1, PROTON_FORCE_NVAPI=1, and nvapi64=n,b.
	cfgSpoof := config.DefaultGameConfig("1091500")
	cfgSpoof.Mods.OptiScaler = true
	cfgSpoof.Mods.DLSSSpoofing = true
	planSpoof := Build(cfgSpoof, dx12x64)
	if !planSpoof.OptiScalerDLSSSpoof {
		t.Errorf("OptiScalerDLSSSpoof = false, want true")
	}
	if planSpoof.Env["PROTON_ENABLE_NVAPI"] != "1" || planSpoof.Env["PROTON_FORCE_NVAPI"] != "1" {
		t.Errorf("expected PROTON_ENABLE_NVAPI=1 and PROTON_FORCE_NVAPI=1, got %v", planSpoof.Env)
	}
	if planSpoof.WineDLLOverrides != "dxgi=n,b;nvapi64=n,b" {
		t.Errorf("WineDLLOverrides = %q, want %q", planSpoof.WineDLLOverrides, "dxgi=n,b;nvapi64=n,b")
	}
	if planSolo.ApplySignature() == planSpoof.ApplySignature() {
		t.Errorf("ApplySignature should differ when DLSSSpoofing is toggled (%q)", planSpoof.ApplySignature())
	}

	// OptiScaler + ReShade sets LoadReShade=true; AltProxyFallback sets LoadReShade=false.
	cfgChain := config.DefaultGameConfig("1091500")
	cfgChain.Mods.OptiScaler = true
	cfgChain.Mods.ReShade = config.ReShadeAddon
	planChain := Build(cfgChain, dx12x64)
	if !planChain.OptiScalerLoadReShade {
		t.Errorf("OptiScalerLoadReShade = false for OptiScaler+ReShade, want true")
	}

	cfgChain.Mods.AltProxyFallback = true
	planAlt := Build(cfgChain, dx12x64)
	if planAlt.OptiScalerLoadReShade {
		t.Errorf("OptiScalerLoadReShade = true for AltProxyFallback+ReShade, want false")
	}

	// 32-bit x86 game warns when OptiScaler is enabled.
	planX86 := Build(cfgSolo, inspect.Analysis{
		Arch:         inspect.ArchX86,
		GraphicsAPIs: []inspect.GraphicsAPI{inspect.APIDX9},
	})
	if !planX86.HasWarningCode("optiscaler_x86_unsupported") {
		t.Errorf("expected optiscaler_x86_unsupported warning for x86 game, got %+v", planX86.Warnings)
	}
}

func TestPlannerCollisionsStickyProxyAndOverrideDedup(t *testing.T) {
	dx12x64 := inspect.Analysis{Arch: inspect.ArchX64, GraphicsAPIs: []inspect.GraphicsAPI{inspect.APIDX12}}
	dx9x64 := inspect.Analysis{Arch: inspect.ArchX64, GraphicsAPIs: []inspect.GraphicsAPI{inspect.APIDX9}}

	// ProxyDLL colliding with d3dcompiler_47.dll or winmm.dll (under AltProxyFallback+ReShade) falls back cleanly.
	cfgCol := config.DefaultGameConfig("1091500")
	cfgCol.Mods = config.ModsConfig{
		OptiScaler:       true,
		ReShade:          config.ReShadeStandard,
		AltProxyFallback: true,
		ProxyDLL:         "winmm.dll",
	}
	planCol := Build(cfgCol, dx12x64)
	if planCol.PrimaryProxy.Filename != "dxgi.dll" {
		t.Errorf("PrimaryProxy = %q, want dxgi.dll after collision fallback", planCol.PrimaryProxy.Filename)
	}
	if !planCol.HasWarningCode(WarnProxyDLLCollision) {
		t.Errorf("expected WarnProxyDLLCollision warning, got %+v", planCol.Warnings)
	}

	// Auto-persisted DX9 proxy updates cleanly to DX12 when game analysis updates.
	cfgAuto := config.DefaultGameConfig("22380")
	cfgAuto.Mods.ReShade = config.ReShadeStandard
	proxy, isAuto := ResolvePersistedProxyState(cfgAuto, cfgAuto.Mods, dx9x64)
	if proxy != "d3d9.dll" || !isAuto {
		t.Fatalf("DX9 persisted proxy = (%q, %v), want (d3d9.dll, true)", proxy, isAuto)
	}
	cfgAuto.Mods.ProxyDLL = proxy
	cfgAuto.Mods.ProxyDLLAuto = isAuto
	proxyAfterUpdate, autoAfterUpdate := ResolvePersistedProxyState(cfgAuto, cfgAuto.Mods, dx12x64)
	if proxyAfterUpdate != "" || autoAfterUpdate {
		t.Fatalf("DX12 updated proxy = (%q, %v), want (\"\", false)", proxyAfterUpdate, autoAfterUpdate)
	}

	// MergeWineDLLOverrides deduplicates by DLL name, replacing conflicting mode.
	if got := MergeWineDLLOverrides("dxgi=b,n;d3d11=b", "dxgi=n,b;d3dcompiler_47=n"); got != "dxgi=n,b;d3d11=b;d3dcompiler_47=n" {
		t.Errorf("MergeWineDLLOverrides = %q", got)
	}

	// DLSSSpoofing lists nvapi64.dll in ChainedFiles.
	cfgSpoof := config.DefaultGameConfig("1091500")
	cfgSpoof.Mods = config.ModsConfig{OptiScaler: true, DLSSSpoofing: true}
	planSpoof := Build(cfgSpoof, dx12x64)
	foundNVAPI := false
	for _, f := range planSpoof.ChainedFiles {
		if f.Filename == "nvapi64.dll" && f.Role == RoleSpoofing {
			foundNVAPI = true
		}
	}
	if !foundNVAPI {
		t.Errorf("expected nvapi64.dll in ChainedFiles when DLSSSpoofing is enabled, got %+v", planSpoof.ChainedFiles)
	}
	if planSpoof.ApplySignatureWithVersions(map[string]string{ProviderIDOptiScaler: "v0.7.6"}) ==
		planSpoof.ApplySignatureWithVersions(map[string]string{ProviderIDOptiScaler: "v0.7.7"}) {
		t.Errorf("ApplySignatureWithVersions should change when active OptiScaler version changes")
	}
	// Unrelated provider versions (ReShade is not active on planSpoof) must not affect signature.
	if planSpoof.ApplySignatureWithVersions(map[string]string{ProviderIDReShade: "6.4.1", ProviderIDOptiScaler: "v0.7.6"}) !=
		planSpoof.ApplySignatureWithVersions(map[string]string{ProviderIDReShade: "6.5.0", ProviderIDOptiScaler: "v0.7.6"}) {
		t.Errorf("ApplySignatureWithVersions should ignore versions for providers not active in the plan")
	}
}

func TestPlannerPendingChangesSummaryAndWarnings(t *testing.T) {
	dx11x64 := inspect.Analysis{Arch: inspect.ArchX64, GraphicsAPIs: []inspect.GraphicsAPI{inspect.APIDX11}}

	// WarnRenoDXNoMatch when RenoDX enabled without matched addon, and WarnFSR4NonDX12 on DX11.
	cfg := config.DefaultGameConfig("1091500")
	cfg.SetTweak("fsr4_upgrade", true)
	cfg.Mods.RenoDX = true
	cfg.ExtraArgs = []string{"-windowed"}
	plan := Build(cfg, dx11x64)

	if !plan.HasWarningCode(WarnRenoDXNoMatch) {
		t.Errorf("expected WarnRenoDXNoMatch, got %+v", plan.Warnings)
	}
	if !plan.HasWarningCode(WarnFSR4NonDX12) {
		t.Errorf("expected WarnFSR4NonDX12 on DX11 game, got %+v", plan.Warnings)
	}
	if sum := plan.Summary(); sum == "" || sum == "Default" {
		t.Errorf("expected non-default Summary(), got %q", sum)
	}

	// EffectiveCommand appends ExtraArgs after wrapped command.
	eff := plan.EffectiveCommand([]string{"/path/to/game.exe", "--skip-intro"})
	wantEff := []string{"/path/to/game.exe", "--skip-intro", "-windowed"}
	if len(eff) != len(wantEff) {
		t.Fatalf("EffectiveCommand = %q, want %q", eff, wantEff)
	}
	for i := range wantEff {
		if eff[i] != wantEff[i] {
			t.Errorf("EffectiveCommand[%d] = %q, want %q", i, eff[i], wantEff[i])
		}
	}

	// HasPendingChanges transitions (including versioned provider pins).
	sig := plan.ApplySignature()
	if !plan.HasPendingChanges(false, "", "", nil) {
		t.Errorf("expected pending changes when not yet applied")
	}
	if plan.HasPendingChanges(true, sig, plan.DLLChainSummary(), nil) {
		t.Errorf("expected no pending changes when applied signature matches")
	}
	if !plan.HasPendingChanges(true, "stale-sig", plan.DLLChainSummary(), nil) {
		t.Errorf("expected pending changes when applied signature differs")
	}
	pinnedVers := ProviderVersionsFromPreferences(config.Preferences{ReShadeVersion: "6.5.0", OptiScalerVersion: "v0.7.6"})
	sigPinned := plan.ApplySignatureWithVersions(pinnedVers)
	if plan.HasPendingChanges(true, sigPinned, plan.DLLChainSummary(), pinnedVers) {
		t.Errorf("expected no pending changes when pinned provider versions match")
	}
	if !plan.HasPendingChanges(true, sigPinned, plan.DLLChainSummary(), ProviderVersionsFromPreferences(config.Preferences{ReShadeVersion: "6.6.0"})) {
		t.Errorf("expected pending changes when active ReShade version pin changes")
	}
	if plan.HasPendingChanges(true, sigPinned, plan.DLLChainSummary(), ProviderVersionsFromPreferences(config.Preferences{ReShadeVersion: "6.5.0", OptiScalerVersion: "v0.7.7"})) {
		t.Errorf("changing inactive OptiScaler version must not trigger pending changes on a RenoDX-only plan")
	}
	emptyPlan := Build(config.DefaultGameConfig("1091500"), dx11x64)
	if emptyPlan.HasPendingChanges(false, "", "", nil) {
		t.Errorf("empty plan with nothing applied should not have pending changes")
	}
	if !emptyPlan.HasPendingChanges(true, sig, plan.DLLChainSummary(), nil) {
		t.Errorf("empty plan with previously applied mods should report pending removal")
	}

	// Non-proxy file mod plan must report HasFileMods() == true and compute non-empty signatures.
	nonProxyPlan := Plan{
		Arch: inspect.ArchX64,
		ChainedFiles: []PlannedFile{
			{Filename: "Luma/Shaders/hdr.hlsl", ProviderID: "luma", Provider: "Luma", Role: "asset"},
		},
	}
	if !nonProxyPlan.HasFileMods() {
		t.Errorf("expected HasFileMods() == true for non-proxy file mod plan")
	}
	if nonProxyPlan.ApplySignature() == "" || nonProxyPlan.DLLChainSummary() == "None" {
		t.Errorf("expected non-empty ApplySignature and DLLChainSummary for non-proxy plan")
	}
}

func TestEvaluateTweaksImplicationsHostGatingAndGPUHints(t *testing.T) {
	reg := tweaks.Default()
	waylandHost := host.Info{
		Session:   host.SessionWayland,
		GPUVendor: host.GPUNVIDIA,
		Binaries: map[string]bool{
			"gamescope":   true,
			"gamemoderun": false,
			"mangohud":    true,
		},
	}

	// Wayland HDR implies wayland_driver, proton_hdr, dxvk_hdr while keeping UserValue false.
	cfg := config.DefaultGameConfig("1091500")
	cfg.SetTweak("hdr_mode", "wayland")
	states := EvaluateTweaks(reg, cfg, waylandHost)

	for _, id := range []string{"wayland_driver", "proton_hdr", "dxvk_hdr"} {
		st := states[id]
		if st.UserValue != false {
			t.Errorf("%s UserValue = %v, want false", id, st.UserValue)
		}
		if st.EffectiveValue != true || !st.Implied {
			t.Errorf("%s EffectiveValue=%v Implied=%v, want true/true", id, st.EffectiveValue, st.Implied)
		}
		if st.ImpliedPill != "Preset" {
			t.Errorf("%s ImpliedPill = %q, want Preset", id, st.ImpliedPill)
		}
		if !strings.Contains(st.Subtitle, "Wayland Native HDR") {
			t.Errorf("%s Subtitle = %q, want mention of Wayland Native HDR", id, st.Subtitle)
		}
	}

	// OptiScaler DLSS spoofing implies proton_nvapi and proton_force_nvapi with a Mod pill while keeping UserValue intact.
	spoofCfg := config.DefaultGameConfig("1091500")
	spoofCfg.SetTweak("proton_nvapi", true)
	spoofCfg.Mods.OptiScaler = true
	spoofCfg.Mods.DLSSSpoofing = true
	spoofStates := EvaluateTweaks(reg, spoofCfg, waylandHost)
	for _, id := range []string{"proton_nvapi", "proton_force_nvapi"} {
		st := spoofStates[id]
		wantUser := id == "proton_nvapi"
		if st.UserValue != wantUser {
			t.Errorf("%s UserValue = %v, want %v", id, st.UserValue, wantUser)
		}
		if st.EffectiveValue != true || !st.Implied {
			t.Errorf("%s EffectiveValue=%v Implied=%v, want true/true", id, st.EffectiveValue, st.Implied)
		}
		if st.ImpliedPill != "Mod" {
			t.Errorf("%s ImpliedPill = %q, want Mod", id, st.ImpliedPill)
		}
		if !strings.Contains(st.Subtitle, "OptiScaler DLSS Spoofing") {
			t.Errorf("%s Subtitle = %q, want mention of OptiScaler DLSS Spoofing", id, st.Subtitle)
		}
	}
	// Turning DLSS spoofing off restores user values and clears implied state.
	spoofCfg.Mods.DLSSSpoofing = false
	clearedStates := EvaluateTweaks(reg, spoofCfg, waylandHost)
	if st := clearedStates["proton_nvapi"]; st.Implied || st.EffectiveValue != true {
		t.Errorf("proton_nvapi after disabling spoofing = %+v, want user value true and not implied", st)
	}
	if st := clearedStates["proton_force_nvapi"]; st.Implied || st.EffectiveValue != false {
		t.Errorf("proton_force_nvapi after disabling spoofing = %+v, want false and not implied", st)
	}
	// Every mod-implied tweak ID must exist in the default registry.
	for _, mi := range modImpliedTweaks(config.ModsConfig{OptiScaler: true, DLSSSpoofing: true}) {
		for id := range mi.implies {
			if _, ok := reg.Lookup(id); !ok {
				t.Errorf("mod-implied tweak %q not found in default registry", id)
			}
		}
	}

	// Missing binary gates gamemode.
	if gm := states["gamemode"]; gm.Available || !strings.Contains(gm.Subtitle, "Unavailable:") {
		t.Errorf("gamemode state = %+v, want unavailable", gm)
	}

	// Non-AMD GPU appends hint on fsr4_upgrade while keeping it available.
	if fsr := states["fsr4_upgrade"]; !fsr.Available || !strings.Contains(fsr.Subtitle, "NVIDIA") {
		t.Errorf("fsr4_upgrade state = %+v, want available with NVIDIA hint", fsr)
	}

	// X11 host shows warning subtitle on hdr_mode=wayland and gates wayland_driver.
	x11Host := host.Info{
		Session:   host.SessionX11,
		GPUVendor: host.GPUAMD,
		Binaries:  map[string]bool{"gamescope": false},
	}
	x11States := EvaluateTweaks(reg, cfg, x11Host)
	if hdr := x11States["hdr_mode"]; hdr.Available || !strings.Contains(hdr.Subtitle, "Warning:") || !strings.Contains(hdr.Subtitle, "X11") {
		t.Errorf("X11 hdr_mode state = %+v, want warning mentioning X11", hdr)
	}
	if wd := x11States["wayland_driver"]; wd.Available || !strings.Contains(wd.Subtitle, "Unavailable:") {
		t.Errorf("X11 wayland_driver state = %+v, want unavailable", wd)
	}

	// Gamescope HDR implies gamescope, gamescope.hdr, dxvk_hdr.
	gsCfg := config.DefaultGameConfig("1091500")
	gsCfg.SetTweak("hdr_mode", "gamescope")
	gsStates := EvaluateTweaks(reg, gsCfg, waylandHost)
	for _, id := range []string{"gamescope", "gamescope.hdr", "dxvk_hdr"} {
		st := gsStates[id]
		if st.EffectiveValue != true || !st.Implied || !strings.Contains(st.Subtitle, "Gamescope HDR") {
			t.Errorf("%s under Gamescope HDR = %+v", id, st)
		}
	}
	if fs := gsStates["gamescope.fullscreen"]; fs.EffectiveValue != true || fs.Implied {
		t.Errorf("gamescope.fullscreen = %+v, want default true and not implied", fs)
	}
}

func TestBuildWithRegistryEnvMergeCommaAndSemi(t *testing.T) {
	customJSON := `{
		"version": 1,
		"groups": [{"id": "g", "title": "G", "column": "right"}],
		"tweaks": [
			{
				"id": "a", "group": "g", "title": "A", "kind": "bool",
				"env": {"DXVK_HUD": "fps", "CUSTOM_SEMI": "one"},
				"env_merge": {"DXVK_HUD": "comma", "CUSTOM_SEMI": "semi"}
			},
			{
				"id": "b", "group": "g", "title": "B", "kind": "bool",
				"env": {"DXVK_HUD": "frametimes,fps", "CUSTOM_SEMI": "two"},
				"env_merge": {"DXVK_HUD": "comma", "CUSTOM_SEMI": "semi"}
			}
		]
	}`
	reg, err := tweaks.Parse([]byte(customJSON))
	if err != nil {
		t.Fatalf("Parse custom registry: %v", err)
	}

	cfg := config.GameConfig{
		AppID:  "1",
		Tweaks: map[string]any{"a": true, "b": true},
	}
	plan := BuildWithRegistry(reg, cfg, inspect.Analysis{})
	if plan.Env["DXVK_HUD"] != "fps,frametimes" {
		t.Errorf("DXVK_HUD = %q, want fps,frametimes", plan.Env["DXVK_HUD"])
	}
	if plan.Env["CUSTOM_SEMI"] != "one;two" {
		t.Errorf("CUSTOM_SEMI = %q, want one;two", plan.Env["CUSTOM_SEMI"])
	}
}

func TestBuildTargetExeOverrideAndFallbackWarning(t *testing.T) {
	analysis := inspect.Analysis{
		InstallDir:    "/games/Collection",
		PrimaryExe:    "/games/Collection/bin/game_dx12.exe",
		PrimaryRelExe: "bin/game_dx12.exe",
		TargetDir:     "/games/Collection/bin",
		Arch:          inspect.ArchX64,
		GraphicsAPIs:  []inspect.GraphicsAPI{inspect.APIDX12},
		Candidates: []inspect.ExecutableCandidate{
			{
				Path:         "/games/Collection/bin/game_dx12.exe",
				RelPath:      "bin/game_dx12.exe",
				TargetDir:    "/games/Collection/bin",
				Arch:         inspect.ArchX64,
				GraphicsAPIs: []inspect.GraphicsAPI{inspect.APIDX12},
			},
			{
				Path:         "/games/Collection/legacy/game_dx9.exe",
				RelPath:      "legacy/game_dx9.exe",
				TargetDir:    "/games/Collection/legacy",
				Arch:         inspect.ArchX86,
				GraphicsAPIs: []inspect.GraphicsAPI{inspect.APIDX9},
			},
		},
	}

	// Override to x86 DX9 candidate switches proxy to d3d9.dll, ReShade32.dll, and emits x86 OptiScaler warning.
	cfg := config.GameConfig{
		AppID:     "555",
		TargetExe: "legacy/game_dx9.exe",
		Mods: config.ModsConfig{
			OptiScaler: true,
			ReShade:    config.ReShadeStandard,
		},
	}
	plan := Build(cfg, analysis)
	if plan.Arch != inspect.ArchX86 {
		t.Errorf("Plan.Arch = %q, want x86", plan.Arch)
	}
	if plan.PrimaryProxy.Filename != "d3d9.dll" {
		t.Errorf("PrimaryProxy = %q, want d3d9.dll", plan.PrimaryProxy.Filename)
	}
	if len(plan.ChainedFiles) == 0 || plan.ChainedFiles[0].Filename != "ReShade32.dll" {
		t.Errorf("ChainedFiles = %+v, want ReShade32.dll first", plan.ChainedFiles)
	}
	if !plan.HasWarningCode(WarnOptiScalerX86) {
		t.Errorf("expected %s warning for x86 target exe", WarnOptiScalerX86)
	}
	if plan.HasWarningCode(WarnTargetExeNotFound) {
		t.Errorf("unexpected %s warning for matched candidate", WarnTargetExeNotFound)
	}

	// Missing override emits WarnTargetExeNotFound and falls back to Candidates[0].
	missingCfg := config.GameConfig{
		AppID:     "555",
		TargetExe: "bin/nonexistent.exe",
		Mods:      config.ModsConfig{ReShade: config.ReShadeStandard},
	}
	missingPlan := Build(missingCfg, analysis)
	if !missingPlan.HasWarningCode(WarnTargetExeNotFound) {
		t.Errorf("expected %s warning, got %+v", WarnTargetExeNotFound, missingPlan.Warnings)
	}
	if missingPlan.Arch != inspect.ArchX64 || missingPlan.PrimaryProxy.Filename != "dxgi.dll" {
		t.Errorf("fallback plan = (arch=%q, proxy=%q), want (x64, dxgi.dll)", missingPlan.Arch, missingPlan.PrimaryProxy.Filename)
	}
}

func TestBuildForRunMatchesBuildAcrossMatrix(t *testing.T) {
	baseCmd := []string{"/path/to/proton", "waitforexitandrun", "game.exe"}

	reshadeModes := []config.ReShadeMode{config.ReShadeOff, config.ReShadeStandard, config.ReShadeAddon}
	proxyOverrides := []string{"", "d3d9.dll", "d3d11", "winmm.dll", "../evil.dll"}

	// Exhaustive mod chaining matrix parity.
	for _, sk := range []bool{false, true} {
		for _, opti := range []bool{false, true} {
			for _, rs := range reshadeModes {
				for _, reno := range []bool{false, true} {
					for _, luma := range []bool{false, true} {
						for _, alt := range []bool{false, true} {
							for _, spoof := range []bool{false, true} {
								for _, proxy := range proxyOverrides {
									cfg := config.GameConfig{
										AppID: "1091500",
										Mods: config.ModsConfig{
											SpecialK:         sk,
											OptiScaler:       opti,
											ReShade:          rs,
											RenoDX:           reno,
											Luma:             luma,
											AltProxyFallback: alt,
											DLSSSpoofing:     spoof,
											ProxyDLL:         proxy,
										},
									}
									full := Build(cfg, inspect.Analysis{})
									cfg.Normalize() // BuildForRun expects Store.Load-normalized input.
									fast := BuildForRun(cfg)

									if fast.AppID != full.AppID {
										t.Fatalf("mods=%+v AppID=%q != %q", cfg.Mods, fast.AppID, full.AppID)
									}
									if !reflect.DeepEqual(fast.Env, full.Env) {
										t.Fatalf("mods=%+v Env=%v != %v", cfg.Mods, fast.Env, full.Env)
									}
									if fast.WineDLLOverrides != full.WineDLLOverrides {
										t.Fatalf("mods=%+v WineDLLOverrides=%q != %q", cfg.Mods, fast.WineDLLOverrides, full.WineDLLOverrides)
									}
									if !reflect.DeepEqual(fast.DLLOverrides, full.DLLOverrides) {
										t.Fatalf("mods=%+v DLLOverrides=%+v != %+v", cfg.Mods, fast.DLLOverrides, full.DLLOverrides)
									}
									if fast.PrimaryProxy != (PlannedFile{}) || len(fast.ChainedFiles) != 0 || len(fast.INIEdits) != 0 || len(fast.Warnings) != 0 {
										t.Fatalf("BuildForRun populated unused preview/apply fields: %+v", fast)
									}
								}
							}
						}
					}
				}
			}
		}
	}

	// Tweaks, unnormalized keys, ExtraEnv WINEDLLOVERRIDES merging, and ExtraArgs parity.
	cases := []config.GameConfig{
		{
			AppID: " 1091500 ",
			Tweaks: map[string]any{
				" hdr_mode ":             "gamescope",
				"gamescope.width":        float64(2560),
				"gamescope.height":       1440,
				"gamescope.refresh_rate": 144,
				"gamescope.vrr":          true,
				"gamemode":               true,
				"mangohud":               true,
				"ntsync":                 true,
			},
			Mods: config.ModsConfig{
				SpecialK:     true,
				OptiScaler:   true,
				RenoDX:       true,
				DLSSSpoofing: true,
				ProxyDLL:     "d3d11.dll",
			},
			ExtraEnv: map[string]string{
				" WINEDLLOVERRIDES ": "custom=n;dxgi=b",
				"PROTON_LOG":         "1",
				"BAD=KEY":            "ignored",
			},
			ExtraArgs: []string{"", "--launcher-skip", "-dx12"},
		},
		{
			AppID: "200",
			Tweaks: map[string]any{
				"hdr_mode":     "wayland",
				"fsr4_upgrade": true,
				"lsfg_vk":      true,
			},
		},
		{
			AppID: "300",
			Mods:  config.ModsConfig{ReShade: config.ReShadeStandard, ProxyDLL: "d3d9.dll"},
			ExtraEnv: map[string]string{
				"FOO": "bar",
			},
			ExtraArgs: []string{"-windowed"},
		},
	}

	for _, cfg := range cases {
		full := Build(cfg, inspect.Analysis{})
		cfg.Normalize() // BuildForRun expects Store.Load-normalized input.
		fast := BuildForRun(cfg)
		if !reflect.DeepEqual(fast.Env, full.Env) {
			t.Errorf("app=%s Env=%v != %v", cfg.AppID, fast.Env, full.Env)
		}
		if !reflect.DeepEqual(fast.Wrappers, full.Wrappers) {
			t.Errorf("app=%s Wrappers=%v != %v", cfg.AppID, fast.Wrappers, full.Wrappers)
		}
		if !reflect.DeepEqual(fast.ExtraArgs, full.ExtraArgs) {
			t.Errorf("app=%s ExtraArgs=%v != %v", cfg.AppID, fast.ExtraArgs, full.ExtraArgs)
		}
		if !reflect.DeepEqual(fast.EffectiveCommand(baseCmd), full.EffectiveCommand(baseCmd)) {
			t.Errorf("app=%s EffectiveCommand=%v != %v", cfg.AppID, fast.EffectiveCommand(baseCmd), full.EffectiveCommand(baseCmd))
		}
	}

	// Custom registry parity with comma/semi env merges.
	customJSON := `{
		"version": 1,
		"groups": [{"id": "g", "title": "G", "column": "right"}],
		"tweaks": [
			{
				"id": "a", "group": "g", "title": "A", "kind": "bool",
				"env": {"DXVK_HUD": "fps", "CUSTOM_SEMI": "one"},
				"env_merge": {"DXVK_HUD": "comma", "CUSTOM_SEMI": "semi"}
			},
			{
				"id": "b", "group": "g", "title": "B", "kind": "bool",
				"env": {"DXVK_HUD": "frametimes,fps", "CUSTOM_SEMI": "two"},
				"env_merge": {"DXVK_HUD": "comma", "CUSTOM_SEMI": "semi"}
			}
		]
	}`
	reg, err := tweaks.Parse([]byte(customJSON))
	if err != nil {
		t.Fatalf("Parse custom registry: %v", err)
	}
	customCfg := config.GameConfig{AppID: "1", Tweaks: map[string]any{"a": true, "b": true}}
	fullCustom := BuildWithRegistry(reg, customCfg, inspect.Analysis{})
	fastCustom := BuildForRunWithRegistry(reg, customCfg)
	if !reflect.DeepEqual(fastCustom.Env, fullCustom.Env) {
		t.Errorf("BuildForRunWithRegistry Env=%v != %v", fastCustom.Env, fullCustom.Env)
	}
}

func TestEvaluateModsAndTargetDirChange(t *testing.T) {
	amd := host.Info{GPUVendor: host.GPUAMD}
	nv := host.Info{GPUVendor: host.GPUNVIDIA}
	dlssOnly := inspect.Analysis{Upscalers: []inspect.Upscaler{inspect.UpscalerDLSS}}

	// Special K forces OptiScaler onto winmm.dll and forces AltProxy toggle active and insensitive.
	st := EvaluateMods(config.ModsConfig{OptiScaler: true, SpecialK: true, DLSSSpoofing: true, RenoDX: true, Luma: true}, dlssOnly, amd)
	if !st.AltProxyForced || !st.AltProxyEffective || st.AltProxySensitive || !strings.Contains(st.AltProxySubtitle, "Special K") {
		t.Errorf("expected AltProxyForced=true AltProxyEffective=true AltProxySensitive=false with Special K subtitle, got %+v", st)
	}
	// Without Special K, AltProxyEffective mirrors user AltProxyFallback and remains sensitive.
	stNoSK := EvaluateMods(config.ModsConfig{OptiScaler: true}, dlssOnly, amd)
	if stNoSK.AltProxyForced || stNoSK.AltProxyEffective || !stNoSK.AltProxySensitive {
		t.Errorf("expected AltProxyForced=false AltProxyEffective=false AltProxySensitive=true without Special K, got %+v", stNoSK)
	}
	if !st.DLSSSpoofAllowed || !st.DLSSSpoofEffective {
		t.Errorf("expected DLSS spoof allowed+effective on AMD, got %+v", st)
	}
	if !st.ReShadeForcedAddon || st.ReShadeForcedBy != "RenoDX and Luma" {
		t.Errorf("expected ReShade forced by RenoDX and Luma, got %+v", st)
	}

	// NVIDIA disables DLSS spoofing regardless of toggle.
	stNV := EvaluateMods(config.ModsConfig{OptiScaler: true, DLSSSpoofing: true}, dlssOnly, nv)
	if stNV.DLSSSpoofAllowed || stNV.DLSSSpoofEffective {
		t.Errorf("expected DLSS spoof disabled on NVIDIA, got %+v", stNV)
	}

	// HasTargetDirChanged detects clean path inequality only when applied with file mods.
	cfg := config.DefaultGameConfig("1091500")
	cfg.Mods.ReShade = config.ReShadeStandard
	plan := Build(cfg, inspect.Analysis{Arch: inspect.ArchX64})
	if !plan.HasTargetDirChanged(true, "/games/a/bin", "/games/a/bin/x64") {
		t.Errorf("expected target dir change to be detected")
	}
	if plan.HasTargetDirChanged(true, "/games/a/bin/", "/games/a/bin") {
		t.Errorf("equivalent clean paths should not report target dir change")
	}
	if plan.HasTargetDirChanged(false, "/games/a/bin", "/games/a/bin/x64") {
		t.Errorf("unapplied plan should not report target dir change")
	}
}

func TestOutdatedVCRuntimeWarning(t *testing.T) {
	outdated := inspect.Analysis{
		Arch:             inspect.ArchX64,
		MSVCP140Version:  "14.28.29334.0",
		OutdatedMSVCP140: true,
	}
	current := inspect.Analysis{
		Arch:             inspect.ArchX64,
		MSVCP140Version:  "14.51.36247.0",
		OutdatedMSVCP140: false,
	}

	// Luma with outdated prefix msvcp140.dll must emit WarnOutdatedVCRuntime with protontricks hint.
	lumaCfg := config.DefaultGameConfig("1462040")
	lumaCfg.Mods.Luma = true
	lumaCfg.Mods.LumaMod = "Luma-FF7R.zip"
	lumaPlan := Build(lumaCfg, outdated)
	if !lumaPlan.HasWarningCode(WarnOutdatedVCRuntime) {
		t.Fatalf("expected %s warning for Luma with outdated msvcp140.dll; warnings=%+v", WarnOutdatedVCRuntime, lumaPlan.Warnings)
	}
	var msg string
	for _, w := range lumaPlan.Warnings {
		if w.Code == WarnOutdatedVCRuntime {
			msg = w.Message
		}
	}
	if !strings.Contains(msg, "14.28.29334.0") || !strings.Contains(msg, "vcrun2022") {
		t.Errorf("unexpected outdated VC++ warning message: %q", msg)
	}

	// RenoDX with outdated prefix also emits WarnOutdatedVCRuntime.
	renoCfg := config.DefaultGameConfig("1245620")
	renoCfg.Mods.RenoDX = true
	renoCfg.Mods.RenoDXAddon = "renodx-eldenring.addon64"
	if !Build(renoCfg, outdated).HasWarningCode(WarnOutdatedVCRuntime) {
		t.Errorf("expected %s warning for RenoDX with outdated msvcp140.dll", WarnOutdatedVCRuntime)
	}

	// OptiScaler alone does not emit WarnOutdatedVCRuntime.
	optiCfg := config.DefaultGameConfig("1462040")
	optiCfg.Mods.OptiScaler = true
	if Build(optiCfg, outdated).HasWarningCode(WarnOutdatedVCRuntime) {
		t.Errorf("did not expect %s warning when only OptiScaler is enabled", WarnOutdatedVCRuntime)
	}

	// Current msvcp140.dll (14.40+) does not emit WarnOutdatedVCRuntime.
	if Build(lumaCfg, current).HasWarningCode(WarnOutdatedVCRuntime) {
		t.Errorf("did not expect %s warning for current msvcp140.dll", WarnOutdatedVCRuntime)
	}
}
