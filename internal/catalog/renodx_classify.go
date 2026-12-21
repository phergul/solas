package catalog

import (
	"strings"

	"github.com/phergul/solas/internal/inspect"
)

var (
	unrealFallbackStems = []string{
		"ueextended", "ue4extended", "ue5extended",
		"unrealengine", "unreal", "ue5", "ue4", "ue",
	}
	unityFallbackStems = []string{
		"unityengine", "unity",
	}
	godotFallbackStems = []string{
		"godot",
	}
)

func isGenericAddonStem(stem string) bool {
	switch stem {
	case "generic", "universal",
		"unreal", "unrealengine", "ue", "ue4", "ue5",
		"ueextended", "ue4extended", "ue5extended",
		"unity", "unityengine", "cryengine", "godot",
		"dx9", "dx10", "dx11", "dx12",
		"d3d9", "d3d11", "d3d12":
		return true
	default:
		return false
	}
}

func isKnownGenericModName(norm string) bool {
	switch norm {
	case "generic", "universal",
		"unreal engine", "unreal engine 4", "unreal engine 5", "unreal engine 4 5",
		"unreal engine extended", "ue extended",
		"unity", "unity engine", "cryengine", "godot",
		"directx 9", "directx 11", "directx 12",
		"generic unreal", "generic unity":
		return true
	default:
		return false
	}
}

// isIgnoredExeDirSlug reports generic executable/directory names that must never be matched as game identifiers.
func isIgnoredExeDirSlug(slug string) bool {
	switch slug {
	case "game", "start", "play", "main",
		"client", "launcher", "bootstrap", "shipping",
		"win64", "win32", "binaries", "retail",
		"release", "steam", "common", "steamapps",
		"unreal", "unity", "godot", "demo",
		"gameclient", "gamelauncher", "application":
		return true
	default:
		return false
	}
}

func pickModAddonForArch(
	mod RenoDXMod,
	arch inspect.Arch,
	assetsByName map[string]RenoDXAsset,
) (addonName, dlURL, sha, matchedArch string, ok bool) {
	resolve := func(name, modURL string) (string, string, string) {
		if name == "" {
			return "", "", ""
		}
		asset, hasAsset := assetsByName[strings.ToLower(name)]
		if modURL == "" && hasAsset {
			return asset.Name, asset.DownloadURL, asset.SHA256
		}
		if hasAsset && strings.EqualFold(asset.DownloadURL, modURL) {
			return name, modURL, asset.SHA256
		}
		return name, modURL, ""
	}

	// Look for sibling architecture build in snapshot assets (e.g. Mods.md linked .addon64,
	// snapshot release also publishes matching .addon32 with the same stem).
	findSiblingAsset := func(otherName, wantExt string) (RenoDXAsset, bool) {
		if otherName == "" {
			return RenoDXAsset{}, false
		}
		stem := stripAddonExt(otherName)
		if stem == "" {
			return RenoDXAsset{}, false
		}
		asset, exists := assetsByName[strings.ToLower(stem+wantExt)]
		return asset, exists
	}

	switch arch {
	case inspect.ArchX86:
		if mod.Addon32 != "" {
			n, u, s := resolve(mod.Addon32, mod.Addon32URL)
			return n, u, s, string(inspect.ArchX86), true
		}
		if sibling, exists := findSiblingAsset(mod.Addon64, ".addon32"); exists {
			return sibling.Name, sibling.DownloadURL, sibling.SHA256, string(inspect.ArchX86), true
		}
		return "", "", "", "", false

	case inspect.ArchX64:
		if mod.Addon64 != "" {
			n, u, s := resolve(mod.Addon64, mod.Addon64URL)
			return n, u, s, string(inspect.ArchX64), true
		}
		if sibling, exists := findSiblingAsset(mod.Addon32, ".addon64"); exists {
			return sibling.Name, sibling.DownloadURL, sibling.SHA256, string(inspect.ArchX64), true
		}
		return "", "", "", "", false

	default:
		// Unknown arch: prefer x64, fall back to x86.
		if mod.Addon64 != "" {
			n, u, s := resolve(mod.Addon64, mod.Addon64URL)
			return n, u, s, string(inspect.ArchX64), true
		}
		if mod.Addon32 != "" {
			n, u, s := resolve(mod.Addon32, mod.Addon32URL)
			return n, u, s, string(inspect.ArchX86), true
		}
		return "", "", "", "", false
	}
}

