package planner

import (
	"reflect"
	"testing"

	"github.com/phergul/solas/internal/config"
	"github.com/phergul/solas/internal/inspect"
)

func TestBuildLumaAndSpecialKChainingMatrix(t *testing.T) {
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
		name               string
		mods               config.ModsConfig
		analysis           inspect.Analysis
		wantPrimary        string
		wantPrimaryID      string
		wantChained        []string
		wantOverrides      string
		wantINIFiles       []string
		wantOptiReShade    bool
		wantSpecialKReSh   bool
		wantWarnings       []string
		wantAbsentWarnings []string
	}{
		{
			name:               "Luma only x64",
			mods:               config.ModsConfig{Luma: true, LumaMod: "Luma-Prey.zip"},
			analysis:           dx12x64,
			wantPrimary:        "dxgi.dll",
			wantPrimaryID:      ProviderIDReShadeAddon,
			wantChained:        []string{"d3dcompiler_47.dll", "Luma-Prey.zip"},
			wantOverrides:      "dxgi=n,b;d3dcompiler_47=n",
			wantINIFiles:       []string{"ReShade.ini"},
			wantAbsentWarnings: []string{WarnLumaNoMatch, WarnRenoDXWithLuma, WarnSpecialKHDRConflict},
		},
		{
			name:               "Luma unmatched emits warning",
			mods:               config.ModsConfig{Luma: true},
			analysis:           dx12x64,
			wantPrimary:        "dxgi.dll",
			wantPrimaryID:      ProviderIDReShadeAddon,
			wantChained:        []string{"d3dcompiler_47.dll", "luma-*.zip"},
			wantOverrides:      "dxgi=n,b;d3dcompiler_47=n",
			wantINIFiles:       []string{"ReShade.ini"},
			wantWarnings:       []string{WarnLumaNoMatch},
			wantAbsentWarnings: []string{WarnRenoDXWithLuma},
		},
		{
			name:          "RenoDX + Luma emits overlap warning",
			mods:          config.ModsConfig{RenoDX: true, RenoDXAddon: "renodx-prey.addon64", Luma: true, LumaMod: "Luma-Prey.zip"},
			analysis:      dx12x64,
			wantPrimary:   "dxgi.dll",
			wantPrimaryID: ProviderIDReShadeAddon,
			wantChained:   []string{"d3dcompiler_47.dll", "renodx-prey.addon64", "Luma-Prey.zip"},
			wantOverrides: "dxgi=n,b;d3dcompiler_47=n",
			wantINIFiles:  []string{"ReShade.ini"},
			wantWarnings:  []string{WarnRenoDXWithLuma},
		},
		{
			name:            "OptiScaler + Luma standard chain",
			mods:            config.ModsConfig{OptiScaler: true, Luma: true, LumaMod: "Luma-Prey.zip"},
			analysis:        dx12x64,
			wantPrimary:     "dxgi.dll",
			wantPrimaryID:   ProviderIDOptiScaler,
			wantChained:     []string{"ReShade64.dll", "d3dcompiler_47.dll", "Luma-Prey.zip"},
			wantOverrides:   "dxgi=n,b;d3dcompiler_47=n",
			wantINIFiles:    []string{"OptiScaler.ini", "ReShade.ini"},
			wantOptiReShade: true,
		},
		{
			name:            "OptiScaler + Luma alt proxy fallback",
			mods:            config.ModsConfig{OptiScaler: true, AltProxyFallback: true, Luma: true, LumaMod: "Luma-Prey.zip"},
			analysis:        dx12x64,
			wantPrimary:     "dxgi.dll",
			wantPrimaryID:   ProviderIDReShadeAddon,
			wantChained:     []string{"winmm.dll", "d3dcompiler_47.dll", "Luma-Prey.zip"},
			wantOverrides:   "dxgi=n,b;winmm=n,b;d3dcompiler_47=n",
			wantINIFiles:    []string{"OptiScaler.ini", "ReShade.ini"},
			wantOptiReShade: false,
		},
		{
			name:               "Special K only DX12",
			mods:               config.ModsConfig{SpecialK: true},
			analysis:           dx12x64,
			wantPrimary:        "dxgi.dll",
			wantPrimaryID:      ProviderIDSpecialK,
			wantChained:        nil,
			wantOverrides:      "dxgi=n,b",
			wantINIFiles:       []string{"dxgi.ini"},
			wantAbsentWarnings: []string{WarnSpecialKHDRConflict},
		},
		{
			name:          "Special K only explicit d3d11.dll override",
			mods:          config.ModsConfig{SpecialK: true, ProxyDLL: "d3d11.dll"},
			analysis:      dx12x64,
			wantPrimary:   "d3d11.dll",
			wantPrimaryID: ProviderIDSpecialK,
			wantChained:   nil,
			wantOverrides: "d3d11=n,b",
			wantINIFiles:  []string{"d3d11.ini"},
		},
		{
			name:          "Special K only OpenGL",
			mods:          config.ModsConfig{SpecialK: true},
			analysis:      glx64,
			wantPrimary:   "opengl32.dll",
			wantPrimaryID: ProviderIDSpecialK,
			wantChained:   nil,
			wantOverrides: "opengl32=n,b",
			wantINIFiles:  []string{"opengl32.ini"},
		},
		{
			name:               "Special K + ReShade Standard x64",
			mods:               config.ModsConfig{SpecialK: true, ReShade: config.ReShadeStandard},
			analysis:           dx12x64,
			wantPrimary:        "dxgi.dll",
			wantPrimaryID:      ProviderIDSpecialK,
			wantChained:        []string{"PlugIns/ThirdParty/ReShade/ReShade64.dll", "d3dcompiler_47.dll"},
			wantOverrides:      "dxgi=n,b;d3dcompiler_47=n",
			wantINIFiles:       []string{"dxgi.ini", "ReShade.ini"},
			wantSpecialKReSh:   true,
			wantAbsentWarnings: []string{WarnSpecialKHDRConflict},
		},
		{
			name:               "Special K + ReShade DX9 x86",
			mods:               config.ModsConfig{SpecialK: true, ReShade: config.ReShadeStandard},
			analysis:           dx9x86,
			wantPrimary:        "d3d9.dll",
			wantPrimaryID:      ProviderIDSpecialK,
			wantChained:        []string{"PlugIns/ThirdParty/ReShade/ReShade32.dll", "d3dcompiler_47.dll"},
			wantOverrides:      "d3d9=n,b;d3dcompiler_47=n",
			wantINIFiles:       []string{"d3d9.ini", "ReShade.ini"},
			wantSpecialKReSh:   true,
			wantAbsentWarnings: []string{WarnSpecialKHDRConflict},
		},
		{
			name:             "Special K + RenoDX x64 warns about built-in HDR",
			mods:             config.ModsConfig{SpecialK: true, RenoDX: true, RenoDXAddon: "renodx-cp2077.addon64"},
			analysis:         dx12x64,
			wantPrimary:      "dxgi.dll",
			wantPrimaryID:    ProviderIDSpecialK,
			wantChained:      []string{"PlugIns/ThirdParty/ReShade/ReShade64.dll", "d3dcompiler_47.dll", "renodx-cp2077.addon64"},
			wantOverrides:    "dxgi=n,b;d3dcompiler_47=n",
			wantINIFiles:     []string{"dxgi.ini", "ReShade.ini"},
			wantSpecialKReSh: true,
			wantWarnings:     []string{WarnSpecialKHDRConflict},
		},
		{
			name:             "Special K + Luma x64 warns about built-in HDR",
			mods:             config.ModsConfig{SpecialK: true, Luma: true, LumaMod: "Luma-Prey.zip"},
			analysis:         dx12x64,
			wantPrimary:      "dxgi.dll",
			wantPrimaryID:    ProviderIDSpecialK,
			wantChained:      []string{"PlugIns/ThirdParty/ReShade/ReShade64.dll", "d3dcompiler_47.dll", "Luma-Prey.zip"},
			wantOverrides:    "dxgi=n,b;d3dcompiler_47=n",
			wantINIFiles:     []string{"dxgi.ini", "ReShade.ini"},
			wantSpecialKReSh: true,
			wantWarnings:     []string{WarnSpecialKHDRConflict},
		},
		{
			name:               "Special K + OptiScaler 2-mod with DLSS spoofing",
			mods:               config.ModsConfig{SpecialK: true, OptiScaler: true, DLSSSpoofing: true},
			analysis:           dx12x64,
			wantPrimary:        "dxgi.dll",
			wantPrimaryID:      ProviderIDSpecialK,
			wantChained:        []string{"winmm.dll", "nvapi64.dll"},
			wantOverrides:      "dxgi=n,b;winmm=n,b;nvapi64=n,b",
			wantINIFiles:       []string{"dxgi.ini", "OptiScaler.ini"},
			wantOptiReShade:    false,
			wantSpecialKReSh:   false,
			wantAbsentWarnings: []string{WarnSpecialKHDRConflict},
		},
		{
			name:             "Special K + OptiScaler + ReShade + RenoDX + Luma full 5-mod x64",
			mods:             config.ModsConfig{SpecialK: true, OptiScaler: true, DLSSSpoofing: true, ReShade: config.ReShadeStandard, RenoDX: true, RenoDXAddon: "renodx-prey.addon64", Luma: true, LumaMod: "Luma-Prey.zip"},
			analysis:         dx12x64,
			wantPrimary:      "dxgi.dll",
			wantPrimaryID:    ProviderIDSpecialK,
			wantChained:      []string{"winmm.dll", "PlugIns/ThirdParty/ReShade/ReShade64.dll", "d3dcompiler_47.dll", "renodx-prey.addon64", "Luma-Prey.zip", "nvapi64.dll"},
			wantOverrides:    "dxgi=n,b;winmm=n,b;d3dcompiler_47=n;nvapi64=n,b",
			wantINIFiles:     []string{"dxgi.ini", "OptiScaler.ini", "ReShade.ini"},
			wantOptiReShade:  false,
			wantSpecialKReSh: true,
			wantWarnings:     []string{WarnRenoDXWithLuma, WarnSpecialKHDRConflict},
		},
		{
			name:             "Special K + OptiScaler + Luma DX9 x86",
			mods:             config.ModsConfig{SpecialK: true, OptiScaler: true, Luma: true, LumaMod: "Luma-BioShock_Series-x32.zip"},
			analysis:         dx9x86,
			wantPrimary:      "d3d9.dll",
			wantPrimaryID:    ProviderIDSpecialK,
			wantChained:      []string{"winmm.dll", "PlugIns/ThirdParty/ReShade/ReShade32.dll", "d3dcompiler_47.dll", "Luma-BioShock_Series-x32.zip"},
			wantOverrides:    "d3d9=n,b;winmm=n,b;d3dcompiler_47=n",
			wantINIFiles:     []string{"d3d9.ini", "OptiScaler.ini", "ReShade.ini"},
			wantOptiReShade:  false,
			wantSpecialKReSh: true,
			wantWarnings:     []string{WarnOptiScalerX86, WarnSpecialKHDRConflict},
		},
		{
			name:          "Special K + OptiScaler rejects colliding winmm.dll proxy override",
			mods:          config.ModsConfig{SpecialK: true, OptiScaler: true, ProxyDLL: "winmm.dll"},
			analysis:      dx12x64,
			wantPrimary:   "dxgi.dll",
			wantPrimaryID: ProviderIDSpecialK,
			wantChained:   []string{"winmm.dll"},
			wantOverrides: "dxgi=n,b;winmm=n,b",
			wantINIFiles:  []string{"dxgi.ini", "OptiScaler.ini"},
			wantWarnings:  []string{WarnProxyDLLCollision},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := config.DefaultGameConfig("480490")
			cfg.Mods = tc.mods
			plan := Build(cfg, tc.analysis)

			if plan.PrimaryProxy.Filename != tc.wantPrimary {
				t.Errorf("PrimaryProxy.Filename = %q, want %q", plan.PrimaryProxy.Filename, tc.wantPrimary)
			}
			if plan.PrimaryProxy.EffectiveProviderID() != tc.wantPrimaryID {
				t.Errorf("PrimaryProxy.EffectiveProviderID() = %q, want %q", plan.PrimaryProxy.EffectiveProviderID(), tc.wantPrimaryID)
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

			var gotINIs []string
			for _, e := range plan.INIEdits {
				gotINIs = append(gotINIs, e.File)
			}
			if !reflect.DeepEqual(gotINIs, tc.wantINIFiles) {
				t.Errorf("INIEdits = %v, want %v", gotINIs, tc.wantINIFiles)
			}

			if plan.OptiScalerLoadReShade != tc.wantOptiReShade {
				t.Errorf("OptiScalerLoadReShade = %v, want %v", plan.OptiScalerLoadReShade, tc.wantOptiReShade)
			}
			if plan.SpecialKLoadReShade != tc.wantSpecialKReSh {
				t.Errorf("SpecialKLoadReShade = %v, want %v", plan.SpecialKLoadReShade, tc.wantSpecialKReSh)
			}

			for _, w := range tc.wantWarnings {
				if !plan.HasWarningCode(w) {
					t.Errorf("expected warning %q, got warnings: %+v", w, plan.Warnings)
				}
			}
			for _, w := range tc.wantAbsentWarnings {
				if plan.HasWarningCode(w) {
					t.Errorf("unexpected warning %q in %+v", w, plan.Warnings)
				}
			}
		})
	}
}

func TestSpecialKVersionInApplySignatureAndPreferences(t *testing.T) {
	cfg := config.DefaultGameConfig("480490")
	cfg.Mods.SpecialK = true
	plan := Build(cfg, inspect.Analysis{Arch: inspect.ArchX64, GraphicsAPIs: []inspect.GraphicsAPI{inspect.APIDX12}})

	v1 := ProviderVersionsFromPreferences(config.Preferences{SpecialKVersion: "SK_25_11_1"})
	v2 := ProviderVersionsFromPreferences(config.Preferences{SpecialKVersion: "SK_26_5_15"})

	sig1 := plan.ApplySignatureWithVersions(v1)
	sig2 := plan.ApplySignatureWithVersions(v2)
	if sig1 == sig2 {
		t.Fatalf("expected different signatures when SpecialKVersion changes: %q", sig1)
	}
	if plan.HasPendingChanges(true, sig1, plan.DLLChainSummary(), v1) {
		t.Errorf("expected HasPendingChanges=false when SpecialKVersion matches")
	}
	if !plan.HasPendingChanges(true, sig1, plan.DLLChainSummary(), v2) {
		t.Errorf("expected HasPendingChanges=true when SpecialKVersion changes")
	}
}
