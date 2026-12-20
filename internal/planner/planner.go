package planner

import (
	"strings"

	"github.com/phergul/solas/internal/config"
	"github.com/phergul/solas/internal/inspect"
	"github.com/phergul/solas/internal/tweaks"
)

// PlannedFile roles.
const (
	RolePrimaryProxy = "primary-proxy"
	RoleAltProxy     = "alt-proxy"
	RoleChained      = "chained"
	RoleDependency   = "dependency"
	RoleAddon        = "addon"
	RoleSpoofing     = "spoofing"
)

// PlannedFile canonical lowercase provider IDs.
const (
	ProviderIDOptiScaler   = "optiscaler"
	ProviderIDReShade      = "reshade"
	ProviderIDReShadeAddon = "reshade-addon"
	ProviderIDRenoDX       = "renodx"
	ProviderIDLuma         = "luma"
	ProviderIDSpecialK     = "specialk"
	ProviderIDD3DCompiler  = "d3dcompiler_47"
)

// PlannedFile human-readable provider display names.
const (
	ProviderOptiScaler   = "OptiScaler"
	ProviderReShade      = "ReShade"
	ProviderReShadeAddon = "ReShade Addon"
	ProviderRenoDX       = "RenoDX"
	ProviderLuma         = "Luma"
	ProviderSpecialK     = "Special K"
	ProviderD3DCompiler  = "DirectX HLSL Compiler"
)

// PlannedFile describes a file in the planned mod deployment (flat filename or validated relative subpath).
type PlannedFile struct {
	Filename   string `json:"filename"`
	ProviderID string `json:"provider_id,omitempty"`
	Provider   string `json:"provider"`
	Role       string `json:"role"`
}

// EffectiveProviderID returns the canonical lowercase provider ID for f, deriving it
// from Provider when ProviderID was not explicitly populated.
func (f PlannedFile) EffectiveProviderID() string {
	if id := strings.ToLower(strings.TrimSpace(f.ProviderID)); id != "" {
		return id
	}
	return ProviderIDFromName(f.Provider)
}

// ProviderIDFromName maps a provider display name or ID to its canonical lowercase provider ID.
func ProviderIDFromName(name string) string {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case ProviderIDOptiScaler, strings.ToLower(ProviderOptiScaler):
		return ProviderIDOptiScaler
	case ProviderIDReShade, strings.ToLower(ProviderReShade):
		return ProviderIDReShade
	case ProviderIDReShadeAddon, strings.ToLower(ProviderReShadeAddon):
		return ProviderIDReShadeAddon
	case ProviderIDRenoDX, strings.ToLower(ProviderRenoDX):
		return ProviderIDRenoDX
	case ProviderIDLuma, strings.ToLower(ProviderLuma), "luma framework":
		return ProviderIDLuma
	case ProviderIDSpecialK, strings.ToLower(ProviderSpecialK):
		return ProviderIDSpecialK
	case ProviderIDD3DCompiler, strings.ToLower(ProviderD3DCompiler), "d3dcompiler_47.dll":
		return ProviderIDD3DCompiler
	default:
		return strings.ToLower(strings.TrimSpace(name))
	}
}

// ProviderVersionsFromPreferences maps global version preferences onto canonical provider IDs.
func ProviderVersionsFromPreferences(prefs config.Preferences) map[string]string {
	var out map[string]string
	set := func(id, ver string) {
		v := strings.TrimSpace(ver)
		if v == "" {
			return
		}
		if out == nil {
			out = make(map[string]string)
		}
		out[id] = v
	}
	set(ProviderIDReShade, prefs.ReShadeVersion)
	set(ProviderIDReShadeAddon, prefs.ReShadeVersion)
	set(ProviderIDOptiScaler, prefs.OptiScalerVersion)
	set(ProviderIDSpecialK, prefs.SpecialKVersion)
	return out
}

// INIEdit describes a planned mod configuration file update.
type INIEdit struct {
	File    string `json:"file"`
	Summary string `json:"summary"`
}

