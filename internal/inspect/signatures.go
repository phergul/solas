package inspect

import (
	"os"
	"sort"
	"strings"
)

func detectAntiCheatDir(lowerName string, out map[AntiCheat]bool) {
	if strings.Contains(lowerName, "easyanticheat") {
		out[AntiCheatEAC] = true
	}
	if lowerName == "battleye" || strings.Contains(lowerName, "battleye") {
		out[AntiCheatBattlEye] = true
	}
}

func detectAntiCheatFile(lowerName string, out map[AntiCheat]bool) {
	switch {
	case lowerName == "start_protected_game.exe",
		strings.Contains(lowerName, "easyanticheat"),
		strings.HasPrefix(lowerName, "eac_") && strings.HasSuffix(lowerName, ".dll"):
		out[AntiCheatEAC] = true
	case lowerName == "beclient.dll",
		lowerName == "beclient_x64.dll",
		lowerName == "beservice.exe",
		lowerName == "beservice_x64.exe",
		strings.HasSuffix(lowerName, "_be.exe"):
		out[AntiCheatBattlEye] = true
	}
}

func detectUpscalerFile(lowerName string, s *scanSignals) {
	switch {
	case lowerName == "sl.interposer.dll":
		s.hasStreamline = true
	case lowerName == "nvngx_dlss.dll", lowerName == "sl.dlss.dll":
		s.upscalers[UpscalerDLSS] = true
	case lowerName == "nvngx_dlssg.dll", lowerName == "sl.dlss_g.dll":
		s.upscalers[UpscalerDLSSG] = true
	case lowerName == "nvngx_dlssd.dll", lowerName == "sl.dlss_d.dll":
		s.upscalers[UpscalerDLSSD] = true
	case lowerName == "amd_fidelityfx_dx12.dll",
		lowerName == "amd_fidelityfx_vk.dll",
		strings.HasPrefix(lowerName, "amd_fidelityfx_loader") && strings.HasSuffix(lowerName, ".dll"),
		strings.HasPrefix(lowerName, "amd_fidelityfx_upscaler") && strings.HasSuffix(lowerName, ".dll"),
		strings.HasPrefix(lowerName, "amd_fidelityfx_framegeneration") && strings.HasSuffix(lowerName, ".dll"):
		s.upscalers[UpscalerFSR31] = true
		if strings.Contains(lowerName, "dx12") {
			s.apiHints[APIDX12] = true
		}
		if strings.Contains(lowerName, "_vk") {
			s.apiHints[APIVulkan] = true
		}
	case strings.HasPrefix(lowerName, "ffx_fsr3") && strings.HasSuffix(lowerName, ".dll"):
		s.upscalers[UpscalerFSR3] = true
		if strings.Contains(lowerName, "dx12") {
			s.apiHints[APIDX12] = true
		}
		if strings.Contains(lowerName, "vk") {
			s.apiHints[APIVulkan] = true
		}
	case strings.HasPrefix(lowerName, "ffx_fsr2") && strings.HasSuffix(lowerName, ".dll"):
		s.upscalers[UpscalerFSR2] = true
		if strings.Contains(lowerName, "dx12") {
			s.apiHints[APIDX12] = true
		}
		if strings.Contains(lowerName, "vk") {
			s.apiHints[APIVulkan] = true
		}
	case lowerName == "libxess.dll",
		lowerName == "libxess_dx11.dll",
		lowerName == "libxess_fg.dll":
		s.upscalers[UpscalerXeSS] = true
		if lowerName == "libxess_dx11.dll" {
			s.apiHints[APIDX11] = true
		}
	}
}

func detectAPIHintFile(lowerName string, apiHints map[GraphicsAPI]bool) {
	switch lowerName {
	case "d3d12core.dll":
		apiHints[APIDX12] = true
	}
}

func detectEngineDir(lowerRel, lowerName string, s *scanSignals) {
	if lowerName == "engine" || strings.HasPrefix(lowerRel, "engine/binaries") {
		s.hasUEEngineDir = true
	}
	if strings.HasSuffix(lowerName, "_data") {
		s.hasUnityData = true
	}
}

func detectEngineFile(lowerRel, lowerName, fullPath string, s *scanSignals) {
	switch {
	case strings.HasSuffix(lowerName, "-win64-shipping.exe") || strings.HasSuffix(lowerName, "-wingdk-shipping.exe"):
		s.hasUEWin64Shipping = true
	case lowerName == "ue4prereqsetup_x64.exe" || lowerName == "ueprereqsetup_x64.exe":
		s.hasUEPrereq = true
	case strings.HasSuffix(lowerName, ".utoc") || strings.HasSuffix(lowerName, ".ucas"):
		if strings.Contains(lowerRel, "content/paks/") {
			s.hasUEPak = true
		}
	case strings.HasSuffix(lowerName, ".pak"):
		if strings.Contains(lowerRel, "content/paks/") {
			s.hasUEPak = true
		}
		if strings.HasPrefix(lowerName, "re_chunk_") {
			s.hasREChunk = true
		}
	case lowerName == "unityplayer.dll" || lowerName == "unityplayer.so":
		s.hasUnityPlayer = true
		if lowerName == "unityplayer.dll" && s.unityPlayerPath == "" {
			s.unityPlayerPath = fullPath
		}
	case strings.HasSuffix(lowerName, ".pck"):
		s.hasGodotPck = true
	case lowerName == "redprelauncher.exe" || lowerName == "redlauncher.exe":
		s.hasREDMarker = true
	case strings.HasSuffix(lowerName, ".esm") && strings.HasPrefix(lowerRel, "data/"):
		s.hasCreationESM = true
	case lowerName == "engine2.dll" || lowerName == "libengine2.so":
		s.hasSource2DLL = true
	case lowerName == "tier0.dll" || lowerName == "libtier0.so":
		s.hasSourceTier0 = true
	case lowerName == "superbundlelayout.toc":
		s.hasFrostbiteTOC = true
	}
}

func resolveEngine(s scanSignals) Engine {
	switch {
	case s.hasUEWin64Shipping || (s.hasUEEngineDir && s.hasUEPak) || s.hasUEPrereq:
		return EngineUnreal
	case s.hasUnityPlayer || s.hasUnityData:
		return EngineUnity
	case s.hasREChunk:
		return EngineRE
	case s.hasREDMarker:
		return EngineRED
	case s.hasCreationESM:
		return EngineCreation
	case s.hasSource2DLL:
		return EngineSource2
	case s.hasSourceTier0:
		return EngineSource
	case s.hasFrostbiteTOC:
		return EngineFrostbite
	case s.hasGodotPck:
		return EngineGodot
	default:
		return EngineUnknown
	}
}

func detectExistingModFiles(targetDir string) []string {
	entries, err := os.ReadDir(targetDir)
	if err != nil {
		return nil
	}

	known := map[string]bool{
		"dxgi.dll":           true,
		"d3d9.dll":           true,
		"opengl32.dll":       true,
		"winmm.dll":          true,
		"version.dll":        true,
		"dinput8.dll":        true,
		"reshade.ini":        true,
		"reshade64.dll":      true,
		"reshade32.dll":      true,
		"optiscaler.ini":     true,
		"optiscaler.dll":     true,
		"d3dcompiler_47.dll": true,
	}

	var found []string
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		lower := strings.ToLower(name)
		if known[lower] ||
			strings.HasSuffix(lower, ".addon64") ||
			strings.HasSuffix(lower, ".addon32") {
			found = append(found, name)
		}
	}
	sort.Strings(found)
	return found
}
