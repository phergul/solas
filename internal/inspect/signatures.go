package inspect

import (
	"context"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

func scanDirForAntiCheat(ctx context.Context, root string, maxRelDepth int, out map[AntiCheat]bool) {
	if maxRelDepth <= 0 || ctx.Err() != nil {
		return
	}
	rootClean := filepath.Clean(root)
	_ = filepath.WalkDir(rootClean, func(path string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return filepath.SkipAll
		}
		if err != nil || path == rootClean {
			return nil
		}
		rel, relErr := filepath.Rel(rootClean, path)
		if relErr != nil {
			return nil
		}
		lowerName := strings.ToLower(d.Name())
		if d.IsDir() {
			detectAntiCheatDir(lowerName, out)
			if strings.Count(filepath.ToSlash(rel), "/")+1 >= maxRelDepth {
				return filepath.SkipDir
			}
			return nil
		}
		detectAntiCheatFile(lowerName, out)
		return nil
	})
}

func detectAntiCheatDir(lowerName string, out map[AntiCheat]bool) {
	if strings.Contains(lowerName, "easyanticheat") {
		out[AntiCheatEAC] = true
	}
	if strings.Contains(lowerName, "battleye") {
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

func detectEngineDir(slashRel, lowerName string, s *scanSignals) {
	if !s.hasUEEngineDir && (lowerName == "engine" || hasPrefixFold(slashRel, "engine/binaries")) {
		s.hasUEEngineDir = true
	}
	if !s.hasUnityData && (lowerName == "managed" || lowerName == "il2cpp_data") && strings.Contains(strings.ToLower(slashRel), "_data/") {
		s.hasUnityData = true
	}
}

func detectEngineFile(slashRel, lowerName, fullPath string, s *scanSignals) {
	switch {
	case strings.HasSuffix(lowerName, "-win64-shipping.exe") || strings.HasSuffix(lowerName, "-wingdk-shipping.exe"):
		s.hasUEWin64Shipping = true
	case lowerName == "ue4prereqsetup_x64.exe" || lowerName == "ueprereqsetup_x64.exe":
		s.hasUEPrereq = true
	case strings.HasSuffix(lowerName, ".utoc") || strings.HasSuffix(lowerName, ".ucas"):
		if !s.hasUEPak && strings.Contains(strings.ToLower(slashRel), "content/paks/") {
			s.hasUEPak = true
		}
	case strings.HasSuffix(lowerName, ".pak"):
		if !s.hasUEPak && strings.Contains(strings.ToLower(slashRel), "content/paks/") {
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
	case lowerName == "globalgamemanagers" || lowerName == "data.unity3d" || lowerName == "unity default resources":
		if !s.hasUnityData && strings.Contains(strings.ToLower(slashRel), "_data/") {
			s.hasUnityData = true
		}
	case strings.HasSuffix(lowerName, ".pck"):
		if isGodotPCKFile(fullPath) {
			s.hasGodotPck = true
		}
	case lowerName == "redprelauncher.exe" || lowerName == "redlauncher.exe":
		s.hasREDMarker = true
	case strings.HasSuffix(lowerName, ".esm"):
		if !s.hasCreationESM && hasPrefixFold(slashRel, "data/") {
			s.hasCreationESM = true
		}
	case lowerName == "engine2.dll" || lowerName == "libengine2.so":
		s.hasSource2DLL = true
	case lowerName == "tier0.dll" || lowerName == "libtier0.so":
		s.hasSourceTier0 = true
	case lowerName == "superbundlelayout.toc":
		s.hasFrostbiteTOC = true
	}
}

func hasPrefixFold(s, prefix string) bool {
	return len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix)
}

// isGodotPCKFile checks the 4-byte Godot PCK magic header ("GDPC") so Wwise audio .pck
// soundbanks are not misclassified as Godot Engine games.
func isGodotPCKFile(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	var magic [4]byte
	if _, err := io.ReadFull(f, magic[:]); err != nil {
		return false
	}
	return magic[0] == 'G' && magic[1] == 'D' && magic[2] == 'P' && magic[3] == 'C'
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

var knownExistingModFiles = map[string]bool{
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

func isExistingModFilename(lowerName string) bool {
	return knownExistingModFiles[lowerName] ||
		strings.HasSuffix(lowerName, ".addon64") ||
		strings.HasSuffix(lowerName, ".addon32")
}
