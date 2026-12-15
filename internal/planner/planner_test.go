package planner

import (
	"reflect"
	"testing"

	"github.com/phergul/solas/internal/config"
	"github.com/phergul/solas/internal/inspect"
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
				AppID:       "1",
				HDRMode:     config.HDRWayland,
				NTSync:      true,
				FSR4Upgrade: true,
				LSFGVK:      true,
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
				AppID:   "2",
				HDRMode: config.HDRGamescope,
				Gamescope: config.GamescopeConfig{
					Width:       2560,
					Height:      1440,
					RefreshRate: 144,
					VRR:         true,
				},
				GameMode: true,
				MangoHud: true,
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
				AppID:   "3",
				HDRMode: config.HDROff,
				Gamescope: config.GamescopeConfig{
					Enabled: true,
					Width:   1920,
					Height:  1080,
				},
				MangoHud: true,
			},
			wantEnv: nil,
			wantWrappers: []string{
				"gamescope", "-W", "1920", "-H", "1080", "-f", "--",
				"mangohud",
			},
		},
		{
			name: "Wayland driver without HDR",
			cfg: config.GameConfig{
				AppID:         "4",
				WaylandDriver: true,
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
	safeCfg.HDRMode = config.HDRWayland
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

	// Gamescope + WaylandDriver warns.
	conflictCfg := config.DefaultGameConfig("200")
	conflictCfg.HDRMode = config.HDRGamescope
	conflictCfg.WaylandDriver = true
	conflictPlan := Build(conflictCfg, inspect.Analysis{})
	if !conflictPlan.HasWarningCode("wayland_with_gamescope") {
		t.Errorf("expected wayland_with_gamescope warning, got %+v", conflictPlan.Warnings)
	}
}

func TestPlanPreviewAndSummary(t *testing.T) {
	cfg := config.GameConfig{
		AppID:     "1091500",
		HDRMode:   config.HDRWayland,
		GameMode:  true,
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
	if planSpoof.ApplySignatureWithVersions("6.4.1", "v0.7.6") == planSpoof.ApplySignatureWithVersions("6.5.0", "v0.7.6") {
		t.Errorf("ApplySignatureWithVersions should change when pinned ReShade version changes")
	}
}

func TestPlannerPendingChangesSummaryAndWarnings(t *testing.T) {
	dx11x64 := inspect.Analysis{Arch: inspect.ArchX64, GraphicsAPIs: []inspect.GraphicsAPI{inspect.APIDX11}}

	// WarnRenoDXNoMatch when RenoDX enabled without matched addon, and WarnFSR4NonDX12 on DX11.
	cfg := config.DefaultGameConfig("1091500")
	cfg.FSR4Upgrade = true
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

	// HasPendingChanges transitions.
	sig := plan.ApplySignature()
	if !plan.HasPendingChanges(false, "", "") {
		t.Errorf("expected pending changes when not yet applied")
	}
	if plan.HasPendingChanges(true, sig, plan.DLLChainSummary()) {
		t.Errorf("expected no pending changes when applied signature matches")
	}
	if !plan.HasPendingChanges(true, "stale-sig", plan.DLLChainSummary()) {
		t.Errorf("expected pending changes when applied signature differs")
	}
	emptyPlan := Build(config.DefaultGameConfig("1091500"), dx11x64)
	if emptyPlan.HasPendingChanges(false, "", "") {
		t.Errorf("empty plan with nothing applied should not have pending changes")
	}
	if !emptyPlan.HasPendingChanges(true, sig, plan.DLLChainSummary()) {
		t.Errorf("empty plan with previously applied mods should report pending removal")
	}
}
