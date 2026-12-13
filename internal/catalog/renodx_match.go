package catalog

import (
	"cmp"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/phergul/solas/internal/inspect"
)

// MatchQuery supplies Steam and binary inspection signals for matching a RenoDX addon.
type MatchQuery struct {
	AppID      string
	GameName   string
	InstallDir string
	PrimaryExe string
	Arch       inspect.Arch
	Engine     inspect.Engine
}

var (
	reTechParen  = regexp.MustCompile(`(?i)\((?:dx9|dx10|dx11|dx12|directx\s*\d+|vulkan|opengl|pc|steam|windows|64-?bit|32-?bit|x64|x86|hdr|win64|win32)\)`)
	reExeSuffix  = regexp.MustCompile(`(?i)(?:[-_\s]+(?:win64|win32|shipping|x64|x86|64|32|dx12|dx11|dx9|d3d12|d3d11|vk|vulkan|steam|retail|release|client|game))+$`)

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
)

// RenoDXMatcher pre-indexes a catalog Index for fast O(1) repeated game matching.
type RenoDXMatcher struct {
	mods           []RenoDXMod
	assets         []RenoDXAsset
	assetsByName   map[string]RenoDXAsset
	byAppID        map[string][]int
	byStrict       map[string][]int
	byCanonical    map[string][]int
	byEdition      map[string][]int
	byModSlug      map[string][]int
	byAssetSlug    map[string][]int
	byAllModStem   map[string][]int
	byAllAssetStem map[string][]int
}

// NewRenoDXMatcher builds a pre-indexed matcher for repeated Match calls against idx.
func (idx Index) NewRenoDXMatcher() *RenoDXMatcher {
	m := &RenoDXMatcher{
		mods:   idx.RenoDX,
		assets: idx.RenoDXAssets,
	}
	if !idx.HasRenoDXData() {
		return m
	}

	m.assetsByName = make(map[string]RenoDXAsset, len(idx.RenoDXAssets))
	m.byAssetSlug = make(map[string][]int, len(idx.RenoDXAssets))
	m.byAllAssetStem = make(map[string][]int, len(idx.RenoDXAssets))
	for i, a := range idx.RenoDXAssets {
		m.assetsByName[strings.ToLower(a.Name)] = a
		stem := addonStemSlug(a.Name)
		if stem != "" {
			m.byAllAssetStem[stem] = append(m.byAllAssetStem[stem], i)
			if !isGenericAddonFilename(a.Name) {
				m.byAssetSlug[stem] = append(m.byAssetSlug[stem], i)
			}
		}
	}

	m.byAppID = make(map[string][]int, len(idx.RenoDX))
	m.byStrict = make(map[string][]int, len(idx.RenoDX))
	m.byCanonical = make(map[string][]int, len(idx.RenoDX))
	m.byEdition = make(map[string][]int, len(idx.RenoDX))
	m.byModSlug = make(map[string][]int, len(idx.RenoDX)*2)
	m.byAllModStem = make(map[string][]int, len(idx.RenoDX))

	appendIdx := func(dst map[string][]int, key string, idxVal int) {
		if key == "" {
			return
		}
		cur := dst[key]
		if len(cur) > 0 && cur[len(cur)-1] == idxVal {
			return
		}
		dst[key] = append(cur, idxVal)
	}

	for i, mod := range idx.RenoDX {
		var stem64, stem32 string
		if mod.Addon64 != "" {
			stem64 = addonStemSlug(mod.Addon64)
			appendIdx(m.byAllModStem, stem64, i)
		}
		if mod.Addon32 != "" {
			stem32 = addonStemSlug(mod.Addon32)
			appendIdx(m.byAllModStem, stem32, i)
		}
		if mod.Generic {
			continue
		}
		if mod.SteamAppID != "" {
			appendIdx(m.byAppID, mod.SteamAppID, i)
		}
		for _, alias := range splitGameAliases(mod.GameName) {
			strict := normalizeStrictTitle(alias)
			canon := normalizeCanonicalFromStrict(strict)
			edition := normalizeEditionStrippedFromCanon(alias, canon)
			appendIdx(m.byStrict, strict, i)
			appendIdx(m.byCanonical, canon, i)
			appendIdx(m.byEdition, edition, i)
			appendIdx(m.byModSlug, compactSlug(canon), i)
			appendIdx(m.byModSlug, compactSlug(edition), i)
		}
		appendIdx(m.byModSlug, stem64, i)
		appendIdx(m.byModSlug, stem32, i)
	}

	return m
}

