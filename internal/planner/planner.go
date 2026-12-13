package planner

import (
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/phergul/solas/internal/config"
	"github.com/phergul/solas/internal/inspect"
)

// WarningSeverity indicates the risk level of a plan warning.
type WarningSeverity string

const (
	SeverityInfo    WarningSeverity = "info"
	SeverityWarning WarningSeverity = "warning"
	SeverityDanger  WarningSeverity = "danger"
)

// Warning describes a safety or compatibility notice computed for a Plan.
type Warning struct {
	Code     string          `json:"code"`
	Severity WarningSeverity `json:"severity"`
	Message  string          `json:"message"`
}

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
// Defaults to dxgi.dll when unknown.
func ResolvePrimaryProxy(cfg config.GameConfig, analysis inspect.Analysis) string {
	if p := strings.ToLower(strings.TrimSpace(cfg.Mods.ProxyDLL)); p != "" {
		if !strings.HasSuffix(p, ".dll") {
			p += ".dll"
		}
		return p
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

func buildModChain(plan *Plan, cfg config.GameConfig, analysis inspect.Analysis) {
	mods := cfg.Mods
	if !mods.AnyEnabled() {
		return
	}

	primaryDLL := ResolvePrimaryProxy(cfg, analysis)
	primaryOverride := dllOverrideName(primaryDLL)

	reshadeFile := "ReShade64.dll"
	addonExt := ".addon64"
	if analysis.Arch == inspect.ArchX86 {
		reshadeFile = "ReShade32.dll"
		addonExt = ".addon32"
	}
	renodxAddon := mods.RenoDXAddon
	if renodxAddon == "" {
		renodxAddon = "renodx-*" + addonExt
	}

	hasReShadeOrRenoDX := mods.ReShadeEnabled() || mods.RenoDX
	useReShadeAddon := mods.ReShade == config.ReShadeAddon || mods.RenoDX
	reshadeProvider := "ReShade"
	if useReShadeAddon {
		reshadeProvider = "ReShade Addon"
	}

	switch {
	case mods.OptiScaler && hasReShadeOrRenoDX && mods.AltProxyFallback:
		// Alt proxy fallback + ReShade / RenoDX:
		// Primary proxy: <primary> (ReShade or ReShade Addon), Chained: winmm.dll (OptiScaler), d3dcompiler_47.dll, optional renodx addon
		plan.PrimaryProxy = PlannedFile{
			Filename: primaryDLL,
			Provider: reshadeProvider,
			Role:     "primary-proxy",
		}
		plan.ChainedFiles = append(plan.ChainedFiles,
			PlannedFile{Filename: "winmm.dll", Provider: "OptiScaler", Role: "alt-proxy"},
			PlannedFile{Filename: "d3dcompiler_47.dll", Provider: "DirectX HLSL Compiler", Role: "dependency"},
		)
		if mods.RenoDX {
			plan.ChainedFiles = append(plan.ChainedFiles, PlannedFile{
				Filename: renodxAddon,
				Provider: "RenoDX",
				Role:     "addon",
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
			Provider: "OptiScaler",
			Role:     "primary-proxy",
		}
		plan.ChainedFiles = append(plan.ChainedFiles,
			PlannedFile{Filename: reshadeFile, Provider: reshadeProvider, Role: "chained"},
			PlannedFile{Filename: "d3dcompiler_47.dll", Provider: "DirectX HLSL Compiler", Role: "dependency"},
		)
		if mods.RenoDX {
			plan.ChainedFiles = append(plan.ChainedFiles, PlannedFile{
				Filename: renodxAddon,
				Provider: "RenoDX",
				Role:     "addon",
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
			Provider: "OptiScaler",
			Role:     "primary-proxy",
		}
		plan.INIEdits = append(plan.INIEdits, optiScalerINIEdit(false))
		plan.DLLOverrides = append(plan.DLLOverrides,
			DLLOverride{DLL: optiOverride, Mode: "n,b"},
		)

	case mods.RenoDX:
		// RenoDX (with or without ReShade toggle): ReShade Addon as primary proxy + d3dcompiler_47.dll + renodx addon
		plan.PrimaryProxy = PlannedFile{
			Filename: primaryDLL,
			Provider: "ReShade Addon",
			Role:     "primary-proxy",
		}
		plan.ChainedFiles = append(plan.ChainedFiles,
			PlannedFile{Filename: "d3dcompiler_47.dll", Provider: "DirectX HLSL Compiler", Role: "dependency"},
			PlannedFile{Filename: renodxAddon, Provider: "RenoDX", Role: "addon"},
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
			Role:     "primary-proxy",
		}
		plan.ChainedFiles = append(plan.ChainedFiles,
			PlannedFile{Filename: "d3dcompiler_47.dll", Provider: "DirectX HLSL Compiler", Role: "dependency"},
		)
		plan.INIEdits = append(plan.INIEdits, reshadeINIEdit(useReShadeAddon))
		plan.DLLOverrides = append(plan.DLLOverrides,
			DLLOverride{DLL: primaryOverride, Mode: "n,b"},
			DLLOverride{DLL: "d3dcompiler_47", Mode: "n"},
		)
	}

	if mods.OptiScaler && mods.DLSSSpoofing {
		plan.OptiScalerDLSSSpoof = true
		plan.Env["PROTON_ENABLE_NVAPI"] = "1"
		plan.Env["PROTON_FORCE_NVAPI"] = "1"
		plan.DLLOverrides = append(plan.DLLOverrides, DLLOverride{DLL: "nvapi64", Mode: "n,b"})
	}

	if len(plan.DLLOverrides) > 0 {
		parts := make([]string, len(plan.DLLOverrides))
		for i, ov := range plan.DLLOverrides {
			parts[i] = ov.String()
		}
		plan.WineDLLOverrides = strings.Join(parts, ";")
		plan.Env["WINEDLLOVERRIDES"] = plan.WineDLLOverrides
	}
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
	useGamescope := cfg.HDRMode == config.HDRGamescope || cfg.Gamescope.Enabled
	if useGamescope {
		gs := []string{"gamescope"}
		if cfg.Gamescope.Width > 0 {
			gs = append(gs, "-W", strconv.Itoa(cfg.Gamescope.Width))
		}
		if cfg.Gamescope.Height > 0 {
			gs = append(gs, "-H", strconv.Itoa(cfg.Gamescope.Height))
		}
		if cfg.Gamescope.RefreshRate > 0 {
			gs = append(gs, "-r", strconv.Itoa(cfg.Gamescope.RefreshRate))
		}
		gs = append(gs, "-f")
		if cfg.HDRMode == config.HDRGamescope {
			gs = append(gs, "--hdr-enabled")
		}
		if cfg.Gamescope.VRR {
			gs = append(gs, "--adaptive-sync")
		}
		gs = append(gs, "--")
		plan.Wrappers = append(plan.Wrappers, gs...)
	}

	if cfg.GameMode {
		plan.Wrappers = append(plan.Wrappers, "gamemoderun")
	}
	if cfg.MangoHud {
		plan.Wrappers = append(plan.Wrappers, "mangohud")
	}
}

func buildExtraEnvAndArgs(plan *Plan, cfg config.GameConfig) {
	if len(cfg.ExtraEnv) > 0 {
		keys := make([]string, 0, len(cfg.ExtraEnv))
		for k := range cfg.ExtraEnv {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			v := cfg.ExtraEnv[k]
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
	}

	if len(cfg.ExtraArgs) > 0 {
		plan.ExtraArgs = append([]string(nil), cfg.ExtraArgs...)
	}
}

func buildWarnings(plan *Plan, cfg config.GameConfig, analysis inspect.Analysis) {
	if analysis.HasAntiCheat() && cfg.Mods.AnyEnabled() {
		names := make([]string, len(analysis.AntiCheat))
		for i, ac := range analysis.AntiCheat {
			names[i] = string(ac)
		}
		plan.Warnings = append(plan.Warnings, Warning{
			Code:     "anti_cheat_dll_injection",
			Severity: SeverityDanger,
			Message:  fmt.Sprintf("Anti-cheat detected (%s): DLL injection may be blocked or trigger account bans.", strings.Join(names, ", ")),
		})
	}

	if analysis.IsNativeLinux && cfg.Mods.AnyEnabled() {
		plan.Warnings = append(plan.Warnings, Warning{
			Code:     "native_linux_dll_mods",
			Severity: SeverityWarning,
			Message:  "Native Linux binary detected: Windows DLL proxies and WINEDLLOVERRIDES only apply under Proton.",
		})
	}

	useGamescope := cfg.HDRMode == config.HDRGamescope || cfg.Gamescope.Enabled
	if useGamescope && (cfg.WaylandDriver || cfg.HDRMode == config.HDRWayland) {
		plan.Warnings = append(plan.Warnings, Warning{
			Code:     "wayland_with_gamescope",
			Severity: SeverityWarning,
			Message:  "PROTON_ENABLE_WAYLAND=1 combined with Gamescope may conflict with Gamescope's embedded session.",
		})
	}

	if cfg.Mods.RenoDX && (strings.TrimSpace(cfg.Mods.RenoDXAddon) == "" || strings.ContainsAny(cfg.Mods.RenoDXAddon, "*?")) {
		plan.Warnings = append(plan.Warnings, Warning{
			Code:     "renodx_no_match",
			Severity: SeverityWarning,
			Message:  "RenoDX is enabled, but no matching .addon64/.addon32 file was resolved from the catalog.",
		})
	}

	if cfg.Mods.OptiScaler && analysis.Arch == inspect.ArchX86 {
		plan.Warnings = append(plan.Warnings, Warning{
			Code:     "optiscaler_x86_unsupported",
			Severity: SeverityWarning,
			Message:  "OptiScaler requires a 64-bit (x64) game binary, but a 32-bit (x86) executable was detected.",
		})
	}

	if cfg.FSR4Upgrade && len(analysis.GraphicsAPIs) > 0 {
		hasDX12 := slices.Contains(analysis.GraphicsAPIs, inspect.APIDX12)
		if !hasDX12 {
			plan.Warnings = append(plan.Warnings, Warning{
				Code:     "fsr4_non_dx12",
				Severity: SeverityInfo,
				Message:  "FSR 4 upgrade targets DirectX 12 games with FSR 3.1+, but DX12 was not detected.",
			})
		}
	}
}

// MergeWineDLLOverrides merges two semicolon-separated WINEDLLOVERRIDES strings by
// appending additions after existing entries without clobbering existing entries or
// repeating identical segments.
func MergeWineDLLOverrides(existing, additions string) string {
	var (
		out  []string
		seen = make(map[string]struct{})
	)

	addParts := func(raw string) {
		for part := range strings.SplitSeq(raw, ";") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			key := strings.ToLower(part)
			if _, exists := seen[key]; exists {
				continue
			}
			seen[key] = struct{}{}
			out = append(out, part)
		}
	}

	addParts(existing)
	addParts(additions)
	return strings.Join(out, ";")
}

// EnvKeys returns the sorted keys of Plan.Env.
func (p Plan) EnvKeys() []string {
	if len(p.Env) == 0 {
		return nil
	}
	keys := make([]string, 0, len(p.Env))
	for k := range p.Env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// EffectiveCommand builds the full wrapped argv around baseCmd (defaulting to ["%command%"]).
func (p Plan) EffectiveCommand(baseCmd []string) []string {
	if len(baseCmd) == 0 {
		baseCmd = []string{"%command%"}
	}
	out := make([]string, 0, len(p.Wrappers)+len(baseCmd)+len(p.ExtraArgs))
	out = append(out, p.Wrappers...)
	out = append(out, baseCmd...)
	out = append(out, p.ExtraArgs...)
	return out
}

// CommandPreview renders a deterministic single-line launch preview string.
func (p Plan) CommandPreview() string {
	var parts []string
	for _, k := range p.EnvKeys() {
		parts = append(parts, k+"="+config.QuoteShellWord(p.Env[k]))
	}
	for _, tok := range p.EffectiveCommand(nil) {
		if tok == "%command%" {
			parts = append(parts, tok)
		} else {
			parts = append(parts, config.QuoteShellWord(tok))
		}
	}
	return strings.Join(parts, " ")
}

// DLLChainSummary returns a concise human-readable summary of the planned DLL chain.
func (p Plan) DLLChainSummary() string {
	if p.PrimaryProxy.Filename == "" {
		return "None"
	}
	primary := fmt.Sprintf("%s (%s)", p.PrimaryProxy.Filename, p.PrimaryProxy.Provider)
	if len(p.ChainedFiles) == 0 {
		return primary
	}
	chained := make([]string, len(p.ChainedFiles))
	for i, f := range p.ChainedFiles {
		if f.Role == "chained" || f.Role == "alt-proxy" {
			chained[i] = fmt.Sprintf("%s (%s)", f.Filename, f.Provider)
		} else {
			chained[i] = f.Filename
		}
	}
	return primary + " → " + strings.Join(chained, " + ")
}

// ApplySignature returns a deterministic fingerprint of deployed files and INI parameters
// so status checks detect pending changes when chaining or spoofing options change.
func (p Plan) ApplySignature() string {
	if p.PrimaryProxy.Filename == "" {
		return ""
	}
	parts := []string{p.DLLChainSummary()}
	if p.OptiScalerLoadReShade {
		parts = append(parts, "load_reshade=true")
	}
	if p.OptiScalerDLSSSpoof {
		parts = append(parts, "dlss_spoof=true")
	}
	return strings.Join(parts, ";")
}

// HasWarningCode reports whether the plan contains a warning with the given code.
func (p Plan) HasWarningCode(code string) bool {
	for _, w := range p.Warnings {
		if w.Code == code {
			return true
		}
	}
	return false
}

func dllOverrideName(filename string) string {
	lower := strings.ToLower(strings.TrimSpace(filename))
	return strings.TrimSuffix(lower, ".dll")
}
