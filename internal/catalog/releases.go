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
// from upstream when stale or missing, and falls back to the cached Index when offline.
func (c *Client) LoadOrRefreshRenoDX(ctx context.Context) (Index, error) {
	idx, loadErr := c.Load()
	if idx.HasRenoDXData() && idx.IsFresh(time.Now().UTC(), c.freshnessTTL()) {
		return idx, nil
	}

	refreshed, refreshErr := c.Refresh(ctx)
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
	if len(idx.ReShade) > 0 && idx.IsFresh(time.Now().UTC(), c.freshnessTTL()) {
		return idx.ReShade[0].Version, nil
	}

	refreshed, refreshErr := c.Refresh(ctx)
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

// ResolveOptiScalerRelease resolves the requested OptiScaler release (or the latest release when
// preferred is empty) from the fresh catalog, an online refresh, a stale catalog, or locally cached versions.
func (c *Client) ResolveOptiScalerRelease(ctx context.Context, preferred string, cachedVersions []string) (Release, error) {
	want := strings.TrimSpace(preferred)

	idx, _ := c.Load()
	if idx.IsFresh(time.Now().UTC(), c.freshnessTTL()) {
		if rel, ok := findOptiScalerRelease(idx.OptiScaler, want); ok {
			return rel, nil
		}
	}

	refreshed, refreshErr := c.Refresh(ctx)
	if rel, ok := findOptiScalerRelease(refreshed.OptiScaler, want); ok {
		return rel, nil
	}
	if rel, ok := findOptiScalerRelease(idx.OptiScaler, want); ok {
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
		return Release{Version: sorted[0]}, nil
	}

	if refreshErr != nil {
		return Release{}, fmt.Errorf("%w: could not fetch OptiScaler releases (%w) and no cached version found", ErrNoVersionAvailable, refreshErr)
	}
	if want != "" {
		return Release{}, fmt.Errorf("%w: OptiScaler version %q not found in catalog or local cache", ErrNoVersionAvailable, want)
	}
	return Release{}, fmt.Errorf("%w: no OptiScaler release found in catalog or local cache", ErrNoVersionAvailable)
}

func findOptiScalerRelease(releases []Release, preferred string) (Release, bool) {
	if len(releases) == 0 {
		return Release{}, false
	}
	if preferred == "" {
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

func (c *Client) fetchReShadeReleases(ctx context.Context) ([]Release, error) {
	url := c.ReShadeTagsURL
	if url == "" {
		url = defaultReShadeTagsURL
	}

	var tags []struct {
		Name string `json:"name"`
	}
	if err := c.getJSON(ctx, url, &tags); err != nil {
		return nil, err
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
	return out, nil
}

func (c *Client) fetchOptiScalerReleases(ctx context.Context) ([]Release, error) {
	url := c.OptiScalerReleasesURL
	if url == "" {
		url = defaultOptiScalerReleasesURL
	}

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
	if err := c.getJSON(ctx, url, &releases); err != nil {
		return nil, err
	}

	var out []Release
	for _, r := range releases {
		if r.Draft || strings.TrimSpace(r.TagName) == "" {
			continue
		}
		var assetURL, assetSHA, zipFallback, zipFallbackSHA string
		for _, a := range r.Assets {
			lower := strings.ToLower(a.Name)
			sha := parseGitHubSHA256Digest(a.Digest)
			switch {
			case strings.HasSuffix(lower, ".7z"):
				if assetURL == "" || strings.Contains(lower, "optiscaler") {
					assetURL = a.BrowserDownloadURL
					assetSHA = sha
				}
			case strings.HasSuffix(lower, ".zip"):
				if zipFallback == "" || strings.Contains(lower, "optiscaler") {
					zipFallback = a.BrowserDownloadURL
					zipFallbackSHA = sha
				}
			}
		}
		if assetURL == "" {
			assetURL = zipFallback
			assetSHA = zipFallbackSHA
		}
		out = append(out, Release{
			Version:     strings.TrimSpace(r.TagName),
			PublishedAt: r.PublishedAt,
			Prerelease:  r.Prerelease,
			AssetURL:    assetURL,
			SHA256:      assetSHA,
		})
	}
	return out, nil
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
func CompareVersionsDesc(a, b string) int {
	pa := splitNumericPrefix(strings.TrimPrefix(strings.TrimSpace(a), "v"))
	pb := splitNumericPrefix(strings.TrimPrefix(strings.TrimSpace(b), "v"))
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
	return cmp.Compare(b, a)
}

func splitNumericPrefix(v string) []int {
	if idx := strings.IndexAny(v, "-+"); idx >= 0 {
		v = v[:idx]
	}
	var nums []int
	for p := range strings.SplitSeq(v, ".") {
		n, err := strconv.Atoi(p)
		if err != nil {
			break
		}
		nums = append(nums, n)
	}
	return nums
}
