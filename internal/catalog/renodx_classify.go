package catalog

import (
	"strings"

	"github.com/phergul/solas/internal/inspect"
)

var (
	genericAddonStems = map[string]bool{
		"generic":      true,
		"universal":    true,
		"unreal":       true,
		"unrealengine": true,
		"ue":           true,
		"ue4":          true,
		"ue5":          true,
		"ueextended":   true,
		"ue4extended":  true,
		"ue5extended":  true,
		"unity":        true,
		"unityengine":  true,
		"cryengine":    true,
		"godot":        true,
		"dx9":          true,
		"dx10":         true,
		"dx11":         true,
		"dx12":         true,
		"d3d9":         true,
		"d3d11":        true,
		"d3d12":        true,
	}

	genericModNames = map[string]bool{
		"generic":                true,
		"universal":              true,
		"unreal engine":          true,
		"unreal engine 4":        true,
		"unreal engine 5":        true,
		"unreal engine 4 5":      true,
		"unreal engine extended": true,
		"ue extended":            true,
		"unity":                  true,
		"unity engine":           true,
		"cryengine":              true,
		"godot":                  true,
		"directx 9":              true,
		"directx 11":             true,
		"directx 12":             true,
		"generic unreal":         true,
		"generic unity":          true,
	}

	// Generic executable/directory names that must never be matched as game identifiers.
	ignoredExeDirSlugs = map[string]bool{
		"game": true, "start": true, "play": true, "main": true,
		"client": true, "launcher": true, "bootstrap": true, "shipping": true,
		"win64": true, "win32": true, "binaries": true, "retail": true,
		"release": true, "steam": true, "common": true, "steamapps": true,
		"unreal": true, "unity": true, "godot": true, "demo": true,
		"gameclient": true, "gamelauncher": true, "application": true,
	}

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
	if genericModNames[norm] {
		return true
	}
	return strings.HasPrefix(norm, "generic ") || strings.HasPrefix(norm, "universal ")
}

func isGenericAddonFilename(name string) bool {
	stem := addonStemSlug(name)
	if stem == "" {
		return false
	}
	return genericAddonStems[stem]
}
