package catalog

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// LoadOrRefreshRenoDX returns a fresh cached Index containing RenoDX data, refreshes
// only stale or missing RenoDX sources from upstream, and falls back to the cached Index when offline.
func (c *Client) LoadOrRefreshRenoDX(ctx context.Context) (Index, error) {
	idx, loadErr := c.Load()
	now := time.Now().UTC()
	ttl := c.freshnessTTL()
	modsFresh := idx.IsSourceFresh(sourceRenoDXMods, now, ttl)
	assetsFresh := idx.IsSourceFresh(sourceRenoDXAssets, now, ttl)
	if idx.HasRenoDXData() && modsFresh && assetsFresh {
		return idx, nil
	}

	var need SourceMask
	if !idx.HasRenoDXData() || !modsFresh {
		need |= SourceRenoDXMods
	}
	if !idx.HasRenoDXData() || !assetsFresh {
		need |= SourceRenoDXAssets
	}
	refreshed, refreshErr := c.RefreshSources(ctx, need)
	if refreshed.HasRenoDXData() {
		return refreshed, nil
	}
	if idx.HasRenoDXData() {
		return idx, nil
	}
	if refreshErr != nil {
		return idx, refreshErr
	}
	return idx, loadErr
}

// ResolveReShadeVersion returns preferred when set, otherwise resolves the latest ReShade version
// using the fresh catalog, an online refresh, a stale catalog, or locally cached versions.
func (c *Client) ResolveReShadeVersion(ctx context.Context, preferred string, cachedVersions []string) (string, error) {
	if v := strings.TrimPrefix(strings.TrimSpace(preferred), "v"); v != "" {
		return v, nil
	}

	idx, _ := c.Load()
	if len(idx.ReShade) > 0 && idx.IsSourceFresh(sourceReShade, time.Now().UTC(), c.freshnessTTL()) {
		return idx.ReShade[0].Version, nil
	}

	refreshed, refreshErr := c.RefreshSources(ctx, SourceReShade)
	if len(refreshed.ReShade) > 0 {
		return refreshed.ReShade[0].Version, nil
	}
	if len(idx.ReShade) > 0 {
		return idx.ReShade[0].Version, nil
	}
	if len(cachedVersions) > 0 {
		sorted := slices.Clone(cachedVersions)
		slices.SortFunc(sorted, CompareVersionsDesc)
		return sorted[0], nil
	}

	if refreshErr != nil {
		return "", fmt.Errorf("%w: could not fetch ReShade releases (%w) and no cached version found", ErrNoVersionAvailable, refreshErr)
	}
	return "", fmt.Errorf("%w: no ReShade version found in catalog or local cache", ErrNoVersionAvailable)
}

// ResolveOptiScalerRelease resolves the requested OptiScaler release (or the latest stable release when
// preferred is empty) from the fresh catalog, an online refresh, a stale catalog, or locally cached versions.
func (c *Client) ResolveOptiScalerRelease(ctx context.Context, preferred string, cachedVersions []string) (Release, error) {
	return c.resolveArchiveRelease(ctx, "OptiScaler", sourceOptiScaler, SourceOptiScaler, func(idx Index) []Release {
		return idx.OptiScaler
	}, preferred, cachedVersions)
}

// ResolveSpecialKRelease resolves the requested Special K release (or the latest stable release when
// preferred is empty) from the fresh catalog, an online refresh, a stale catalog, or locally cached versions.
func (c *Client) ResolveSpecialKRelease(ctx context.Context, preferred string, cachedVersions []string) (Release, error) {
	return c.resolveArchiveRelease(ctx, "Special K", sourceSpecialK, SourceSpecialK, func(idx Index) []Release {
		return idx.SpecialK
	}, preferred, cachedVersions)
}

