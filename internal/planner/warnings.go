package planner

import (
	"fmt"
	"slices"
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

// Warning codes emitted by Build.
const (
	WarnAntiCheatDLLInjection  = "anti_cheat_dll_injection"
	WarnNativeLinuxDLLMods     = "native_linux_dll_mods"
	WarnWaylandWithGamescope   = "wayland_with_gamescope"
	WarnRenoDXNoMatch          = "renodx_no_match"
	WarnOptiScalerX86          = "optiscaler_x86_unsupported"
	WarnFSR4NonDX12            = "fsr4_non_dx12"
	WarnProxyDLLCollision      = "proxy_dll_collision"
)

// Warning describes a safety or compatibility notice computed for a Plan.
type Warning struct {
	Code     string          `json:"code"`
	Severity WarningSeverity `json:"severity"`
	Message  string          `json:"message"`
}

func buildWarnings(plan *Plan, cfg config.GameConfig, analysis inspect.Analysis) {
	if analysis.HasAntiCheat() && cfg.Mods.AnyEnabled() {
		names := make([]string, len(analysis.AntiCheat))
		for i, ac := range analysis.AntiCheat {
			names[i] = string(ac)
		}
		plan.Warnings = append(plan.Warnings, Warning{
			Code:     WarnAntiCheatDLLInjection,
			Severity: SeverityDanger,
			Message:  fmt.Sprintf("Anti-cheat detected (%s): DLL injection may be blocked or trigger account bans.", strings.Join(names, ", ")),
		})
	}

	if analysis.IsNativeLinux && cfg.Mods.AnyEnabled() {
		plan.Warnings = append(plan.Warnings, Warning{
			Code:     WarnNativeLinuxDLLMods,
			Severity: SeverityWarning,
			Message:  "Native Linux binary detected: Windows DLL proxies and WINEDLLOVERRIDES only apply under Proton.",
		})
	}

	if cfg.UsesGamescope() && (cfg.WaylandDriver || cfg.HDRMode == config.HDRWayland) {
		plan.Warnings = append(plan.Warnings, Warning{
			Code:     WarnWaylandWithGamescope,
			Severity: SeverityWarning,
			Message:  "PROTON_ENABLE_WAYLAND=1 combined with Gamescope may conflict with Gamescope's embedded session.",
		})
	}

	if cfg.Mods.RenoDX && (strings.TrimSpace(cfg.Mods.RenoDXAddon) == "" || strings.ContainsAny(cfg.Mods.RenoDXAddon, "*?")) {
		plan.Warnings = append(plan.Warnings, Warning{
			Code:     WarnRenoDXNoMatch,
			Severity: SeverityWarning,
			Message:  "RenoDX is enabled, but no matching .addon64/.addon32 file was resolved from the catalog.",
		})
	}

	if cfg.Mods.OptiScaler && analysis.Arch == inspect.ArchX86 {
		plan.Warnings = append(plan.Warnings, Warning{
			Code:     WarnOptiScalerX86,
			Severity: SeverityWarning,
			Message:  "OptiScaler requires a 64-bit (x64) game binary, but a 32-bit (x86) executable was detected.",
		})
	}

	if cfg.FSR4Upgrade && len(analysis.GraphicsAPIs) > 0 {
		if !slices.Contains(analysis.GraphicsAPIs, inspect.APIDX12) {
			plan.Warnings = append(plan.Warnings, Warning{
				Code:     WarnFSR4NonDX12,
				Severity: SeverityInfo,
				Message:  "FSR 4 upgrade targets DirectX 12 games with FSR 3.1+, but DX12 was not detected.",
			})
		}
	}

	if cfg.Mods.AnyEnabled() {
		if p := normalizeProxyDLL(cfg.Mods.ProxyDLL); p != "" && proxyCollidesWithChain(p, cfg.Mods) {
			plan.Warnings = append(plan.Warnings, Warning{
				Code:     WarnProxyDLLCollision,
				Severity: SeverityWarning,
				Message:  fmt.Sprintf("Configured proxy DLL %q collides with a chained mod DLL; using %s instead.", p, plan.PrimaryProxy.Filename),
			})
		}
	}
}

// HasWarningCode reports whether the plan contains a warning with the given code.
func (p Plan) HasWarningCode(code string) bool {
	return slices.ContainsFunc(p.Warnings, func(w Warning) bool {
		return w.Code == code
	})
}
