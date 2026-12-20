package catalog

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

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

func scoreArchiveAsset(name, keyword string, extraPenalties ...string) int {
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
	if strings.Contains(lower, keyword) {
		score += 10
	}
	penalize := func(penalties []string) bool {
		for _, penalty := range penalties {
			if strings.Contains(lower, penalty) {
				score -= 25
				return true
			}
		}
		return false
	}
	if !penalize([]string{"pdb", "debug", "symbol", "source", "src"}) {
		penalize(extraPenalties)
	}
	return score
}

func scoreOptiScalerAsset(name string) int {
	return scoreArchiveAsset(name, "optiscaler")
}

func scoreSpecialKAsset(name string) int {
	return scoreArchiveAsset(name, "specialk", "skif")
}

// normalizeReShadeTag parses a crosire/reshade tag like "v6.4.1" into "6.4.1".
// Non-numeric or pre-release tags that don't correspond to reshade.me downloads are skipped.
func normalizeReShadeTag(tag string) string {
	v := strings.TrimPrefix(strings.TrimSpace(tag), "v")
	if v == "" {
		return ""
	}
	count := 0
	for p := range strings.SplitSeq(v, ".") {
		count++
		if count > 4 || p == "" {
			return ""
		}
		if _, err := strconv.Atoi(p); err != nil {
			return ""
		}
	}
	if count < 2 {
		return ""
	}
	return v
}