// DLLOverride represents a single Wine DLL override rule (e.g. dxgi=n,b).
type DLLOverride struct {
	DLL  string `json:"dll"`
	Mode string `json:"mode"`
}

// String formats the override as "dll=mode".
func (o DLLOverride) String() string {
	return o.DLL + "=" + o.Mode
}

// Plan is the pure, deterministic output shared by UI preview, runner, and apply.
type Plan struct {
	AppID                 string            `json:"app_id"`
	Arch                  inspect.Arch      `json:"arch,omitempty"`
	PrimaryProxy          PlannedFile       `json:"primary_proxy"`
	ChainedFiles          []PlannedFile     `json:"chained_files,omitempty"`
	INIEdits              []INIEdit         `json:"ini_edits,omitempty"`
	OptiScalerLoadReShade bool              `json:"optiscaler_load_reshade,omitempty"`
	OptiScalerDLSSSpoof   bool              `json:"optiscaler_dlss_spoof,omitempty"`
	SpecialKLoadReShade   bool              `json:"specialk_load_reshade,omitempty"`
	DLLOverrides          []DLLOverride     `json:"dll_overrides,omitempty"`
	WineDLLOverrides      string            `json:"wine_dll_overrides,omitempty"`
	Env                   map[string]string `json:"env,omitempty"`
	Wrappers              []string          `json:"wrappers,omitempty"`
	ExtraArgs             []string          `json:"extra_args,omitempty"`
	Warnings              []Warning         `json:"warnings,omitempty"`
}

// Build computes a deterministic Plan from desired game config and binary analysis.
// Build is pure: it performs no filesystem, network, or environment mutations.
func Build(cfg config.GameConfig, analysis inspect.Analysis) Plan {
	return BuildWithRegistry(tweaks.Default(), cfg, analysis)
}

// ResolvePrimaryProxy selects the primary proxy DLL based on explicit override or API priority:
// DX12 / DX11 / DX10 -> dxgi.dll before DX9 -> d3d9.dll before OpenGL -> opengl32.dll.
// Defaults to dxgi.dll when unknown. Overrides that collide with chained/dependency DLLs
// are ignored in favor of the detected API proxy.
func ResolvePrimaryProxy(cfg config.GameConfig, analysis inspect.Analysis) string {
	if cfg.TargetExe != "" {
		analysis, _ = analysis.ResolveTarget(cfg.TargetExe)
	}
	return resolvePrimaryProxy(cfg, analysis)
}

func resolvePrimaryProxy(cfg config.GameConfig, analysis inspect.Analysis) string {
	// If ProxyDLL was auto-persisted from an earlier scan and we have live API analysis now,
	// re-detect from analysis so game API updates aren't permanently stuck on an old proxy.
	if !(cfg.Mods.ProxyDLLAuto && len(analysis.GraphicsAPIs) > 0) {
		if p := normalizeProxyDLL(cfg.Mods.ProxyDLL); p != "" && !proxyCollidesWithChain(p, cfg.Mods) {
			return p
		}
	}

	var hasDXGI, hasDX9, hasOpenGL bool
	for _, api := range analysis.GraphicsAPIs {
		switch api {
		case inspect.APIDX12, inspect.APIDX11, inspect.APIDX10:
			hasDXGI = true
		case inspect.APIDX9:
			hasDX9 = true
		case inspect.APIOpenGL:
			hasOpenGL = true
		}
	}

	switch {
	case hasDXGI:
		return "dxgi.dll"
	case hasDX9:
		return "d3d9.dll"
	case hasOpenGL:
		return "opengl32.dll"
	default:
		return "dxgi.dll"
	}
}

func normalizeProxyDLL(raw string) string {
	p := strings.ToLower(strings.TrimSpace(raw))
	if p == "" || !config.IsValidFilename(p) {
		return ""
	}
	if !strings.HasSuffix(p, ".dll") {
		p += ".dll"
	}
	return p
}

