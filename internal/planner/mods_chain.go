package planner

import (
	"strings"

	"github.com/phergul/solas/internal/config"
	"github.com/phergul/solas/internal/inspect"
	"github.com/phergul/solas/internal/safeio"
)

func buildModChain(plan *Plan, cfg config.GameConfig, analysis inspect.Analysis) {
	mods := cfg.Mods
	if !mods.AnyEnabled() {
		return
	}

	primaryDLL := resolvePrimaryProxy(cfg, analysis)
	primaryOverride := dllOverrideName(primaryDLL)

	reshadeFile := "ReShade64.dll"
	renodxFallback := "renodx-*.addon64"
	if analysis.Arch == inspect.ArchX86 {
		reshadeFile = "ReShade32.dll"
		renodxFallback = "renodx-*.addon32"
	}

	renodxAddon := strings.TrimSpace(mods.RenoDXAddon)
	if !safeio.IsValidFilename(renodxAddon) {
		renodxAddon = renodxFallback
	}

	lumaMod := strings.TrimSpace(mods.LumaMod)
	if !safeio.IsValidFilename(lumaMod) {
		lumaMod = "luma-*.zip"
	}

	// RenoDX and Luma always require the ReShade Addon build.
	useReShadeAddon := mods.RenoDX || mods.Luma || mods.ReShade == config.ReShadeAddon
	hasReShadeStack := mods.ReShadeEnabled() || mods.RenoDX || mods.Luma
	reshadeProvider := ProviderReShade
	reshadeProviderID := ProviderIDReShade
	if useReShadeAddon {
		reshadeProvider = ProviderReShadeAddon
		reshadeProviderID = ProviderIDReShadeAddon
	}

	appendAddons := func() {
		if mods.RenoDX {
			plan.ChainedFiles = append(plan.ChainedFiles, PlannedFile{
				Filename:   renodxAddon,
				ProviderID: ProviderIDRenoDX,
				Provider:   ProviderRenoDX,
				Role:       RoleAddon,
			})
		}
		if mods.Luma {
			plan.ChainedFiles = append(plan.ChainedFiles, PlannedFile{
				Filename:   lumaMod,
				ProviderID: ProviderIDLuma,
				Provider:   ProviderLuma,
				Role:       RoleAddon,
			})
		}
	}

	switch {
	case mods.SpecialK:
		// Special K always takes <primary>. If OptiScaler is active, OptiScaler chains via winmm.dll
		// with LoadReshade=false. If ReShade/RenoDX/Luma is active, Special K hosts ReShade under
		// PlugIns/ThirdParty/ReShade/ReShade64.dll (or ReShade32.dll).
		plan.PrimaryProxy = PlannedFile{
			Filename:   primaryDLL,
			ProviderID: ProviderIDSpecialK,
			Provider:   ProviderSpecialK,
			Role:       RolePrimaryProxy,
		}
		plan.DLLOverrides = append(plan.DLLOverrides, DLLOverride{DLL: primaryOverride, Mode: "n,b"})
		plan.INIEdits = append(plan.INIEdits, specialKINIEdit(primaryDLL, hasReShadeStack, analysis.Arch))

		if mods.OptiScaler {
			plan.ChainedFiles = append(plan.ChainedFiles, PlannedFile{
				Filename:   "winmm.dll",
				ProviderID: ProviderIDOptiScaler,
				Provider:   ProviderOptiScaler,
				Role:       RoleAltProxy,
			})
			plan.INIEdits = append(plan.INIEdits, optiScalerINIEdit(false))
			plan.DLLOverrides = append(plan.DLLOverrides, DLLOverride{DLL: "winmm", Mode: "n,b"})
		}

		if hasReShadeStack {
			plan.SpecialKLoadReShade = true
			plan.ChainedFiles = append(plan.ChainedFiles,
				PlannedFile{
					Filename:   SpecialKReShadePluginPath(analysis.Arch),
					ProviderID: reshadeProviderID,
					Provider:   reshadeProvider,
					Role:       RoleChained,
				},
				PlannedFile{
					Filename:   "d3dcompiler_47.dll",
					ProviderID: ProviderIDD3DCompiler,
					Provider:   ProviderD3DCompiler,
					Role:       RoleDependency,
				},
			)
			appendAddons()
			plan.INIEdits = append(plan.INIEdits, reshadeINIEdit(useReShadeAddon))
			plan.DLLOverrides = append(plan.DLLOverrides, DLLOverride{DLL: "d3dcompiler_47", Mode: "n"})
		}

	case mods.OptiScaler && hasReShadeStack && mods.AltProxyFallback:
		// Alt proxy fallback + ReShade / RenoDX / Luma:
		// Primary proxy: <primary> (ReShade or ReShade Addon), Chained: winmm.dll (OptiScaler), d3dcompiler_47.dll, optional addons
		plan.PrimaryProxy = PlannedFile{
			Filename:   primaryDLL,
			ProviderID: reshadeProviderID,
			Provider:   reshadeProvider,
			Role:       RolePrimaryProxy,
		}
		plan.ChainedFiles = append(plan.ChainedFiles,
			PlannedFile{Filename: "winmm.dll", ProviderID: ProviderIDOptiScaler, Provider: ProviderOptiScaler, Role: RoleAltProxy},
			PlannedFile{Filename: "d3dcompiler_47.dll", ProviderID: ProviderIDD3DCompiler, Provider: ProviderD3DCompiler, Role: RoleDependency},
		)
		appendAddons()
		plan.INIEdits = append(plan.INIEdits, optiScalerINIEdit(false))
		plan.INIEdits = append(plan.INIEdits, reshadeINIEdit(useReShadeAddon))
		plan.DLLOverrides = append(plan.DLLOverrides,
			DLLOverride{DLL: primaryOverride, Mode: "n,b"},
			DLLOverride{DLL: "winmm", Mode: "n,b"},
			DLLOverride{DLL: "d3dcompiler_47", Mode: "n"},
		)

	case mods.OptiScaler && hasReShadeStack:
		// OptiScaler + ReShade / RenoDX / Luma:
		// Primary proxy: <primary> (OptiScaler), Chained: ReShade64.dll, d3dcompiler_47.dll, optional addons
		plan.OptiScalerLoadReShade = true
		plan.PrimaryProxy = PlannedFile{
			Filename:   primaryDLL,
			ProviderID: ProviderIDOptiScaler,
			Provider:   ProviderOptiScaler,
			Role:       RolePrimaryProxy,
		}
		plan.ChainedFiles = append(plan.ChainedFiles,
			PlannedFile{Filename: reshadeFile, ProviderID: reshadeProviderID, Provider: reshadeProvider, Role: RoleChained},
			PlannedFile{Filename: "d3dcompiler_47.dll", ProviderID: ProviderIDD3DCompiler, Provider: ProviderD3DCompiler, Role: RoleDependency},
		)
		appendAddons()
		plan.INIEdits = append(plan.INIEdits,
			optiScalerINIEdit(true),
			reshadeINIEdit(useReShadeAddon),
		)
		plan.DLLOverrides = append(plan.DLLOverrides,
			DLLOverride{DLL: primaryOverride, Mode: "n,b"},
			DLLOverride{DLL: "d3dcompiler_47", Mode: "n"},
		)

	case mods.OptiScaler:
		// OptiScaler only: primary proxy <primary> (or winmm.dll when alt proxy fallback is enabled)
		optiProxy := primaryDLL
		optiOverride := primaryOverride
		if mods.AltProxyFallback {
			optiProxy = "winmm.dll"
			optiOverride = "winmm"
		}
		plan.PrimaryProxy = PlannedFile{
			Filename:   optiProxy,
			ProviderID: ProviderIDOptiScaler,
			Provider:   ProviderOptiScaler,
			Role:       RolePrimaryProxy,
		}
		plan.INIEdits = append(plan.INIEdits, optiScalerINIEdit(false))
		plan.DLLOverrides = append(plan.DLLOverrides,
			DLLOverride{DLL: optiOverride, Mode: "n,b"},
		)

	case mods.RenoDX || mods.Luma:
		// RenoDX and/or Luma (with or without ReShade toggle): ReShade Addon as primary proxy + d3dcompiler_47.dll + addons
		plan.PrimaryProxy = PlannedFile{
			Filename:   primaryDLL,
			ProviderID: ProviderIDReShadeAddon,
			Provider:   ProviderReShadeAddon,
			Role:       RolePrimaryProxy,
		}
		plan.ChainedFiles = append(plan.ChainedFiles,
			PlannedFile{Filename: "d3dcompiler_47.dll", ProviderID: ProviderIDD3DCompiler, Provider: ProviderD3DCompiler, Role: RoleDependency},
		)
		appendAddons()
		plan.INIEdits = append(plan.INIEdits, reshadeINIEdit(true))
		plan.DLLOverrides = append(plan.DLLOverrides,
			DLLOverride{DLL: primaryOverride, Mode: "n,b"},
			DLLOverride{DLL: "d3dcompiler_47", Mode: "n"},
		)

	case mods.ReShadeEnabled():
		// ReShade only (Standard or Addon Support)
		plan.PrimaryProxy = PlannedFile{
			Filename:   primaryDLL,
			ProviderID: reshadeProviderID,
			Provider:   reshadeProvider,
			Role:       RolePrimaryProxy,
		}
		plan.ChainedFiles = append(plan.ChainedFiles,
			PlannedFile{Filename: "d3dcompiler_47.dll", ProviderID: ProviderIDD3DCompiler, Provider: ProviderD3DCompiler, Role: RoleDependency},
		)
		plan.INIEdits = append(plan.INIEdits, reshadeINIEdit(useReShadeAddon))
		plan.DLLOverrides = append(plan.DLLOverrides,
			DLLOverride{DLL: primaryOverride, Mode: "n,b"},
			DLLOverride{DLL: "d3dcompiler_47", Mode: "n"},
		)
	}

	if mods.OptiScaler && mods.DLSSSpoofing {
		plan.OptiScalerDLSSSpoof = true
		plan.ChainedFiles = append(plan.ChainedFiles, PlannedFile{
			Filename:   "nvapi64.dll",
			ProviderID: ProviderIDOptiScaler,
			Provider:   ProviderOptiScaler,
			Role:       RoleSpoofing,
		})
		plan.Env["PROTON_ENABLE_NVAPI"] = "1"
		plan.Env["PROTON_FORCE_NVAPI"] = "1"
		plan.DLLOverrides = append(plan.DLLOverrides, DLLOverride{DLL: "nvapi64", Mode: "n,b"})
	}

	finalizeDLLOverrides(plan)
}