func archCompatible(want inspect.Arch, assetArch string) bool {
	switch want {
	case inspect.ArchX64:
		return assetArch == string(inspect.ArchX64)
	case inspect.ArchX86:
		return assetArch == string(inspect.ArchX86)
	case "", inspect.ArchUnknown:
		return assetArch == string(inspect.ArchX64) || assetArch == string(inspect.ArchX86)
	default:
		return false
	}
}

func addonArch(name string) string {
	lower := strings.ToLower(strings.TrimSpace(name))
	switch {
	case strings.HasSuffix(lower, ".addon64"):
		return string(inspect.ArchX64)
	case strings.HasSuffix(lower, ".addon32"):
		return string(inspect.ArchX86)
	default:
		return ""
	}
}

func stripAddonExt(name string) string {
	lower := strings.ToLower(name)
	switch {
	case strings.HasSuffix(lower, ".addon64"):
		return name[:len(name)-len(".addon64")]
	case strings.HasSuffix(lower, ".addon32"):
		return name[:len(name)-len(".addon32")]
	default:
		return ""
	}
}

func addonStemSlug(name string) string {
	stem := strings.ToLower(stripAddonExt(strings.TrimSpace(name)))
	stem = strings.TrimPrefix(stem, "renodx-")
	stem = strings.TrimPrefix(stem, "renodx_")
	stem = strings.TrimPrefix(stem, "renodx")
	return compactSlug(stem)
}

func isGenericModRow(gameName, addon64, addon32 string, inGenericSection bool) bool {
	if isGenericModName(gameName) {
		return true
	}
	hasGenericAddon := (addon64 != "" && isGenericAddonFilename(addon64)) ||
		(addon32 != "" && isGenericAddonFilename(addon32))
	if hasGenericAddon {
		return true
	}
	// Only trust section heading when the row does not already carry a bespoke game addon filename.
	if inGenericSection && addon64 == "" && addon32 == "" {
		return true
	}
	return false
}

// isNamedGameRow reports whether a Mods.md row names a specific game, even when it ships a generic engine addon.
func isNamedGameRow(mod RenoDXMod) bool {
	return strings.TrimSpace(mod.GameName) != "" && !isGenericModName(mod.GameName)
}

// genericMatchLabel returns the engine display label for a generic fallback addon, never a specific game's title.
func genericMatchLabel(addonName, fallbackLabel string) string {
	if friendly := genericAddonDisplayName(addonName); friendly != "" {
		return friendly
	}
	return fallbackLabel
}

func genericAddonDisplayName(addonName string) string {
	switch addonStemSlug(addonName) {
	case "ueextended", "ue4extended", "ue5extended":
		return "Unreal Engine (Extended)"
	case "unrealengine", "unreal", "ue", "ue4", "ue5":
		return "Unreal Engine"
	case "unityengine", "unity":
		return "Unity"
	case "cryengine":
		return "CryEngine"
	case "godot":
		return "Godot"
	case "dx9", "d3d9":
		return "DirectX 9"
	case "dx10":
		return "DirectX 10"
	case "dx11", "d3d11":
		return "DirectX 11"
	case "dx12", "d3d12":
		return "DirectX 12"
	case "generic", "universal":
		return "Generic"
	default:
		return ""
	}
}

func isGenericModName(name string) bool {
	norm := normalizeStrictTitle(name)
	if norm == "" {
		return false
	}
	if isKnownGenericModName(norm) {
		return true
	}
	return strings.HasPrefix(norm, "generic ") || strings.HasPrefix(norm, "universal ")
}

func isGenericAddonFilename(name string) bool {
	stem := addonStemSlug(name)
	if stem == "" {
		return false
	}
	return isGenericAddonStem(stem)
}
