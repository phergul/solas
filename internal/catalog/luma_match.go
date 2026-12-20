package catalog

import (
	"path/filepath"
	"strings"

	"github.com/phergul/solas/internal/inspect"
)

// LumaMatcher pre-indexes cached Luma Framework assets for fast repeated game matching.
type LumaMatcher struct {
	assets      []LumaAsset
	byStrict    map[string][]int
	byCanonical map[string][]int
	byEdition   map[string][]int
	bySlug      map[string][]int
	byGeneric   map[inspect.Engine][]int
}

// NewLumaMatcher builds a pre-indexed matcher for repeated Match calls against idx.
func (idx Index) NewLumaMatcher() *LumaMatcher {
	m := &LumaMatcher{
		assets: idx.Luma,
	}
	if len(idx.Luma) == 0 {
		return m
	}
	m.byStrict = make(map[string][]int, len(idx.Luma))
	m.byCanonical = make(map[string][]int, len(idx.Luma))
	m.byEdition = make(map[string][]int, len(idx.Luma))
	m.bySlug = make(map[string][]int, len(idx.Luma)*2)
	m.byGeneric = make(map[inspect.Engine][]int, 2)

	for i, asset := range idx.Luma {
		if asset.Generic {
			slug := compactSlug(normalizeStrictTitle(asset.GameName))
			switch {
			case strings.Contains(slug, "unity"):
				m.byGeneric[inspect.EngineUnity] = append(m.byGeneric[inspect.EngineUnity], i)
			case strings.Contains(slug, "unreal"):
				m.byGeneric[inspect.EngineUnreal] = append(m.byGeneric[inspect.EngineUnreal], i)
			}
			continue
		}
		title := asset.GameName
		if title == "" {
			title, _, _ = parseLumaAssetMeta(asset.Name)
		}
		strict := normalizeStrictTitle(title)
		canon := normalizeCanonicalFromStrict(strict)
		edition := normalizeEditionStrippedFromCanon(title, canon)
		appendUniqueIdx(m.byStrict, strict, i)
		appendUniqueIdx(m.byCanonical, canon, i)
		appendUniqueIdx(m.byEdition, edition, i)
		appendUniqueIdx(m.bySlug, compactSlug(strict), i)
		appendUniqueIdx(m.bySlug, compactSlug(canon), i)
		appendUniqueIdx(m.bySlug, compactSlug(edition), i)
	}
	return m
}

// HasData reports whether the matcher has any indexed Luma assets.
func (m *LumaMatcher) HasData() bool {
	return m != nil && len(m.assets) > 0
}

// MatchGame matches a non-native game against the pre-indexed Luma catalog, returning nil when unmatched.
func (m *LumaMatcher) MatchGame(appID, gameName, installDir string, analysis inspect.Analysis) *LumaMatch {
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

// MatchLumaGame matches a non-native game against idx, returning nil when unmatched.
func (idx Index) MatchLumaGame(appID, gameName, installDir string, analysis inspect.Analysis) *LumaMatch {
	if analysis.IsNativeLinux || !idx.HasLumaData() {
		return nil
	}
	return idx.NewLumaMatcher().MatchGame(appID, gameName, installDir, analysis)
}

// DeriveLumaOverride returns configuredMod only when it differs from the automatic match.
func DeriveLumaOverride(configuredMod string, match *LumaMatch) string {
	mod := strings.TrimSpace(configuredMod)
	if mod == "" {
		return ""
	}
	if match != nil && strings.EqualFold(mod, match.AssetName) {
		return ""
	}
	return mod
}

// Match finds the best matching Luma release asset for q using the precomputed index.
func (m *LumaMatcher) Match(q MatchQuery) (LumaMatch, bool) {
	if !m.HasData() {
		return LumaMatch{}, false
	}

	pickCandidate := func(indices []int, kind string) (LumaMatch, bool) {
		var fallback *LumaAsset
		for _, idxVal := range indices {
			a := m.assets[idxVal]
			if a.Arch != "" && !archCompatible(q.Arch, a.Arch) {
				continue
			}
			// Prefer exact arch-tagged asset over arch-neutral when both exist.
			if a.Arch != "" && q.Arch != "" && q.Arch != inspect.ArchUnknown && a.Arch == string(q.Arch) {
				return lumaMatchFromAsset(a, kind), true
			}
			if fallback == nil {
				fallback = new(a)
			}
		}
		if fallback != nil {
			return lumaMatchFromAsset(*fallback, kind), true
		}
		return LumaMatch{}, false
	}

	strictQuery := normalizeStrictTitle(q.GameName)
	canonQuery := normalizeCanonicalFromStrict(strictQuery)
	baseQuery := normalizeEditionStrippedFromCanon(q.GameName, canonQuery)

	if strictQuery != "" {
		if match, ok := pickCandidate(m.byStrict[strictQuery], "exact"); ok {
			return match, true
		}
		if match, ok := pickCandidate(m.byCanonical[canonQuery], "normalized"); ok {
			return match, true
		}
		if baseQuery != "" {
			if match, ok := pickCandidate(m.byEdition[baseQuery], "edition"); ok {
				return match, true
			}
		}
		for _, raw := range []string{strictQuery, canonQuery, baseQuery} {
			if s := compactSlug(raw); len(s) >= 4 {
				if match, ok := pickCandidate(m.bySlug[s], "slug"); ok {
					return match, true
				}
			}
		}
	}

	if dir := strings.TrimSpace(q.InstallDir); dir != "" {
		base := filepath.Base(filepath.Clean(dir))
		for _, slug := range extractPathCandidateSlugs(base) {
			if match, ok := pickCandidate(m.bySlug[slug], "dir"); ok {
				return match, true
			}
		}
	}
	if exe := strings.TrimSpace(q.PrimaryExe); exe != "" {
		base := filepath.Base(strings.ReplaceAll(exe, `\`, "/"))
		base = strings.TrimSuffix(base, filepath.Ext(base))
		for _, slug := range extractExeCandidateSlugs(base) {
			if match, ok := pickCandidate(m.bySlug[slug], "exe"); ok {
				return match, true
			}
		}
	}

	if indices := m.byGeneric[q.Engine]; len(indices) > 0 {
		if match, ok := pickCandidate(indices, "engine"); ok {
			return match, true
		}
	}

	return LumaMatch{}, false
}

func lumaMatchFromAsset(a LumaAsset, kind string) LumaMatch {
	return LumaMatch{
		GameName:    a.GameName,
		AssetName:   a.Name,
		DownloadURL: a.DownloadURL,
		SHA256:      a.SHA256,
		Arch:        a.Arch,
		ReleaseTag:  a.ReleaseTag,
		Generic:     a.Generic,
		MatchKind:   kind,
	}
}