func buildModLaunchOverrides(plan *Plan, cfg config.GameConfig) {
	mods := cfg.Mods
	if !mods.AnyEnabled() {
		return
	}

	primaryDLL := resolvePrimaryProxy(cfg, inspect.Analysis{})
	primaryOverride := dllOverrideName(primaryDLL)
	hasReShadeStack := mods.ReShadeEnabled() || mods.RenoDX || mods.Luma

	switch {
	case mods.SpecialK:
		plan.DLLOverrides = append(plan.DLLOverrides, DLLOverride{DLL: primaryOverride, Mode: "n,b"})
		if mods.OptiScaler {
			plan.DLLOverrides = append(plan.DLLOverrides, DLLOverride{DLL: "winmm", Mode: "n,b"})
		}
		if hasReShadeStack {
			plan.DLLOverrides = append(plan.DLLOverrides, DLLOverride{DLL: "d3dcompiler_47", Mode: "n"})
		}

	case mods.OptiScaler && hasReShadeStack && mods.AltProxyFallback:
		plan.DLLOverrides = append(plan.DLLOverrides,
			DLLOverride{DLL: primaryOverride, Mode: "n,b"},
			DLLOverride{DLL: "winmm", Mode: "n,b"},
			DLLOverride{DLL: "d3dcompiler_47", Mode: "n"},
		)

	case mods.OptiScaler && hasReShadeStack:
		plan.DLLOverrides = append(plan.DLLOverrides,
			DLLOverride{DLL: primaryOverride, Mode: "n,b"},
			DLLOverride{DLL: "d3dcompiler_47", Mode: "n"},
		)

	case mods.OptiScaler:
		optiOverride := primaryOverride
		if mods.AltProxyFallback {
			optiOverride = "winmm"
		}
		plan.DLLOverrides = append(plan.DLLOverrides,
			DLLOverride{DLL: optiOverride, Mode: "n,b"},
		)

	case mods.RenoDX || mods.Luma, mods.ReShadeEnabled():
		plan.DLLOverrides = append(plan.DLLOverrides,
			DLLOverride{DLL: primaryOverride, Mode: "n,b"},
			DLLOverride{DLL: "d3dcompiler_47", Mode: "n"},
		)
	}

	if mods.OptiScaler && mods.DLSSSpoofing {
		plan.Env["PROTON_ENABLE_NVAPI"] = "1"
		plan.Env["PROTON_FORCE_NVAPI"] = "1"
		plan.DLLOverrides = append(plan.DLLOverrides, DLLOverride{DLL: "nvapi64", Mode: "n,b"})
	}

	finalizeDLLOverrides(plan)
}