func (c *Client) resolveArchiveRelease(
	ctx context.Context,
	label string,
	source string,
	sourceMask SourceMask,
	selectReleases func(Index) []Release,
	preferred string,
	cachedVersions []string,
) (Release, error) {
	want := strings.TrimSpace(preferred)

	idx, _ := c.Load()
	cachedList := selectReleases(idx)
	fresh := len(cachedList) > 0 && idx.IsSourceFresh(source, time.Now().UTC(), c.freshnessTTL())
	if fresh {
		if rel, ok := findOptiScalerRelease(cachedList, want); ok {
			return rel, nil
		}
		// Avoid triggering a full refresh when this source is already fresh
		// and a pinned version is simply outside the recent release window.
		if want != "" {
			for _, cv := range cachedVersions {
				if versionsMatch(cv, want) {
					return Release{Version: cv}, nil
				}
			}
			return Release{}, fmt.Errorf("%w: %s version %q not found in catalog or local cache", ErrNoVersionAvailable, label, want)
		}
	}

	refreshed, refreshErr := c.RefreshSources(ctx, sourceMask)
	if rel, ok := findOptiScalerRelease(selectReleases(refreshed), want); ok {
		return rel, nil
	}
	if rel, ok := findOptiScalerRelease(cachedList, want); ok {
		return rel, nil
	}

	if want != "" {
		for _, cv := range cachedVersions {
			if versionsMatch(cv, want) {
				return Release{Version: cv}, nil
			}
		}
	} else if len(cachedVersions) > 0 {
		sorted := slices.Clone(cachedVersions)
		slices.SortFunc(sorted, CompareVersionsDesc)
		for _, cv := range sorted {
			if !isPrereleaseVersion(cv) {
				return Release{Version: cv}, nil
			}
		}
		return Release{Version: sorted[0]}, nil
	}

	if refreshErr != nil {
		return Release{}, fmt.Errorf("%w: could not fetch %s releases (%w) and no cached version found", ErrNoVersionAvailable, label, refreshErr)
	}
	if want != "" {
		return Release{}, fmt.Errorf("%w: %s version %q not found in catalog or local cache", ErrNoVersionAvailable, label, want)
	}
	return Release{}, fmt.Errorf("%w: no %s release found in catalog or local cache", ErrNoVersionAvailable, label)
}

func findOptiScalerRelease(releases []Release, preferred string) (Release, bool) {
	if len(releases) == 0 {
		return Release{}, false
	}
	if preferred == "" {
		// Prefer stable releases with a downloadable asset.
		for _, r := range releases {
			if !r.Prerelease && !isPrereleaseVersion(r.Version) && strings.TrimSpace(r.AssetURL) != "" {
				return r, true
			}
		}
		for _, r := range releases {
			if !r.Prerelease && !isPrereleaseVersion(r.Version) {
				return r, true
			}
		}
		// Fall back to prereleases only if no stable release exists in the catalog.
		for _, r := range releases {
			if strings.TrimSpace(r.AssetURL) != "" {
				return r, true
			}
		}
		return releases[0], true
	}
	for _, r := range releases {
		if versionsMatch(r.Version, preferred) {
			return r, true
		}
	}
	return Release{}, false
}

func versionsMatch(a, b string) bool {
	na := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(a), "v"))
	nb := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(b), "v"))
	return na != "" && na == nb
}

func (c *Client) fetchReShadeReleasesConditional(ctx context.Context, etag string) ([]Release, string, bool, error) {
	url := c.ReShadeTagsURL
	if url == "" {
		url = defaultReShadeTagsURL
	}

	var tags []struct {
		Name string `json:"name"`
	}
	newETag, notModified, err := c.getJSONConditional(ctx, url, etag, &tags)
	if err != nil || notModified {
		return nil, newETag, notModified, err
	}

	seen := make(map[string]struct{}, len(tags))
	var out []Release
	for _, t := range tags {
		v := normalizeReShadeTag(t.Name)
		if v == "" {
			continue
		}
		if _, dup := seen[v]; dup {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, Release{Version: v})
	}

	slices.SortFunc(out, func(a, b Release) int {
		return CompareVersionsDesc(a.Version, b.Version)
	})
	return out, newETag, false, nil
}

