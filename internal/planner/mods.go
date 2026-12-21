package planner

import (
	"strings"

	"github.com/phergul/solas/internal/config"
	"github.com/phergul/solas/internal/host"
	"github.com/phergul/solas/internal/inspect"
	"github.com/phergul/solas/internal/safeio"
)

// ModControlState describes pure mod interaction and sensitivity rules derived from
// ModsConfig, game analysis, and host GPU vendor so presentation layers do not
// duplicate mod chaining or hardware rules.
type ModControlState struct {
	ReShadeForcedAddon bool
	ReShadeForcedBy    string
	AltProxyForced     bool
	AltProxyEffective  bool
	AltProxySensitive  bool
	AltProxySubtitle   string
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
	altProxyEffective := altProxyForced || mods.AltProxyFallback
	altProxySensitive := mods.OptiScaler && !mods.SpecialK
	altProxySub := "Load OptiScaler via winmm.dll instead of primary graphics proxy"
	if altProxyForced {
		altProxySub = "Required by Special K (chains OptiScaler via winmm.dll)"
	}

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

	dlssSub := "Bundled fakenvapi + Proton NVAPI tweaks for DLSS-only games"
	switch {
	case isNVIDIA:
		dlssSub = "Not needed on NVIDIA GPUs (native NVAPI and DLSS available)"
	case analysis.IsDLSSOnly():
		dlssSub = "Recommended (DLSS-only game): bundled fakenvapi + Proton NVAPI tweaks"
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
		AltProxyEffective:  altProxyEffective,
		AltProxySensitive:  altProxySensitive,
		AltProxySubtitle:   altProxySub,
		DLSSSpoofAllowed:   dlssSpoofAllowed,
		DLSSSpoofEffective: dlssSpoofEffective,
		DLSSSpoofSubtitle:  dlssSub,
		OptiScalerSubtitle: optiSub,
	}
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
	if p == "" || !safeio.IsValidFilename(p) {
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

type modTweakImplication struct {
	sourceLabel string
	implies     map[string]any
}

func modImpliedTweaks(mods config.ModsConfig) []modTweakImplication {
	if mods.OptiScaler && mods.DLSSSpoofing {
		return []modTweakImplication{{
			sourceLabel: "OptiScaler DLSS Spoofing",
			implies: map[string]any{
				"proton_nvapi":       true,
				"proton_force_nvapi": true,
			},
		}}
	}
	return nil
}

func hasModImpliedTweaks(mods config.ModsConfig) bool {
	return mods.OptiScaler && mods.DLSSSpoofing
}