func proxyCollidesWithChain(proxyLower string, mods config.ModsConfig) bool {
	hasReShadeStack := mods.ReShadeEnabled() || mods.RenoDX || mods.Luma
	switch proxyLower {
	case "d3dcompiler_47.dll", "reshade64.dll", "reshade32.dll", "nvapi64.dll", "specialk64.dll", "specialk32.dll":
		return true
	case "winmm.dll":
		// OptiScaler occupies winmm.dll when paired with Special K or with AltProxyFallback + ReShade/RenoDX/Luma.
		return mods.OptiScaler && (mods.SpecialK || (hasReShadeStack && mods.AltProxyFallback))
	default:
		return false
	}
}

// ResolvePersistedProxy preserves an explicit proxy override or returns a detected non-default
// proxy (e.g. d3d9.dll / opengl32.dll) so `solas run` can skip disk inspection at launch time.
func ResolvePersistedProxy(cfg config.GameConfig, prevProxy string, analysis inspect.Analysis) string {
	proxy, _ := ResolvePersistedProxyState(cfg, config.ModsConfig{ProxyDLL: prevProxy}, analysis)
	return proxy
}

// ResolvePersistedProxyState computes (ProxyDLL, ProxyDLLAuto) to persist on cfg.
// Explicit user overrides (ProxyDLLAuto == false) are preserved; auto-detected proxies
// are re-evaluated from analysis so game API updates don't stay stuck on an old proxy.
func ResolvePersistedProxyState(cfg config.GameConfig, prev config.ModsConfig, analysis inspect.Analysis) (string, bool) {
	if !cfg.Mods.AnyEnabled() {
		return "", false
	}
	if prev.ProxyDLL != "" && !prev.ProxyDLLAuto {
		return prev.ProxyDLL, false
	}
	detectCfg := cfg
	detectCfg.Mods.ProxyDLL = ""
	detectCfg.Mods.ProxyDLLAuto = false
	if detected := ResolvePrimaryProxy(detectCfg, analysis); detected != "dxgi.dll" {
		return detected, true
	}
	return "", false
}

// SpecialKReShadePluginPath returns the validated relative subpath where ReShade is deployed
// when hosted as a third-party plugin under Special K.
func SpecialKReShadePluginPath(arch inspect.Arch) string {
	if arch == inspect.ArchX86 {
		return "PlugIns/ThirdParty/ReShade/ReShade32.dll"
	}
	return "PlugIns/ThirdParty/ReShade/ReShade64.dll"
}

// SpecialKINIFile returns the dynamic INI filename matching the deployed Special K proxy stem
// (e.g. dxgi.dll -> dxgi.ini, d3d11.dll -> d3d11.ini).
func SpecialKINIFile(proxyDLL string) string {
	stem := dllOverrideName(proxyDLL)
	if stem == "" {
		return "SpecialK.ini"
	}
	return stem + ".ini"
}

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
	if !config.IsValidFilename(renodxAddon) {
		renodxAddon = renodxFallback
	}

	lumaMod := strings.TrimSpace(mods.LumaMod)
	if !config.IsValidFilename(lumaMod) {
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

func buildExtraEnvAndArgs(plan *Plan, cfg config.GameConfig) {
	for k, v := range cfg.ExtraEnv {
		applyExtraEnvEntry(plan, k, v)
	}

	if len(cfg.ExtraArgs) > 0 {
		plan.ExtraArgs = append(plan.ExtraArgs, cfg.ExtraArgs...)
	}
}

func applyExtraEnvEntry(plan *Plan, k, v string) {
	if k == "WINEDLLOVERRIDES" {
		merged := MergeWineDLLOverrides(plan.Env["WINEDLLOVERRIDES"], v)
		plan.WineDLLOverrides = merged
		if merged != "" {
			plan.Env["WINEDLLOVERRIDES"] = merged
		}
		return
	}
	plan.Env[k] = v
}