// HasData reports whether the matcher has any indexed RenoDX mods or snapshot assets.
func (m *RenoDXMatcher) HasData() bool {
	return m != nil && (len(m.mods) > 0 || len(m.assets) > 0)
}

// Match finds the best matching RenoDX addon for q using the precomputed index.
func (m *RenoDXMatcher) Match(q MatchQuery) (RenoDXMatch, bool) {
	if !m.HasData() {
		return RenoDXMatch{}, false
	}

	appID := strings.TrimSpace(q.AppID)
	gameName := q.GameName
	arch := q.Arch
	strictQuery := normalizeStrictTitle(gameName)
	canonQuery := normalizeCanonicalFromStrict(strictQuery)
	baseQuery := normalizeEditionStrippedFromCanon(gameName, canonQuery)

	buildModMatch := func(mod RenoDXMod, kind string) (RenoDXMatch, bool) {
		addonName, dlURL, sha, matchedArch, ok := pickModAddonForArch(mod, arch, m.assetsByName)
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
			Generic:     mod.Generic,
			MatchKind:   kind,
		}, true
	}

	// Tier 1: Explicit Steam AppID match from Mods.md.
	if appID != "" {
		for _, idxVal := range m.byAppID[appID] {
			if match, ok := buildModMatch(m.mods[idxVal], "appid"); ok {
				return match, true
			}
		}
	}

	if strictQuery != "" {
		// Tier 2: Exact strict normalized title match against Mods.md aliases.
		for _, idxVal := range m.byStrict[strictQuery] {
			if match, ok := buildModMatch(m.mods[idxVal], "exact"); ok {
				return match, true
			}
		}

		// Tier 3: Canonical title match (Roman numerals, &/and, optional leading "the").
		for _, idxVal := range m.byCanonical[canonQuery] {
			if match, ok := buildModMatch(m.mods[idxVal], "normalized"); ok {
				return match, true
			}
		}

		// Tier 4: Edition-stripped title match (e.g. "Control Ultimate Edition" -> "Control").
		if baseQuery != "" {
			for _, idxVal := range m.byEdition[baseQuery] {
				if match, ok := buildModMatch(m.mods[idxVal], "edition"); ok {
					return match, true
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

		if match, ok := m.matchBySlugs(querySlugs, gameName, arch, "slug", buildModMatch); ok {
			return match, true
		}
	}

	// Tier 6: Install folder name and primary executable name slug fallback.
	if match, ok := m.matchByExeOrDir(q, buildModMatch); ok {
		return match, true
	}

	// Tier 7: Generic engine fallback (Unreal Engine / Unity) clearly flagged Generic=true.
	if match, ok := m.matchGenericEngine(q.Engine, arch, buildModMatch); ok {
		return match, true
	}

	return RenoDXMatch{}, false
}

func (m *RenoDXMatcher) matchBySlugs(
	slugs []string,
	gameName string,
	arch inspect.Arch,
	kind string,
	buildModMatch func(RenoDXMod, string) (RenoDXMatch, bool),
) (RenoDXMatch, bool) {
	for _, qSlug := range slugs {
		for _, idxVal := range m.byModSlug[qSlug] {
			if match, ok := buildModMatch(m.mods[idxVal], kind); ok {
				return match, true
			}
		}
	}

	for _, qSlug := range slugs {
		for _, idxVal := range m.byAssetSlug[qSlug] {
			asset := m.assets[idxVal]
			assetArch := addonArch(asset.Name)
			if !archCompatible(arch, assetArch) {
				continue
			}
			return RenoDXMatch{
				GameName:    gameName,
				AddonName:   asset.Name,
				DownloadURL: asset.DownloadURL,
				SHA256:      asset.SHA256,
				Arch:        assetArch,
				MatchKind:   kind,
			}, true
		}
	}

	return RenoDXMatch{}, false
}

func (m *RenoDXMatcher) matchByExeOrDir(
	q MatchQuery,
	buildModMatch func(RenoDXMod, string) (RenoDXMatch, bool),
) (RenoDXMatch, bool) {
	type signal struct {
		kind  string
		slugs []string
	}
	var signals []signal

	if dir := strings.TrimSpace(q.InstallDir); dir != "" {
		base := filepath.Base(filepath.Clean(dir))
		if slugs := extractPathCandidateSlugs(base); len(slugs) > 0 {
			signals = append(signals, signal{kind: "dir", slugs: slugs})
		}
	}
	if exe := strings.TrimSpace(q.PrimaryExe); exe != "" {
		base := filepath.Base(strings.ReplaceAll(exe, `\`, "/"))
		base = strings.TrimSuffix(base, filepath.Ext(base))
		if slugs := extractExeCandidateSlugs(base); len(slugs) > 0 {
			signals = append(signals, signal{kind: "exe", slugs: slugs})
		}
	}

	for _, sig := range signals {
		if match, ok := m.matchBySlugs(sig.slugs, q.GameName, q.Arch, sig.kind, buildModMatch); ok {
			return match, true
		}
	}
	return RenoDXMatch{}, false
}

func (m *RenoDXMatcher) matchGenericEngine(
	engine inspect.Engine,
	arch inspect.Arch,
	buildModMatch func(RenoDXMod, string) (RenoDXMatch, bool),
) (RenoDXMatch, bool) {
	var preferredStems []string
	var fallbackLabel string
	switch engine {
	case inspect.EngineUnreal:
		preferredStems = unrealFallbackStems
		fallbackLabel = "Unreal Engine"
	case inspect.EngineUnity:
		preferredStems = unityFallbackStems
		fallbackLabel = "Unity"
	default:
		return RenoDXMatch{}, false
	}

	for _, wantStem := range preferredStems {
		for _, idxVal := range m.byAllModStem[wantStem] {
			if match, ok := buildModMatch(m.mods[idxVal], "engine"); ok {
				match.Generic = true
				if match.GameName == "" {
					match.GameName = fallbackLabel
				}
				return match, true
			}
		}
		for _, idxVal := range m.byAllAssetStem[wantStem] {
			asset := m.assets[idxVal]
			assetArch := addonArch(asset.Name)
			if !archCompatible(arch, assetArch) {
				continue
			}
			return RenoDXMatch{
				GameName:    fallbackLabel,
				AddonName:   asset.Name,
				DownloadURL: asset.DownloadURL,
				SHA256:      asset.SHA256,
				Arch:        assetArch,
				Generic:     true,
				MatchKind:   "engine",
			}, true
		}
	}

	return RenoDXMatch{}, false
}

// MatchRenoDX finds the best matching RenoDX .addon64/.addon32 mod in idx by AppID, title, and arch.
func (idx Index) MatchRenoDX(appID, gameName string, arch inspect.Arch) (RenoDXMatch, bool) {
	return idx.MatchRenoDXForGame(MatchQuery{
		AppID:    appID,
		GameName: gameName,
		Arch:     arch,
	})
}

// MatchRenoDXForGame finds the best matching RenoDX .addon64/.addon32 mod in idx using
// AppID, game title, install folder, primary executable name, architecture, and engine fallback.
func (idx Index) MatchRenoDXForGame(q MatchQuery) (RenoDXMatch, bool) {
	if !idx.HasRenoDXData() {
		return RenoDXMatch{}, false
	}

	appID := strings.TrimSpace(q.AppID)
	gameName := q.GameName
	arch := q.Arch
	strictQuery := normalizeStrictTitle(gameName)
	canonQuery := normalizeCanonicalFromStrict(strictQuery)
	baseQuery := normalizeEditionStrippedFromCanon(gameName, canonQuery)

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
			Generic:     mod.Generic,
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

	if strictQuery != "" {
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

		if m, ok := idx.matchBySlugs(querySlugs, gameName, arch, "slug", buildModMatch); ok {
			return m, true
		}
	}

	// Tier 6: Install folder name and primary executable name slug fallback.
	if m, ok := idx.matchByExeOrDir(q, buildModMatch); ok {
		return m, true
	}

	// Tier 7: Generic engine fallback (Unreal Engine / Unity) clearly flagged Generic=true.
	if m, ok := idx.matchGenericEngine(q.Engine, arch, buildModMatch); ok {
		return m, true
	}

	return RenoDXMatch{}, false
}

func (idx Index) matchBySlugs(
	slugs []string,
	gameName string,
	arch inspect.Arch,
	kind string,
	buildModMatch func(RenoDXMod, string) (RenoDXMatch, bool),
) (RenoDXMatch, bool) {
	for _, qSlug := range slugs {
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
				if m, ok := buildModMatch(mod, kind); ok {
					return m, true
				}
			}
		}
	}

	for _, qSlug := range slugs {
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
					MatchKind:   kind,
				}, true
			}
		}
	}

	return RenoDXMatch{}, false
}

func (idx Index) matchByExeOrDir(
	q MatchQuery,
	buildModMatch func(RenoDXMod, string) (RenoDXMatch, bool),
) (RenoDXMatch, bool) {
	type signal struct {
		kind  string
		slugs []string
	}
	var signals []signal

	if dir := strings.TrimSpace(q.InstallDir); dir != "" {
		base := filepath.Base(filepath.Clean(dir))
		if slugs := extractPathCandidateSlugs(base); len(slugs) > 0 {
			signals = append(signals, signal{kind: "dir", slugs: slugs})
		}
	}
	if exe := strings.TrimSpace(q.PrimaryExe); exe != "" {
		base := filepath.Base(strings.ReplaceAll(exe, `\`, "/"))
		base = strings.TrimSuffix(base, filepath.Ext(base))
		if slugs := extractExeCandidateSlugs(base); len(slugs) > 0 {
			signals = append(signals, signal{kind: "exe", slugs: slugs})
		}
	}

	for _, sig := range signals {
		if m, ok := idx.matchBySlugs(sig.slugs, q.GameName, q.Arch, sig.kind, buildModMatch); ok {
			return m, true
		}
	}
	return RenoDXMatch{}, false
}

func (idx Index) matchGenericEngine(
	engine inspect.Engine,
	arch inspect.Arch,
	buildModMatch func(RenoDXMod, string) (RenoDXMatch, bool),
) (RenoDXMatch, bool) {
	var preferredStems []string
	var fallbackLabel string
	switch engine {
	case inspect.EngineUnreal:
		preferredStems = unrealFallbackStems
		fallbackLabel = "Unreal Engine"
	case inspect.EngineUnity:
		preferredStems = unityFallbackStems
		fallbackLabel = "Unity"
	default:
		return RenoDXMatch{}, false
	}

	for _, wantStem := range preferredStems {
		for _, mod := range idx.RenoDX {
			if (mod.Addon64 != "" && addonStemSlug(mod.Addon64) == wantStem) ||
				(mod.Addon32 != "" && addonStemSlug(mod.Addon32) == wantStem) {
				if m, ok := buildModMatch(mod, "engine"); ok {
					m.Generic = true
					if m.GameName == "" {
						m.GameName = fallbackLabel
					}
					return m, true
				}
			}
		}
		for _, asset := range idx.RenoDXAssets {
			if addonStemSlug(asset.Name) != wantStem {
				continue
			}
			assetArch := addonArch(asset.Name)
			if !archCompatible(arch, assetArch) {
				continue
			}
			return RenoDXMatch{
				GameName:    fallbackLabel,
				AddonName:   asset.Name,
				DownloadURL: asset.DownloadURL,
				SHA256:      asset.SHA256,
				Arch:        assetArch,
				Generic:     true,
				MatchKind:   "engine",
			}, true
		}
	}

	return RenoDXMatch{}, false
}

// ListRenoDXAddons returns all compatible .addon64/.addon32 options in idx for arch,
// ordered with generic engine addons first followed by game-specific addons alphabetically.
func (idx Index) ListRenoDXAddons(arch inspect.Arch) []RenoDXOption {
	if !idx.HasRenoDXData() {
		return nil
	}

	assetsByName := make(map[string]RenoDXAsset, len(idx.RenoDXAssets))
	for _, a := range idx.RenoDXAssets {
		assetsByName[strings.ToLower(a.Name)] = a
	}

	byAddon := make(map[string]RenoDXOption)
	addOpt := func(opt RenoDXOption) {
		if !isAddonFilename(opt.AddonName) {
			return
		}
		opt.Arch = addonArch(opt.AddonName)
		if !archCompatible(arch, opt.Arch) {
			return
		}
		key := strings.ToLower(opt.AddonName)
		if asset, ok := assetsByName[key]; ok {
			if opt.DownloadURL == "" {
				opt.DownloadURL = asset.DownloadURL
			}
			if opt.SHA256 == "" && strings.EqualFold(opt.DownloadURL, asset.DownloadURL) {
				opt.SHA256 = asset.SHA256
			}
		}
		if existing, exists := byAddon[key]; exists {
			if existing.GameName == "" && opt.GameName != "" {
				existing.GameName = opt.GameName
			}
			if existing.DownloadURL == "" && opt.DownloadURL != "" {
				existing.DownloadURL = opt.DownloadURL
			}
			if existing.SHA256 == "" && opt.SHA256 != "" {
				existing.SHA256 = opt.SHA256
			}
			if existing.Status == "" && opt.Status != "" {
				existing.Status = opt.Status
			}
			existing.Generic = existing.Generic || opt.Generic
			byAddon[key] = existing
			return
		}
		byAddon[key] = opt
	}

	for _, mod := range idx.RenoDX {
		if mod.Addon64 != "" {
			addOpt(RenoDXOption{
				AddonName:   mod.Addon64,
				GameName:    mod.GameName,
				DownloadURL: mod.Addon64URL,
				Status:      mod.Status,
				Generic:     mod.Generic || isGenericAddonFilename(mod.Addon64),
			})
		}
		if mod.Addon32 != "" {
			addOpt(RenoDXOption{
				AddonName:   mod.Addon32,
				GameName:    mod.GameName,
				DownloadURL: mod.Addon32URL,
				Status:      mod.Status,
				Generic:     mod.Generic || isGenericAddonFilename(mod.Addon32),
			})
		}
	}
	for _, asset := range idx.RenoDXAssets {
		addOpt(RenoDXOption{
			AddonName:   asset.Name,
			DownloadURL: asset.DownloadURL,
			SHA256:      asset.SHA256,
			Generic:     isGenericAddonFilename(asset.Name),
		})
	}

	out := make([]RenoDXOption, 0, len(byAddon))
	for _, opt := range byAddon {
		if opt.Generic {
			if friendly := genericAddonDisplayName(opt.AddonName); friendly != "" {
				opt.GameName = friendly
			}
		}
		out = append(out, opt)
	}
	slices.SortFunc(out, func(a, b RenoDXOption) int {
		if a.Generic != b.Generic {
			if a.Generic {
				return -1
			}
			return 1
		}
		la := strings.ToLower(a.GameName)
		if la == "" {
			la = strings.ToLower(a.AddonName)
		}
		lb := strings.ToLower(b.GameName)
		if lb == "" {
			lb = strings.ToLower(b.AddonName)
		}
		if c := cmp.Compare(la, lb); c != 0 {
			return c
		}
		return cmp.Compare(strings.ToLower(a.AddonName), strings.ToLower(b.AddonName))
	})
	return out
}

func extractPathCandidateSlugs(base string) []string {
	var slugs []string
	add := func(s string) {
		if len(s) < 5 || ignoredExeDirSlugs[s] {
			return
		}
		if !slices.Contains(slugs, s) {
			slugs = append(slugs, s)
		}
	}
	add(compactSlug(normalizeCanonicalTitle(base)))
	add(compactSlug(normalizeEditionStrippedTitle(base)))
	return slugs
}

func extractExeCandidateSlugs(stem string) []string {
	var slugs []string
	add := func(s string) {
		if len(s) < 5 || ignoredExeDirSlugs[s] {
			return
		}
		if !slices.Contains(slugs, s) {
			slugs = append(slugs, s)
		}
	}
	trimmed := strings.TrimSpace(reExeSuffix.ReplaceAllString(strings.TrimSpace(stem), ""))
	if trimmed != "" {
		add(compactSlug(normalizeCanonicalTitle(trimmed)))
	}
	add(compactSlug(normalizeCanonicalTitle(stem)))
	return slugs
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
	return normalizeCanonicalFromStrict(normalizeStrictTitle(s))
}

func normalizeCanonicalFromStrict(strict string) string {
	tokens := strings.Fields(strict)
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
	if strings.ContainsRune(s, '(') {
		s = reTechParen.ReplaceAllString(s, " ")
	}
	return stripEditionSuffixes(normalizeCanonicalTitle(s))
}

func normalizeEditionStrippedFromCanon(raw, canon string) string {
	if strings.ContainsRune(raw, '(') {
		canon = normalizeCanonicalTitle(reTechParen.ReplaceAllString(raw, " "))
	}
	return stripEditionSuffixes(canon)
}

func stripEditionSuffixes(canon string) string {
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
