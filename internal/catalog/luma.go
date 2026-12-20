package catalog

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/phergul/solas/internal/inspect"
)

// LumaAsset represents a per-game .zip release archive from Luma Framework releases.
type LumaAsset struct {
	Name        string    `json:"name"`
	GameName    string    `json:"game_name,omitempty"`
	DownloadURL string    `json:"download_url"`
	SHA256      string    `json:"sha256,omitempty"`
	Arch        string    `json:"arch,omitempty"`
	Size        int64     `json:"size,omitempty"`
	ReleaseTag  string    `json:"release_tag,omitempty"`
	UpdatedAt   time.Time `json:"updated_at,omitzero"`
	Generic     bool      `json:"generic,omitempty"`
}

// LumaMatch holds the resolved Luma Framework release match for an installed Steam game.
type LumaMatch struct {
	GameName    string `json:"game_name,omitempty"`
	AssetName   string `json:"asset_name"`
	DownloadURL string `json:"download_url,omitempty"`
	SHA256      string `json:"sha256,omitempty"`
	Arch        string `json:"arch,omitempty"`
	ReleaseTag  string `json:"release_tag,omitempty"`
	Generic     bool   `json:"generic,omitempty"`
	MatchKind   string `json:"match_kind,omitempty"`
}

// EngineLabel returns the display name of a generic Luma fallback match, defaulting to "Engine".
func (m LumaMatch) EngineLabel() string {
	if s := strings.TrimSpace(m.GameName); s != "" {
		return s
	}
	return "Engine"
}

// HasLumaData reports whether the index contains any cached Luma Framework release assets.
func (idx Index) HasLumaData() bool {
	return len(idx.Luma) > 0
}

// ResolveLumaAsset looks up download metadata for an exact Luma .zip asset filename.
func (idx Index) ResolveLumaAsset(assetName string) (LumaAsset, bool) {
	want := strings.TrimSpace(assetName)
	if !isLumaZipFilename(want) {
		return LumaAsset{}, false
	}
	for _, a := range idx.Luma {
		if strings.EqualFold(a.Name, want) {
			return a, true
		}
	}
	return LumaAsset{}, false
}

