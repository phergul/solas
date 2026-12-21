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
	norm := strings.ToLower(strings.TrimSpace(name))
	switch norm {
	case ProviderIDOptiScaler:
		return ProviderIDOptiScaler
	case ProviderIDReShade:
		return ProviderIDReShade
	case ProviderIDReShadeAddon, "reshade addon":
		return ProviderIDReShadeAddon
	case ProviderIDRenoDX:
		return ProviderIDRenoDX
	case ProviderIDLuma, "luma framework":
		return ProviderIDLuma
	case ProviderIDSpecialK, "special k":
		return ProviderIDSpecialK
	case ProviderIDD3DCompiler, "d3dcompiler_47.dll":
		return ProviderIDD3DCompiler
	default:
		return norm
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
	PrimaryProxy          PlannedFile       `json:"primary_proxy,omitzero"`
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

// BuildWithRegistry computes a Plan using a specific tweak registry.
func BuildWithRegistry(reg *tweaks.Registry, cfg config.GameConfig, analysis inspect.Analysis) Plan {
	if reg == nil {
		reg = tweaks.Default()
	}
	cfg.Normalize()

	targetFound := true
	if cfg.TargetExe != "" {
		analysis, targetFound = analysis.ResolveTarget(cfg.TargetExe)
	}

	plan := Plan{
		AppID: cfg.AppID,
		Arch:  analysis.Arch,
		Env:   make(map[string]string),
	}

	buildModChain(&plan, cfg, analysis)
	applyTweaksToPlan(&plan, reg, cfg, analysis, true)
	buildExtraEnvAndArgs(&plan, cfg)
	buildWarnings(&plan, cfg, analysis, targetFound)

	if len(plan.Env) == 0 {
		plan.Env = nil
	}

	return plan
}

// BuildForRun computes only the launch-time fields of Plan (Env, WineDLLOverrides, DLLOverrides,
// Wrappers, ExtraArgs) for `solas run`, skipping UI subtitles, INI edits, chained file lists,
// and warnings. cfg must already be normalized (as returned by config.Store.Load); it is not
// normalized again. When cfg.Tweaks is empty and no mod implies tweaks, tweaks.Default() is not loaded.
func BuildForRun(cfg config.GameConfig) Plan {
	return BuildForRunWithRegistry(nil, cfg)
}

// BuildForRunWithRegistry is BuildForRun using a specific tweak registry. A nil reg selects
// tweaks.Default() only when cfg.Tweaks is non-empty or an active mod implies tweaks.
func BuildForRunWithRegistry(reg *tweaks.Registry, cfg config.GameConfig) Plan {
	plan := Plan{
		AppID: cfg.AppID,
		Env:   make(map[string]string),
	}

	buildModLaunchOverrides(&plan, cfg)
	if reg == nil && (len(cfg.Tweaks) > 0 || hasModImpliedTweaks(cfg.Mods)) {
		reg = tweaks.Default()
	}
	if reg != nil {
		applyTweaksToPlan(&plan, reg, cfg, inspect.Analysis{}, false)
	}
	buildExtraEnvAndArgs(&plan, cfg)

	if len(plan.Env) == 0 {
		plan.Env = nil
	}

	return plan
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
