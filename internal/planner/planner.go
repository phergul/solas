package planner

import (
	"slices"
	"strconv"
	"strings"

	"github.com/phergul/solas/internal/config"
	"github.com/phergul/solas/internal/inspect"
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

// PlannedFile providers.
const (
	ProviderOptiScaler   = "OptiScaler"
	ProviderReShade      = "ReShade"
	ProviderReShadeAddon = "ReShade Addon"
	ProviderRenoDX       = "RenoDX"
	ProviderD3DCompiler  = "DirectX HLSL Compiler"
)

// PlannedFile describes a DLL or addon in the planned injection chain.
type PlannedFile struct {
	Filename string `json:"filename"`
	Provider string `json:"provider"`
	Role     string `json:"role"`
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
	cfg.Normalize()

	plan := Plan{
		AppID: cfg.AppID,
		Arch:  analysis.Arch,
		Env:   make(map[string]string),
	}

	buildModChain(&plan, cfg, analysis)
	buildRuntimeEnvAndWrappers(&plan, cfg)
	buildExtraEnvAndArgs(&plan, cfg)
	buildWarnings(&plan, cfg, analysis)

	if len(plan.Env) == 0 {
		plan.Env = nil
	}

	return plan
}

// ResolvePrimaryProxy selects the primary proxy DLL based on explicit override or API priority:
// DX12 / DX11 / DX10 -> dxgi.dll before DX9 -> d3d9.dll before OpenGL -> opengl32.dll.
// Defaults to dxgi.dll when unknown. Overrides that collide with chained/dependency DLLs
// are ignored in favor of the detected API proxy.
func ResolvePrimaryProxy(cfg config.GameConfig, analysis inspect.Analysis) string {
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
	switch proxyLower {
	case "d3dcompiler_47.dll", "reshade64.dll", "reshade32.dll", "nvapi64.dll":
		return true
	case "winmm.dll":
		// When AltProxyFallback is combined with ReShade/RenoDX, OptiScaler occupies winmm.dll.
		return mods.OptiScaler && (mods.ReShadeEnabled() || mods.RenoDX) && mods.AltProxyFallback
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

func buildModChain(plan *Plan, cfg config.GameConfig, analysis inspect.Analysis) {
	mods := cfg.Mods
	if !mods.AnyEnabled() {
		return
	}

	primaryDLL := ResolvePrimaryProxy(cfg, analysis)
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

	// RenoDX always requires the ReShade Addon build.
	useReShadeAddon := mods.RenoDX || mods.ReShade == config.ReShadeAddon
	hasReShadeOrRenoDX := mods.ReShadeEnabled() || mods.RenoDX
	reshadeProvider := ProviderReShade
	if useReShadeAddon {
		reshadeProvider = ProviderReShadeAddon
	}

	switch {
	case mods.OptiScaler && hasReShadeOrRenoDX && mods.AltProxyFallback:
		// Alt proxy fallback + ReShade / RenoDX:
		// Primary proxy: <primary> (ReShade or ReShade Addon), Chained: winmm.dll (OptiScaler), d3dcompiler_47.dll, optional renodx addon
		plan.PrimaryProxy = PlannedFile{
			Filename: primaryDLL,
			Provider: reshadeProvider,
			Role:     RolePrimaryProxy,
		}
		plan.ChainedFiles = append(plan.ChainedFiles,
			PlannedFile{Filename: "winmm.dll", Provider: ProviderOptiScaler, Role: RoleAltProxy},
			PlannedFile{Filename: "d3dcompiler_47.dll", Provider: ProviderD3DCompiler, Role: RoleDependency},
		)
		if mods.RenoDX {
			plan.ChainedFiles = append(plan.ChainedFiles, PlannedFile{
				Filename: renodxAddon,
				Provider: ProviderRenoDX,
				Role:     RoleAddon,
			})
		}
		plan.INIEdits = append(plan.INIEdits, optiScalerINIEdit(false))
		plan.INIEdits = append(plan.INIEdits, reshadeINIEdit(useReShadeAddon))
		plan.DLLOverrides = append(plan.DLLOverrides,
			DLLOverride{DLL: primaryOverride, Mode: "n,b"},
			DLLOverride{DLL: "winmm", Mode: "n,b"},
			DLLOverride{DLL: "d3dcompiler_47", Mode: "n"},
		)

	case mods.OptiScaler && hasReShadeOrRenoDX:
		// OptiScaler + ReShade / RenoDX:
		// Primary proxy: <primary> (OptiScaler), Chained: ReShade64.dll, d3dcompiler_47.dll, optional renodx addon
		plan.OptiScalerLoadReShade = true
		plan.PrimaryProxy = PlannedFile{
			Filename: primaryDLL,
			Provider: ProviderOptiScaler,
			Role:     RolePrimaryProxy,
		}
		plan.ChainedFiles = append(plan.ChainedFiles,
			PlannedFile{Filename: reshadeFile, Provider: reshadeProvider, Role: RoleChained},
			PlannedFile{Filename: "d3dcompiler_47.dll", Provider: ProviderD3DCompiler, Role: RoleDependency},
		)
		if mods.RenoDX {
			plan.ChainedFiles = append(plan.ChainedFiles, PlannedFile{
				Filename: renodxAddon,
				Provider: ProviderRenoDX,
				Role:     RoleAddon,
			})
		}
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
			Filename: optiProxy,
			Provider: ProviderOptiScaler,
			Role:     RolePrimaryProxy,
		}
		plan.INIEdits = append(plan.INIEdits, optiScalerINIEdit(false))
		plan.DLLOverrides = append(plan.DLLOverrides,
			DLLOverride{DLL: optiOverride, Mode: "n,b"},
		)

	case mods.RenoDX:
		// RenoDX (with or without ReShade toggle): ReShade Addon as primary proxy + d3dcompiler_47.dll + renodx addon
		plan.PrimaryProxy = PlannedFile{
			Filename: primaryDLL,
			Provider: ProviderReShadeAddon,
			Role:     RolePrimaryProxy,
		}
		plan.ChainedFiles = append(plan.ChainedFiles,
			PlannedFile{Filename: "d3dcompiler_47.dll", Provider: ProviderD3DCompiler, Role: RoleDependency},
			PlannedFile{Filename: renodxAddon, Provider: ProviderRenoDX, Role: RoleAddon},
		)
		plan.INIEdits = append(plan.INIEdits, reshadeINIEdit(true))
		plan.DLLOverrides = append(plan.DLLOverrides,
			DLLOverride{DLL: primaryOverride, Mode: "n,b"},
			DLLOverride{DLL: "d3dcompiler_47", Mode: "n"},
		)

	case mods.ReShadeEnabled():
		// ReShade only (Standard or Addon Support)
		plan.PrimaryProxy = PlannedFile{
			Filename: primaryDLL,
			Provider: reshadeProvider,
			Role:     RolePrimaryProxy,
		}
		plan.ChainedFiles = append(plan.ChainedFiles,
			PlannedFile{Filename: "d3dcompiler_47.dll", Provider: ProviderD3DCompiler, Role: RoleDependency},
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
			Filename: "nvapi64.dll",
			Provider: ProviderOptiScaler,
			Role:     RoleSpoofing,
		})
		plan.Env["PROTON_ENABLE_NVAPI"] = "1"
		plan.Env["PROTON_FORCE_NVAPI"] = "1"
		plan.DLLOverrides = append(plan.DLLOverrides, DLLOverride{DLL: "nvapi64", Mode: "n,b"})
	}

	if len(plan.DLLOverrides) > 0 {
		plan.DLLOverrides = dedupeDLLOverrides(plan.DLLOverrides)
		parts := make([]string, len(plan.DLLOverrides))
		for i, ov := range plan.DLLOverrides {
			parts[i] = ov.String()
		}
		plan.WineDLLOverrides = strings.Join(parts, ";")
		plan.Env["WINEDLLOVERRIDES"] = plan.WineDLLOverrides
	}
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

func buildRuntimeEnvAndWrappers(plan *Plan, cfg config.GameConfig) {
	switch cfg.HDRMode {
	case config.HDRWayland:
		plan.Env["PROTON_ENABLE_WAYLAND"] = "1"
		plan.Env["PROTON_ENABLE_HDR"] = "1"
		plan.Env["DXVK_HDR"] = "1"
	case config.HDRGamescope:
		plan.Env["DXVK_HDR"] = "1"
	}

	if cfg.WaylandDriver {
		plan.Env["PROTON_ENABLE_WAYLAND"] = "1"
	}
	if cfg.NTSync {
		plan.Env["PROTON_USE_NTSYNC"] = "1"
	}
	if cfg.FSR4Upgrade {
		plan.Env["PROTON_FSR4_UPGRADE"] = "1"
	}
	if cfg.LSFGVK {
		plan.Env["ENABLE_LSFG"] = "1"
	}

	// Wrapper ordering: gamescope [flags] -- -> gamemoderun -> mangohud -> %command%
	if cfg.UsesGamescope() {
		plan.Wrappers = append(plan.Wrappers, "gamescope")
		if cfg.Gamescope.Width > 0 {
			plan.Wrappers = append(plan.Wrappers, "-W", strconv.Itoa(cfg.Gamescope.Width))
		}
		if cfg.Gamescope.Height > 0 {
			plan.Wrappers = append(plan.Wrappers, "-H", strconv.Itoa(cfg.Gamescope.Height))
		}
		if cfg.Gamescope.RefreshRate > 0 {
			plan.Wrappers = append(plan.Wrappers, "-r", strconv.Itoa(cfg.Gamescope.RefreshRate))
		}
		plan.Wrappers = append(plan.Wrappers, "-f")
		if cfg.HDRMode == config.HDRGamescope {
			plan.Wrappers = append(plan.Wrappers, "--hdr-enabled")
		}
		if cfg.Gamescope.VRR {
			plan.Wrappers = append(plan.Wrappers, "--adaptive-sync")
		}
		plan.Wrappers = append(plan.Wrappers, "--")
	}

	if cfg.GameMode {
		plan.Wrappers = append(plan.Wrappers, "gamemoderun")
	}
	if cfg.MangoHud {
		plan.Wrappers = append(plan.Wrappers, "mangohud")
	}
}

func buildExtraEnvAndArgs(plan *Plan, cfg config.GameConfig) {
	for k, v := range cfg.ExtraEnv {
		if k == "WINEDLLOVERRIDES" {
			merged := MergeWineDLLOverrides(plan.Env["WINEDLLOVERRIDES"], v)
			plan.WineDLLOverrides = merged
			if merged != "" {
				plan.Env["WINEDLLOVERRIDES"] = merged
			}
			continue
		}
		plan.Env[k] = v
	}

	if len(cfg.ExtraArgs) > 0 {
		plan.ExtraArgs = slices.Clone(cfg.ExtraArgs)
	}
}