// ListLumaAssets returns all compatible Luma .zip assets in idx for arch,
// ordered with generic engine packs first followed by game-specific packs alphabetically.
func (idx Index) ListLumaAssets(arch inspect.Arch) []LumaAsset {
	if len(idx.Luma) == 0 {
		return nil
	}
	var out []LumaAsset
	for _, a := range idx.Luma {
		if a.Arch != "" && !archCompatible(arch, a.Arch) {
			continue
		}
		out = append(out, a)
	}
	slices.SortFunc(out, func(a, b LumaAsset) int {
		if a.Generic != b.Generic {
			if a.Generic {
				return -1
			}
			return 1
		}
		la := strings.ToLower(a.GameName)
		if la == "" {
			la = strings.ToLower(a.Name)
		}
		lb := strings.ToLower(b.GameName)
		if lb == "" {
			lb = strings.ToLower(b.Name)
		}
		if c := cmp.Compare(la, lb); c != 0 {
			return c
		}
		return cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return out
}

// LoadOrRefreshLuma returns a fresh cached Index containing Luma data, refreshes only the Luma
// source from upstream when stale or missing, and falls back to the cached Index when offline.
func (c *Client) LoadOrRefreshLuma(ctx context.Context) (Index, error) {
	idx, loadErr := c.Load()
	if idx.HasLumaData() && idx.IsSourceFresh(sourceLuma, time.Now().UTC(), c.freshnessTTL()) {
		return idx, nil
	}
	refreshed, refreshErr := c.RefreshSources(ctx, SourceLuma)
	if refreshed.HasLumaData() {
		return refreshed, nil
	}
	if idx.HasLumaData() {
		return idx, nil
	}
	if refreshErr != nil {
		return idx, refreshErr
	}
	return idx, loadErr
}

func (c *Client) fetchLumaAssetsConditional(ctx context.Context, etag string) ([]LumaAsset, string, bool, error) {
	u := c.LumaReleasesURL
	if u == "" {
		u = defaultLumaReleasesURL
	}
	body, newETag, notModified, err := c.doGetConditional(ctx, u, "application/vnd.github+json", etag)
	if err != nil || notModified {
		return nil, newETag, notModified, err
	}
	assets, err := ParseLumaReleasesJSON(body)
	if err != nil {
		return nil, "", false, err
	}
	return assets, newETag, false, nil
}

// ParseLumaReleasesJSON parses a GitHub releases JSON array for Luma-Framework and extracts
// deduplicated .zip release assets (newest release wins when an asset name repeats).
func ParseLumaReleasesJSON(raw []byte) ([]LumaAsset, error) {
	var releases []struct {
		TagName string `json:"tag_name"`
		Draft   bool   `json:"draft"`
		Assets  []struct {
			Name               string    `json:"name"`
			BrowserDownloadURL string    `json:"browser_download_url"`
			Size               int64     `json:"size"`
			UpdatedAt          time.Time `json:"updated_at"`
			Digest             string    `json:"digest"`
		} `json:"assets"`
	}
	if err := json.Unmarshal(raw, &releases); err != nil {
		return nil, fmt.Errorf("decode luma releases json: %w", err)
	}

	seen := make(map[string]struct{})
	var out []LumaAsset
	for _, r := range releases {
		if r.Draft {
			continue
		}
		tag := strings.TrimSpace(r.TagName)
		for _, a := range r.Assets {
			name := strings.TrimSpace(a.Name)
			dlURL := strings.TrimSpace(a.BrowserDownloadURL)
			if !isLumaZipFilename(name) || dlURL == "" || isIgnoredLumaAsset(name) {
				continue
			}
			key := strings.ToLower(name)
			if _, dup := seen[key]; dup {
				continue
			}
			seen[key] = struct{}{}

			gameName, arch, generic := parseLumaAssetMeta(name)
			out = append(out, LumaAsset{
				Name:        name,
				GameName:    gameName,
				DownloadURL: dlURL,
				SHA256:      parseGitHubSHA256Digest(a.Digest),
				Arch:        arch,
				Size:        a.Size,
				ReleaseTag:  tag,
				UpdatedAt:   a.UpdatedAt,
				Generic:     generic,
			})
		}
	}

	slices.SortFunc(out, func(a, b LumaAsset) int {
		return cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return out, nil
}

func isLumaZipFilename(name string) bool {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" || strings.ContainsAny(trimmed, `/\*?`) {
		return false
	}
	lower := strings.ToLower(trimmed)
	return strings.HasSuffix(lower, ".zip") && len(lower) > len(".zip")
}

func isIgnoredLumaAsset(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	for _, skip := range []string{"pdb", "debug", "symbol", "source", "src"} {
		if strings.Contains(lower, skip) {
			return true
		}
	}
	return false
}

func parseLumaAssetMeta(filename string) (gameName, arch string, generic bool) {
	stem := strings.TrimSuffix(strings.TrimSpace(filename), filepath.Ext(filename))
	lower := strings.ToLower(stem)
	if strings.HasPrefix(lower, "luma-") || strings.HasPrefix(lower, "luma_") {
		stem = stem[5:]
	}

	// Detect optional trailing arch marker (-x32, _x32, -x86, -x64, -win32, -win64).
	lowerStem := strings.ToLower(stem)
	for _, suffix := range []struct {
		tok  string
		arch string
	}{
		{"-x32", string(inspect.ArchX86)},
		{"_x32", string(inspect.ArchX86)},
		{"-x86", string(inspect.ArchX86)},
		{"_x86", string(inspect.ArchX86)},
		{"-win32", string(inspect.ArchX86)},
		{"_win32", string(inspect.ArchX86)},
		{"-x64", string(inspect.ArchX64)},
		{"_x64", string(inspect.ArchX64)},
		{"-win64", string(inspect.ArchX64)},
		{"_win64", string(inspect.ArchX64)},
	} {
		if strings.HasSuffix(lowerStem, suffix.tok) {
			arch = suffix.arch
			stem = stem[:len(stem)-len(suffix.tok)]
			break
		}
	}

	display := strings.TrimSpace(strings.NewReplacer("_", " ", "-", " ").Replace(stem))
	slug := compactSlug(normalizeStrictTitle(display))
	switch slug {
	case "unity", "unityengine":
		return "Unity Engine", arch, true
	case "unreal", "unrealengine":
		return "Unreal Engine", arch, true
	}
	return display, arch, false
}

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
		appendIdx(m.byStrict, strict, i)
		appendIdx(m.byCanonical, canon, i)
		appendIdx(m.byEdition, edition, i)
		appendIdx(m.bySlug, compactSlug(strict), i)
		appendIdx(m.bySlug, compactSlug(canon), i)
		appendIdx(m.bySlug, compactSlug(edition), i)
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
				cp := a
				fallback = &cp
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
