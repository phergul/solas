package catalog

import (
	"path/filepath"
	"slices"
	"strings"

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

	for i, mod := range idx.RenoDX {
		var stem64, stem32 string
		if mod.Addon64 != "" {
			stem64 = addonStemSlug(mod.Addon64)
			appendUniqueIdx(m.byAllModStem, stem64, i)
		}
		if mod.Addon32 != "" {
			stem32 = addonStemSlug(mod.Addon32)
			appendUniqueIdx(m.byAllModStem, stem32, i)
		}
		if mod.Generic && !isNamedGameRow(mod) {
			continue
		}
		if mod.SteamAppID != "" {
			appendUniqueIdx(m.byAppID, mod.SteamAppID, i)
		}
		for _, alias := range splitGameAliases(mod.GameName) {
			strict := normalizeStrictTitle(alias)
			canon := normalizeCanonicalFromStrict(strict)
			edition := normalizeEditionStrippedFromCanon(alias, canon)
			appendUniqueIdx(m.byStrict, strict, i)
			appendUniqueIdx(m.byCanonical, canon, i)
			appendUniqueIdx(m.byEdition, edition, i)
			appendUniqueIdx(m.byModSlug, compactSlug(strict), i)
			appendUniqueIdx(m.byModSlug, compactSlug(canon), i)
			appendUniqueIdx(m.byModSlug, compactSlug(edition), i)
		}
		if !isGenericAddonStem(stem64) {
			appendUniqueIdx(m.byModSlug, stem64, i)
		}
		if !isGenericAddonStem(stem32) {
			appendUniqueIdx(m.byModSlug, stem32, i)
		}
	}

	return m
}

// HasData reports whether the matcher has any indexed RenoDX mods or snapshot assets.
func (m *RenoDXMatcher) HasData() bool {
	return m != nil && (len(m.mods) > 0 || len(m.assets) > 0)
}

// MatchGame matches a non-native game against the pre-indexed RenoDX catalog, returning nil when unmatched.
func (m *RenoDXMatcher) MatchGame(appID, gameName, installDir string, analysis inspect.Analysis) *RenoDXMatch {
	if analysis.IsNativeLinux || !m.HasData() {
		return nil
	}
	primaryExe := analysis.PrimaryExe
	if primaryExe == "" {
		primaryExe = analysis.PrimaryRelExe
	}
	match, ok := m.Match(MatchQuery{
		AppID:      appID,
		GameName:   gameName,
		InstallDir: installDir,
		PrimaryExe: primaryExe,
		Arch:       analysis.Arch,
		Engine:     analysis.Engine,
	})
	if !ok {
		return nil
	}
	return &match
}

// MatchGame matches a non-native game against idx, returning nil when unmatched.
func (idx Index) MatchGame(appID, gameName, installDir string, analysis inspect.Analysis) *RenoDXMatch {
	if analysis.IsNativeLinux || !idx.HasRenoDXData() {
		return nil
	}
	return idx.NewRenoDXMatcher().MatchGame(appID, gameName, installDir, analysis)
}

// DeriveRenoDXOverride returns configuredAddon only when it differs from the automatic match.
func DeriveRenoDXOverride(configuredAddon string, match *RenoDXMatch) string {
	addon := strings.TrimSpace(configuredAddon)
	if addon == "" {
		return ""
	}
	if match != nil && strings.EqualFold(addon, match.AddonName) {
		return ""
	}
	return addon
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
	return idx.NewRenoDXMatcher().Match(q)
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
			Generic:     mod.Generic && !isNamedGameRow(mod),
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
		// Include compactSlug(strictQuery) so titles like "V Rising" and "X-Men" are not
		// broken by Roman numeral folding ("v" -> "5", "x" -> "10").
		querySlugs := make([]string, 0, 3)
		for _, raw := range []string{strictQuery, canonQuery, baseQuery} {
			if s := compactSlug(raw); len(s) >= 4 && !slices.Contains(querySlugs, s) {
				querySlugs = append(querySlugs, s)
			}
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
	case inspect.EngineGodot:
		preferredStems = godotFallbackStems
		fallbackLabel = "Godot"
	default:
		return RenoDXMatch{}, false
	}

	for _, wantStem := range preferredStems {
		for _, idxVal := range m.byAllModStem[wantStem] {
			if match, ok := buildModMatch(m.mods[idxVal], "engine"); ok {
				match.Generic = true
				match.GameName = genericMatchLabel(match.AddonName, fallbackLabel)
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
				GameName:    genericMatchLabel(asset.Name, fallbackLabel),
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