func (c *Client) fetchOptiScalerReleases(ctx context.Context) ([]Release, error) {
	rels, _, _, err := c.fetchOptiScalerReleasesConditional(ctx, "")
	return rels, err
}

func (c *Client) fetchOptiScalerReleasesConditional(ctx context.Context, etag string) ([]Release, string, bool, error) {
	url := c.OptiScalerReleasesURL
	if url == "" {
		url = defaultOptiScalerReleasesURL
	}
	return c.fetchGitHubArchiveReleasesConditional(ctx, url, etag, scoreOptiScalerAsset)
}

func (c *Client) fetchSpecialKReleasesConditional(ctx context.Context, etag string) ([]Release, string, bool, error) {
	url := c.SpecialKReleasesURL
	if url == "" {
		url = defaultSpecialKReleasesURL
	}
	return c.fetchGitHubArchiveReleasesConditional(ctx, url, etag, scoreSpecialKAsset)
}

func (c *Client) fetchGitHubArchiveReleasesConditional(ctx context.Context, url, etag string, scoreAsset func(string) int) ([]Release, string, bool, error) {
	var releases []struct {
		TagName     string    `json:"tag_name"`
		Draft       bool      `json:"draft"`
		Prerelease  bool      `json:"prerelease"`
		PublishedAt time.Time `json:"published_at"`
		Assets      []struct {
			Name               string `json:"name"`
			BrowserDownloadURL string `json:"browser_download_url"`
			Digest             string `json:"digest"`
		} `json:"assets"`
	}
	newETag, notModified, err := c.getJSONConditional(ctx, url, etag, &releases)
	if err != nil || notModified {
		return nil, newETag, notModified, err
	}

	var out []Release
	for _, r := range releases {
		if r.Draft || strings.TrimSpace(r.TagName) == "" {
			continue
		}
		var (
			bestScore = -1
			assetURL  string
			assetSHA  string
		)
		for _, a := range r.Assets {
			score := scoreAsset(a.Name)
			if score < 0 {
				continue
			}
			if score > bestScore {
				bestScore = score
				assetURL = a.BrowserDownloadURL
				assetSHA = parseGitHubSHA256Digest(a.Digest)
			}
		}
		out = append(out, Release{
			Version:     strings.TrimSpace(r.TagName),
			PublishedAt: r.PublishedAt,
			Prerelease:  r.Prerelease,
			AssetURL:    assetURL,
			SHA256:      assetSHA,
		})
	}
	return out, newETag, false, nil
}

func scoreOptiScalerAsset(name string) int {
	lower := strings.ToLower(strings.TrimSpace(name))
	var score int
	switch {
	case strings.HasSuffix(lower, ".7z"):
		score = 20
	case strings.HasSuffix(lower, ".zip"):
		score = 10
	default:
		return -1
	}
	if strings.Contains(lower, "optiscaler") {
		score += 10
	}
	for _, penalty := range []string{"pdb", "debug", "symbol", "source", "src"} {
		if strings.Contains(lower, penalty) {
			score -= 25
			break
		}
	}
	return score
}

func scoreSpecialKAsset(name string) int {
	lower := strings.ToLower(strings.TrimSpace(name))
	var score int
	switch {
	case strings.HasSuffix(lower, ".7z"):
		score = 20
	case strings.HasSuffix(lower, ".zip"):
		score = 10
	default:
		return -1
	}
	if strings.Contains(lower, "specialk") {
		score += 10
	}
	for _, penalty := range []string{"pdb", "debug", "symbol", "source", "src", "skif"} {
		if strings.Contains(lower, penalty) {
			score -= 25
			break
		}
	}
	return score
}

