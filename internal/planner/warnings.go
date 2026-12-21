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
	WarnAntiCheatDLLInjection = "anti_cheat_dll_injection"
	WarnNativeLinuxDLLMods    = "native_linux_dll_mods"
	WarnWaylandWithGamescope  = "wayland_with_gamescope"
	WarnRenoDXNoMatch         = "renodx_no_match"
	WarnLumaNoMatch           = "luma_no_match"
	WarnRenoDXWithLuma        = "renodx_luma_conflict"
	WarnSpecialKHDRConflict   = "specialk_hdr_conflict"
	WarnOptiScalerX86         = "optiscaler_x86_unsupported"
	WarnFSR4NonDX12           = "fsr4_non_dx12"
	WarnProxyDLLCollision     = "proxy_dll_collision"
	WarnTargetExeNotFound     = "target_exe_not_found"
	WarnOutdatedVCRuntime     = "outdated_vc_runtime"
)

// Warning describes a safety or compatibility notice computed for a Plan.
type Warning struct {
	Code     string          `json:"code"`
	Severity WarningSeverity `json:"severity"`
	Message  string          `json:"message"`
}

func buildWarnings(plan *Plan, cfg config.GameConfig, analysis inspect.Analysis, targetFound bool) {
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

	if cfg.Mods.RenoDX && (strings.TrimSpace(cfg.Mods.RenoDXAddon) == "" || strings.ContainsAny(cfg.Mods.RenoDXAddon, "*?")) {
		plan.Warnings = append(plan.Warnings, Warning{
			Code:     WarnRenoDXNoMatch,
			Severity: SeverityWarning,
			Message:  "RenoDX is enabled, but no matching .addon64/.addon32 file was resolved from the catalog.",
		})
	}

	if cfg.Mods.Luma && (strings.TrimSpace(cfg.Mods.LumaMod) == "" || strings.ContainsAny(cfg.Mods.LumaMod, "*?")) {
		plan.Warnings = append(plan.Warnings, Warning{
			Code:     WarnLumaNoMatch,
			Severity: SeverityWarning,
			Message:  "Luma Framework is enabled, but no matching release .zip was resolved from the catalog.",
		})
	}

	if cfg.Mods.RenoDX && cfg.Mods.Luma {
		plan.Warnings = append(plan.Warnings, Warning{
			Code:     WarnRenoDXWithLuma,
			Severity: SeverityWarning,
			Message:  "Both RenoDX and Luma Framework are enabled: overlapping HDR and shader hooks may conflict.",
		})
	}

	if cfg.Mods.SpecialK && (cfg.Mods.RenoDX || cfg.Mods.Luma) {
		paired := "RenoDX"
		switch {
		case cfg.Mods.RenoDX && cfg.Mods.Luma:
			paired = "RenoDX and Luma"
		case cfg.Mods.Luma:
			paired = "Luma"
		}
		plan.Warnings = append(plan.Warnings, Warning{
			Code:     WarnSpecialKHDRConflict,
			Severity: SeverityWarning,
			Message:  fmt.Sprintf("Special K is paired with %s: disable Special K built-in HDR/scRGB to avoid double HDR processing.", paired),
		})
	}

	if cfg.Mods.OptiScaler && analysis.Arch == inspect.ArchX86 {
		plan.Warnings = append(plan.Warnings, Warning{
			Code:     WarnOptiScalerX86,
			Severity: SeverityWarning,
			Message:  "OptiScaler requires a 64-bit (x64) game binary, but a 32-bit (x86) executable was detected.",
		})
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

	if cfg.TargetExe != "" && len(analysis.Candidates) > 0 && !targetFound {
		fallback := analysis.PrimaryRelExe
		if fallback == "" {
			fallback = "automatic detection"
		}
		plan.Warnings = append(plan.Warnings, Warning{
			Code:     WarnTargetExeNotFound,
			Severity: SeverityWarning,
			Message:  fmt.Sprintf("Configured target executable %q was not found; falling back to %s.", cfg.TargetExe, fallback),
		})
	}

	if analysis.OutdatedMSVCP140 && (cfg.Mods.Luma || cfg.Mods.RenoDX) {
		addonLabel := "RenoDX"
		switch {
		case cfg.Mods.RenoDX && cfg.Mods.Luma:
			addonLabel = "Luma and RenoDX"
		case cfg.Mods.Luma:
			addonLabel = "Luma"
		}
		verNote := "msvcp140.dll < 14.40"
		if v := strings.TrimSpace(analysis.MSVCP140Version); v != "" {
			verNote = fmt.Sprintf("msvcp140.dll %s; 14.40+ required", v)
		}
		plan.Warnings = append(plan.Warnings, Warning{
			Code:     WarnOutdatedVCRuntime,
			Severity: SeverityWarning,
			Message:  fmt.Sprintf("Proton prefix has an outdated VC++ runtime (%s): %s may crash on launch. Install vcrun2022 in the Proton prefix (via winetricks or protontricks).", verNote, addonLabel),
		})
	}
}

// HasWarningCode reports whether the plan contains a warning with the given code.
func (p Plan) HasWarningCode(code string) bool {
	return slices.ContainsFunc(p.Warnings, func(w Warning) bool {
		return w.Code == code
	})
}
