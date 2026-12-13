package catalog

import (
	"regexp"
	"strings"
	"unicode"

	"github.com/phergul/solas/internal/inspect"
)

var (
	reTechParen = regexp.MustCompile(`(?i)\((?:dx9|dx10|dx11|dx12|directx\s*\d+|vulkan|opengl|pc|steam|windows|64-?bit|32-?bit|x64|x86|hdr|win64|win32)\)`)

	editionSuffixes = []string{
		"game of the year edition",
		"goty edition",
		"goty",
		"definitive edition",
		"ultimate edition",
		"complete edition",
		"digital deluxe edition",
		"digital deluxe",
		"deluxe edition",
		"gold edition",
		"standard edition",
		"special edition",
		"anniversary edition",
		"collectors edition",
		"legendary edition",
		"royal edition",
		"platinum edition",
		"windows edition",
		"pc edition",
		"directors cut",
		"intergrade",
	}

	romanNumerals = map[string]string{
		"ii":   "2",
		"iii":  "3",
		"iv":   "4",
		"v":    "5",
		"vi":   "6",
		"vii":  "7",
		"viii": "8",
		"ix":   "9",
		"x":    "10",
		"xi":   "11",
		"xii":  "12",
		"xiii": "13",
		"xiv":  "14",
		"xv":   "15",
		"xvi":  "16",
		"xvii": "17",
		"xviii": "18",
		"xix":  "19",
		"xx":   "20",
	}

	genericAddonStems = map[string]bool{
		"generic":      true,
		"universal":    true,
		"unreal":       true,
		"unrealengine": true,
		"ue4":          true,
		"ue5":          true,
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
		"generic":             true,
		"universal":           true,
		"unreal engine":       true,
		"unreal engine 4":     true,
		"unreal engine 5":     true,
		"unreal engine 4 5":   true,
		"unity":               true,
		"unity engine":        true,
		"cryengine":           true,
		"godot":               true,
		"directx 9":           true,
		"directx 11":          true,
		"directx 12":          true,
		"generic unreal":      true,
		"generic unity":       true,
	}
)