func dedupeDLLOverrides(overrides []DLLOverride) []DLLOverride {
	out := make([]DLLOverride, 0, len(overrides))
	idxByDLL := make(map[string]int, len(overrides))
	for _, ov := range overrides {
		key := dllOverrideName(ov.DLL)
		if key == "" {
			continue
		}
		if idx, exists := idxByDLL[key]; exists {
			out[idx] = ov
			continue
		}
		idxByDLL[key] = len(out)
		out = append(out, ov)
	}
	return out
}

func finalizeDLLOverrides(plan *Plan) {
	if len(plan.DLLOverrides) == 0 {
		return
	}
	plan.DLLOverrides = dedupeDLLOverrides(plan.DLLOverrides)
	parts := make([]string, len(plan.DLLOverrides))
	for i, ov := range plan.DLLOverrides {
		parts[i] = ov.String()
	}
	plan.WineDLLOverrides = strings.Join(parts, ";")
	plan.Env["WINEDLLOVERRIDES"] = plan.WineDLLOverrides
}

func reshadeINIEdit(addonsEnabled bool) INIEdit {
	if addonsEnabled {
		return INIEdit{
			File:    "ReShade.ini",
			Summary: "Enable addons and configure shared shader paths",
		}
	}
	return INIEdit{
		File:    "ReShade.ini",
		Summary: "Configure shared shader paths",
	}
}

func optiScalerINIEdit(loadReShade bool) INIEdit {
	if loadReShade {
		return INIEdit{
			File:    "OptiScaler.ini",
			Summary: "LoadReshade=true",
		}
	}
	return INIEdit{
		File:    "OptiScaler.ini",
		Summary: "LoadReshade=false",
	}
}

func specialKINIEdit(proxyDLL string, loadReShade bool, arch inspect.Arch) INIEdit {
	iniFile := SpecialKINIFile(proxyDLL)
	if loadReShade {
		section := "Import.ReShade64"
		if arch == inspect.ArchX86 {
			section = "Import.ReShade32"
		}
		return INIEdit{
			File:    iniFile,
			Summary: "[Plugin.System] LoadPlugins=true, [" + section + "]",
		}
	}
	return INIEdit{
		File:    iniFile,
		Summary: "[Plugin.System] LoadPlugins=false",
	}
}
