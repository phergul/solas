package catalog

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	defaultUserAgent             = "Solas/0.1"
	defaultReShadeTagsURL        = "https://api.github.com/repos/crosire/reshade/tags?per_page=30"
	defaultOptiScalerReleasesURL = "https://api.github.com/repos/optiscaler/OptiScaler/releases?per_page=30"
	defaultFreshnessTTL          = 24 * time.Hour
	maxCatalogResponseBytes      = 4 << 20 // 4 MiB
)

// ErrNoVersionAvailable indicates no version could be resolved from remote catalog or local cache.
var ErrNoVersionAvailable = errors.New("no release version available")

// Release represents a discoverable upstream release for a graphics mod.
type Release struct {
	Version     string    `json:"version"`
	PublishedAt time.Time `json:"published_at,omitzero"`
	Prerelease  bool      `json:"prerelease,omitempty"`
	AssetURL    string    `json:"asset_url,omitempty"`
}

// Index holds cached upstream release metadata in ~/.cache/solas/catalog.json.
type Index struct {
	UpdatedAt  time.Time `json:"updated_at,omitzero"`
	ReShade    []Release `json:"reshade,omitempty"`
	OptiScaler []Release `json:"optiscaler,omitempty"`
}

// IsFresh reports whether the index was refreshed within ttl.
func (idx Index) IsFresh(now time.Time, ttl time.Duration) bool {
	if idx.UpdatedAt.IsZero() {
		return false
	}
	return now.Sub(idx.UpdatedAt) < ttl
}

// Client fetches and caches upstream release lists for ReShade and OptiScaler.
type Client struct {
	CachePath             string
	HTTPClient            *http.Client
	UserAgent             string
	ReShadeTagsURL        string
	OptiScalerReleasesURL string
	FreshnessTTL          time.Duration
}

// DefaultCachePath returns ~/.cache/solas/catalog.json (respecting XDG_CACHE_HOME).
func DefaultCachePath() (string, error) {
	if xdg := strings.TrimSpace(os.Getenv("XDG_CACHE_HOME")); xdg != "" {
		return filepath.Join(xdg, "solas", "catalog.json"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return "", fmt.Errorf("resolve user home directory: %w", err)
	}
	return filepath.Join(home, ".cache", "solas", "catalog.json"), nil
}

// NewClient constructs a catalog Client backed by cachePath.
func NewClient(cachePath string) *Client {
	return &Client{
		CachePath:             filepath.Clean(cachePath),
		HTTPClient:            &http.Client{Timeout: 20 * time.Second},
		UserAgent:             defaultUserAgent,
		ReShadeTagsURL:        defaultReShadeTagsURL,
		OptiScalerReleasesURL: defaultOptiScalerReleasesURL,
		FreshnessTTL:          defaultFreshnessTTL,
	}
}

// DefaultClient opens a catalog Client rooted at ~/.cache/solas/catalog.json.
func DefaultClient() (*Client, error) {
	p, err := DefaultCachePath()
	if err != nil {
		return nil, err
	}
	return NewClient(p), nil
}

// Load reads the cached catalog index from disk. Returns an empty Index when not yet created.
func (c *Client) Load() (Index, error) {
	raw, err := os.ReadFile(c.CachePath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Index{}, nil
		}
		return Index{}, fmt.Errorf("read catalog %s: %w", c.CachePath, err)
	}

	var idx Index
	if err := json.Unmarshal(raw, &idx); err != nil {
		return Index{}, fmt.Errorf("parse catalog %s: %w", c.CachePath, err)
	}
	return idx, nil
}

// Save writes idx atomically to c.CachePath.
func (c *Client) Save(idx Index) error {
	dir := filepath.Dir(c.CachePath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create catalog directory %s: %w", dir, err)
	}

	data, err := json.MarshalIndent(idx, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal catalog: %w", err)
	}
	data = append(data, '\n')

	tmp, err := os.CreateTemp(dir, ".solas-catalog-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp catalog: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp catalog: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync temp catalog: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp catalog: %w", err)
	}
	if err := os.Chmod(tmpName, 0o644); err != nil {
		return fmt.Errorf("chmod temp catalog: %w", err)
	}
	if err := os.Rename(tmpName, c.CachePath); err != nil {
		return fmt.Errorf("commit catalog: %w", err)
	}
	cleanup = false
	return nil
}

// Refresh queries upstream GitHub APIs for ReShade and OptiScaler releases and updates catalog.json.
func (c *Client) Refresh(ctx context.Context) (Index, error) {
	prev, _ := c.Load()
	next := Index{
		UpdatedAt:  time.Now().UTC(),
		ReShade:    prev.ReShade,
		OptiScaler: prev.OptiScaler,
	}

	var errs []error
	if rs, err := c.fetchReShadeReleases(ctx); err != nil {
		errs = append(errs, fmt.Errorf("reshade releases: %w", err))
	} else if len(rs) > 0 {
		next.ReShade = rs
	}

	if opti, err := c.fetchOptiScalerReleases(ctx); err != nil {
		errs = append(errs, fmt.Errorf("optiscaler releases: %w", err))
	} else if len(opti) > 0 {
		next.OptiScaler = opti
	}

	if len(errs) == 2 {
		return prev, errors.Join(errs...)
	}

	if saveErr := c.Save(next); saveErr != nil {
		errs = append(errs, saveErr)
	}
	return next, errors.Join(errs...)
}

// ResolveReShadeVersion returns preferred when set, otherwise resolves the latest ReShade version
// using the fresh catalog, an online refresh, a stale catalog, or locally cached versions.
func (c *Client) ResolveReShadeVersion(ctx context.Context, preferred string, cachedVersions []string) (string, error) {
	if v := strings.TrimPrefix(strings.TrimSpace(preferred), "v"); v != "" {
		return v, nil
	}

	ttl := c.FreshnessTTL
	if ttl <= 0 {
		ttl = defaultFreshnessTTL
	}

	idx, _ := c.Load()
	if len(idx.ReShade) > 0 && idx.IsFresh(time.Now().UTC(), ttl) {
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
		var assetURL string
		for _, a := range r.Assets {
			lower := strings.ToLower(a.Name)
			if strings.HasSuffix(lower, ".7z") || strings.HasSuffix(lower, ".zip") {
				assetURL = a.BrowserDownloadURL
				break
			}
		}
		out = append(out, Release{
			Version:     strings.TrimSpace(r.TagName),
			PublishedAt: r.PublishedAt,
			Prerelease:  r.Prerelease,
			AssetURL:    assetURL,
		})
	}
	return out, nil
}

func (c *Client) getJSON(ctx context.Context, url string, dst any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return fmt.Errorf("build request %s: %w", url, err)
	}
	ua := c.UserAgent
	if ua == "" {
		ua = defaultUserAgent
	}
	req.Header.Set("User-Agent", ua)
	req.Header.Set("Accept", "application/vnd.github+json")

	hc := c.HTTPClient
	if hc == nil {
		hc = &http.Client{Timeout: 20 * time.Second}
	}
	resp, err := hc.Do(req)
	if err != nil {
		return fmt.Errorf("GET %s: %w", url, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GET %s: HTTP %d", url, resp.StatusCode)
	}

	dec := json.NewDecoder(http.MaxBytesReader(nil, resp.Body, maxCatalogResponseBytes))
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("decode %s: %w", url, err)
	}
	return nil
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
	parts := strings.Split(v, ".")
	nums := make([]int, 0, len(parts))
	for _, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil {
			break
		}
		nums = append(nums, n)
	}
	return nums
}
