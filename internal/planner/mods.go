package planner

import (
	"strings"

	"github.com/phergul/solas/internal/config"
	"github.com/phergul/solas/internal/host"
	"github.com/phergul/solas/internal/inspect"
)

// ModControlState describes pure mod interaction and sensitivity rules derived from
// ModsConfig, game analysis, and host GPU vendor so presentation layers do not
// duplicate mod chaining or hardware rules.
type ModControlState struct {
	ReShadeForcedAddon bool
	ReShadeForcedBy    string
	AltProxyForced     bool
	AltProxySensitive  bool
	DLSSSpoofAllowed   bool
	DLSSSpoofEffective bool
	DLSSSpoofSubtitle  string
	OptiScalerSubtitle string
}

// EvaluateMods evaluates mod cross-dependencies (Special K chaining OptiScaler onto winmm.dll,
// NVIDIA disabling DLSS spoofing, RenoDX/Luma forcing ReShade Addon Support).
func EvaluateMods(mods config.ModsConfig, analysis inspect.Analysis, hostInfo host.Info) ModControlState {
	isNVIDIA := hostInfo.GPUVendor == host.GPUNVIDIA
	dlssSpoofAllowed := !isNVIDIA
	dlssSpoofEffective := dlssSpoofAllowed && mods.DLSSSpoofing

	altProxyForced := mods.OptiScaler && mods.SpecialK
	altProxySensitive := mods.OptiScaler && !mods.SpecialK

	optiSub := "Upscaler bridge (DLSS / FSR / XeSS)"
	if mods.OptiScaler {
		var subParts []string
		switch {
		case altProxyForced:
			subParts = append(subParts, "Chained via winmm.dll (under Special K)")
		case mods.AltProxyFallback:
			subParts = append(subParts, "Alt proxy (winmm.dll)")
		}
		if dlssSpoofEffective {
			subParts = append(subParts, "NVAPI spoofing")
		}
		if len(subParts) == 0 {
			optiSub = "Configure upscaler in-game (Insert)"
		} else {
			optiSub = strings.Join(subParts, ", ")
		}
	}

	dlssSub := "PROTON_FORCE_NVAPI=1 + bundled fakenvapi for DLSS-only games"
	switch {
	case isNVIDIA:
		dlssSub = "Not needed on NVIDIA GPUs (native NVAPI and DLSS available)"
	case analysis.IsDLSSOnly():
		dlssSub = "Recommended (DLSS-only game): PROTON_FORCE_NVAPI=1 + bundled fakenvapi"
	}

	reshadeForced := mods.RenoDX || mods.Luma
	forcedBy := ""
	switch {
	case mods.RenoDX && mods.Luma:
		forcedBy = "RenoDX and Luma"
	case mods.Luma:
		forcedBy = "Luma"
	case mods.RenoDX:
		forcedBy = "RenoDX"
	}

	return ModControlState{
		ReShadeForcedAddon: reshadeForced,
		ReShadeForcedBy:    forcedBy,
		AltProxyForced:     altProxyForced,
		AltProxySensitive:  altProxySensitive,
		DLSSSpoofAllowed:   dlssSpoofAllowed,
		DLSSSpoofEffective: dlssSpoofEffective,
		DLSSSpoofSubtitle:  dlssSub,
		OptiScalerSubtitle: optiSub,
	}
}