// normalizeReShadeTag parses a crosire/reshade tag like "v6.4.1" into "6.4.1".
// Non-numeric or pre-release tags that don't correspond to reshade.me downloads are skipped.
func normalizeReShadeTag(tag string) string {
	v := strings.TrimPrefix(strings.TrimSpace(tag), "v")
	if v == "" {
		return ""
	}
	parts := strings.Split(v, ".")
	if len(parts) < 2 || len(parts) > 4 {
		return ""
	}
	for _, p := range parts {
		if p == "" {
			return ""
		}
		if _, err := strconv.Atoi(p); err != nil {
			return ""
		}
	}
	return v
}

// CompareVersionsDesc orders semantic-like version strings newest-first.
// Stable versions sort newer than prereleases of the same numeric core (e.g. v0.7.7 > v0.7.7-pre11),
// and numeric runs inside prerelease suffixes compare numerically (e.g. pre11 > pre9).
func CompareVersionsDesc(a, b string) int {
	coreA, preA := splitVersionCoreAndPre(a)
	coreB, preB := splitVersionCoreAndPre(b)

	pa := splitNumericPrefix(coreA)
	pb := splitNumericPrefix(coreB)
	n := max(len(pa), len(pb))
	for i := range n {
		var va, vb int
		if i < len(pa) {
			va = pa[i]
		}
		if i < len(pb) {
			vb = pb[i]
		}
		if va != vb {
			return cmp.Compare(vb, va)
		}
	}

	// Stable (no prerelease) sorts newer than prerelease.
	if (preA == "") != (preB == "") {
		if preA == "" {
			return -1
		}
		return 1
	}
	if preA != "" && preB != "" {
		if c := compareNaturalDesc(preA, preB); c != 0 {
			return c
		}
	}

	return cmp.Compare(b, a)
}

func isPrereleaseVersion(v string) bool {
	_, pre := splitVersionCoreAndPre(v)
	return pre != ""
}

func splitVersionCoreAndPre(v string) (core, pre string) {
	s := strings.TrimSpace(v)
	if len(s) > 0 && (s[0] == 'v' || s[0] == 'V') {
		s = s[1:]
	}
	// Strip build metadata (+...)
	if plusIdx := strings.IndexByte(s, '+'); plusIdx >= 0 {
		s = s[:plusIdx]
	}
	if dashIdx := strings.IndexByte(s, '-'); dashIdx >= 0 {
		return s[:dashIdx], s[dashIdx+1:]
	}
	return s, ""
}

func compareNaturalDesc(a, b string) int {
	la := strings.ToLower(a)
	lb := strings.ToLower(b)
	ia, ib := 0, 0
	for ia < len(la) && ib < len(lb) {
		da := la[ia] >= '0' && la[ia] <= '9'
		db := lb[ib] >= '0' && lb[ib] <= '9'
		if da && db {
			ea := ia
			for ea < len(la) && la[ea] >= '0' && la[ea] <= '9' {
				ea++
			}
			eb := ib
			for eb < len(lb) && lb[eb] >= '0' && lb[eb] <= '9' {
				eb++
			}
			na, errA := strconv.Atoi(la[ia:ea])
			nb, errB := strconv.Atoi(lb[ib:eb])
			if errA == nil && errB == nil {
				if na != nb {
					return cmp.Compare(nb, na)
				}
			} else if c := cmp.Compare(lb[ib:eb], la[ia:ea]); c != 0 {
				return c
			}
			ia, ib = ea, eb
			continue
		}
		if la[ia] != lb[ib] {
			return cmp.Compare(lb[ib], la[ia])
		}
		ia++
		ib++
	}
	return cmp.Compare(len(lb), len(la))
}

func splitNumericPrefix(v string) []int {
	var nums []int
	for p := range strings.SplitSeq(v, ".") {
		end := 0
		for end < len(p) && p[end] >= '0' && p[end] <= '9' {
			end++
		}
		if end == 0 {
			break
		}
		n, err := strconv.Atoi(p[:end])
		if err != nil {
			break
		}
		nums = append(nums, n)
		if end < len(p) {
			break
		}
	}
	return nums
}