// MatchRenoDX finds the best matching RenoDX .addon64/.addon32 mod in idx for a Steam game.
// arch should be inspect.ArchX64, inspect.ArchX86, or "" / inspect.ArchUnknown.
func (idx Index) MatchRenoDX(appID, gameName string, arch inspect.Arch) (RenoDXMatch, bool) {
	if !idx.HasRenoDXData() {
		return RenoDXMatch{}, false
	}

	appID = strings.TrimSpace(appID)
	strictQuery := normalizeStrictTitle(gameName)
	canonQuery := normalizeCanonicalTitle(gameName)
	baseQuery := normalizeEditionStrippedTitle(gameName)
	if appID == "" && strictQuery == "" {
		return RenoDXMatch{}, false
	}

	assetsByName := make(map[string]RenoDXAsset, len(idx.RenoDXAssets))
	for _, a := range idx.RenoDXAssets {
		assetsByName[strings.ToLower(a.Name)] = a
	}

	// Build a match from a Mods.md entry if it has an addon compatible with arch.
	buildModMatch := func(mod RenoDXMod, kind string) (RenoDXMatch, bool) {
		addonName, dlURL, sha, matchedArch, ok := pickModAddonForArch(mod, arch, assetsByName)
		if !ok {
			return RenoDXMatch{}, false
		}
		return RenoDXMatch{
			GameName:    mod.GameName,
			AddonName:   addonName,
			DownloadURL: dlURL,
			SHA256:      sha,
			Arch:        matchedArch,
			Status:      mod.Status,
			Maintainer:  mod.Maintainer,
			Notes:       mod.Notes,
			MatchKind:   kind,
		}, true
	}

	// Tier 1: Explicit Steam AppID match from Mods.md.
	if appID != "" {
		for _, mod := range idx.RenoDX {
			if mod.Generic || mod.SteamAppID == "" || mod.SteamAppID != appID {
				continue
			}
			if m, ok := buildModMatch(mod, "appid"); ok {
				return m, true
			}
		}
	}

	if strictQuery == "" {
		return RenoDXMatch{}, false
	}

	// Tier 2: Exact strict normalized title match against Mods.md aliases.
	for _, mod := range idx.RenoDX {
		if mod.Generic {
			continue
		}
		for _, alias := range splitGameAliases(mod.GameName) {
			if normalizeStrictTitle(alias) == strictQuery {
				if m, ok := buildModMatch(mod, "exact"); ok {
					return m, true
				}
			}
		}
	}

	// Tier 3: Canonical title match (Roman numerals, &/and, optional leading "the").
	for _, mod := range idx.RenoDX {
		if mod.Generic {
			continue
		}
		for _, alias := range splitGameAliases(mod.GameName) {
			if normalizeCanonicalTitle(alias) == canonQuery {
				if m, ok := buildModMatch(mod, "normalized"); ok {
					return m, true
				}
			}
		}
	}

	// Tier 4: Edition-stripped title match (e.g. "Control Ultimate Edition" -> "Control").
	if baseQuery != "" {
		for _, mod := range idx.RenoDX {
			if mod.Generic {
				continue
			}
			for _, alias := range splitGameAliases(mod.GameName) {
				if normalizeEditionStrippedTitle(alias) == baseQuery {
					if m, ok := buildModMatch(mod, "edition"); ok {
						return m, true
					}
				}
			}
		}
	}

	// Tier 5: Exact compact alphanumeric slug match against Mods.md titles/addon stems,
	// then snapshot release asset stems (minimum 4 chars to prevent short-slug collisions).
	querySlugs := make([]string, 0, 2)
	if s := compactSlug(canonQuery); len(s) >= 4 {
		querySlugs = append(querySlugs, s)
	}
	if s := compactSlug(baseQuery); len(s) >= 4 && (len(querySlugs) == 0 || querySlugs[0] != s) {
		querySlugs = append(querySlugs, s)
	}

	for _, qSlug := range querySlugs {
		for _, mod := range idx.RenoDX {
			if mod.Generic {
				continue
			}
			matched := false
			for _, alias := range splitGameAliases(mod.GameName) {
				if compactSlug(normalizeCanonicalTitle(alias)) == qSlug ||
					compactSlug(normalizeEditionStrippedTitle(alias)) == qSlug {
					matched = true
					break
				}
			}
			if !matched {
				if (mod.Addon64 != "" && addonStemSlug(mod.Addon64) == qSlug) ||
					(mod.Addon32 != "" && addonStemSlug(mod.Addon32) == qSlug) {
					matched = true
				}
			}
			if matched {
				if m, ok := buildModMatch(mod, "slug"); ok {
					return m, true
				}
			}
		}
	}

	// Fallback: match directly against snapshot release asset filenames.
	for _, qSlug := range querySlugs {
		for _, asset := range idx.RenoDXAssets {
			if isGenericAddonFilename(asset.Name) {
				continue
			}
			assetArch := addonArch(asset.Name)
			if !archCompatible(arch, assetArch) {
				continue
			}
			if addonStemSlug(asset.Name) == qSlug {
				return RenoDXMatch{
					GameName:    gameName,
					AddonName:   asset.Name,
					DownloadURL: asset.DownloadURL,
					SHA256:      asset.SHA256,
					Arch:        assetArch,
					MatchKind:   "slug",
				}, true
			}
		}
	}

	return RenoDXMatch{}, false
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

func splitGameAliases(title string) []string {
	raw := strings.TrimSpace(title)
	if raw == "" {
		return nil
	}
	if !strings.Contains(raw, " / ") {
		return []string{raw}
	}
	var out []string
	for part := range strings.SplitSeq(raw, " / ") {
		if p := strings.TrimSpace(part); p != "" {
			out = append(out, p)
		}
	}
	return out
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

// normalizeStrictTitle folds Unicode accents/symbols, strips trademarks and apostrophes,
// and collapses punctuation into single ASCII spaces.
func normalizeStrictTitle(s string) string {
	var b strings.Builder
	b.Grow(len(s))

	lastSpace := true
	writeSpace := func() {
		if !lastSpace {
			b.WriteByte(' ')
			lastSpace = true
		}
	}
	writeWord := func(w string) {
		b.WriteString(w)
		lastSpace = false
	}

	for _, r := range s {
		switch r {
		case '™', '®', '©':
			continue
		case '\'', '’', '‘', '`':
			// Remove apostrophes inside words ("Baldur's" -> "baldurs", "Assassin's" -> "assassins").
			continue
		case '&':
			writeSpace()
			writeWord("&")
			writeSpace()
			continue
		case 'Δ', 'δ':
			writeSpace()
			writeWord("delta")
			writeSpace()
			continue
		case '×':
			writeSpace()
			writeWord("x")
			writeSpace()
			continue
		case 'æ', 'Æ':
			writeWord("ae")
			continue
		case 'œ', 'Œ':
			writeWord("oe")
			continue
		case 'ß':
			writeWord("ss")
			continue
		}

		folded := foldLatinRune(unicode.ToLower(r))
		if (folded >= 'a' && folded <= 'z') || (folded >= '0' && folded <= '9') {
			b.WriteRune(folded)
			lastSpace = false
		} else {
			writeSpace()
		}
	}

	return strings.TrimSpace(b.String())
}

// normalizeCanonicalTitle applies strict normalization plus Roman numeral folding,
// "&" -> "and", and optional leading "the " removal.
func normalizeCanonicalTitle(s string) string {
	tokens := strings.Fields(normalizeStrictTitle(s))
	if len(tokens) == 0 {
		return ""
	}
	if len(tokens) > 1 && tokens[0] == "the" {
		tokens = tokens[1:]
	}
	for i, tok := range tokens {
		if tok == "&" {
			tokens[i] = "and"
			continue
		}
		if arabic, ok := romanNumerals[tok]; ok {
			tokens[i] = arabic
			continue
		}
		if tok == "i" && i > 0 {
			prev := tokens[i-1]
			if prev == "part" || prev == "episode" || prev == "chapter" || prev == "act" || prev == "vol" || prev == "volume" {
				tokens[i] = "1"
			}
		}
	}
	return strings.Join(tokens, " ")
}

// normalizeEditionStrippedTitle removes technical parentheticals and trailing edition suffixes
// before canonical normalization.
func normalizeEditionStrippedTitle(s string) string {
	stripped := reTechParen.ReplaceAllString(s, " ")
	canon := normalizeCanonicalTitle(stripped)
	if canon == "" {
		return ""
	}

	for {
		changed := false
		for _, suffix := range editionSuffixes {
			if before, ok := strings.CutSuffix(canon, " "+suffix); ok && strings.TrimSpace(before) != "" {
				canon = strings.TrimSpace(before)
				changed = true
				break
			}
		}
		if !changed {
			break
		}
	}
	return canon
}

func compactSlug(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func foldLatinRune(r rune) rune {
	switch r {
	case 'á', 'à', 'â', 'ä', 'ã', 'å', 'ā', 'ă', 'ą':
		return 'a'
	case 'ç', 'ć', 'č', 'ĉ':
		return 'c'
	case 'ď', 'đ':
		return 'd'
	case 'é', 'è', 'ê', 'ë', 'ē', 'ĕ', 'ė', 'ę', 'ě':
		return 'e'
	case 'ğ', 'ĝ':
		return 'g'
	case 'í', 'ì', 'î', 'ï', 'ĩ', 'ī', 'ĭ', 'į':
		return 'i'
	case 'ł', 'ĺ', 'ľ':
		return 'l'
	case 'ñ', 'ń', 'ň', 'ņ':
		return 'n'
	case 'ó', 'ò', 'ô', 'ö', 'õ', 'ø', 'ō', 'ŏ', 'ő':
		return 'o'
	case 'ŕ', 'ř':
		return 'r'
	case 'ś', 'š', 'ş', 'ŝ':
		return 's'
	case 'ť', 'ţ':
		return 't'
	case 'ú', 'ù', 'û', 'ü', 'ũ', 'ū', 'ŭ', 'ů', 'ű', 'ų':
		return 'u'
	case 'ý', 'ÿ', 'ŷ':
		return 'y'
	case 'ź', 'ž', 'ż':
		return 'z'
	default:
		return r
	}
}
