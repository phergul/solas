package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/phergul/solas/internal/config"
)

const (
	defaultUserAgent             = "Solas/0.1"
	defaultReShadeTagsURL        = "https://api.github.com/repos/crosire/reshade/tags?per_page=30"
	defaultOptiScalerReleasesURL = "https://api.github.com/repos/optiscaler/OptiScaler/releases?per_page=30"
	defaultSpecialKReleasesURL   = "https://api.github.com/repos/SpecialKO/SpecialK/releases?per_page=30"
	defaultRenoDXModsURL         = "https://raw.githubusercontent.com/wiki/clshortfuse/renodx/Mods.md"
	defaultRenoDXSnapshotURL     = "https://api.github.com/repos/clshortfuse/renodx/releases/tags/snapshot"
	defaultLumaReleasesURL       = "https://api.github.com/repos/Filoppi/Luma-Framework/releases?per_page=30"
	defaultShaderPacksURL        = "https://raw.githubusercontent.com/crosire/reshade-shaders/list/EffectPackages.ini"
	defaultFreshnessTTL          = 24 * time.Hour
	maxCatalogResponseBytes      = 8 << 20 // 8 MiB

	sourceReShade      = "reshade"
	sourceOptiScaler   = "optiscaler"
	sourceSpecialK     = "specialk"
	sourceRenoDXMods   = "renodx_mods"
	sourceRenoDXAssets = "renodx_assets"
	sourceLuma         = "luma"
	sourceShaderPacks  = "shader_packs"
)

// ErrNoVersionAvailable indicates no version could be resolved from remote catalog or local cache.
var ErrNoVersionAvailable = errors.New("no release version available")

// ErrRateLimited indicates an upstream API rejected the request due to rate limiting.
var ErrRateLimited = errors.New("API rate limit exceeded")

// SourceState tracks freshness and HTTP ETag metadata for a single catalog source.
type SourceState struct {
	UpdatedAt time.Time `json:"updated_at,omitzero"`
	ETag      string    `json:"etag,omitempty"`
}

// Release represents a discoverable upstream release for a graphics mod.
type Release struct {
	Version     string    `json:"version"`
	PublishedAt time.Time `json:"published_at,omitzero"`
	Prerelease  bool      `json:"prerelease,omitempty"`
	AssetURL    string    `json:"asset_url,omitempty"`
	SHA256      string    `json:"sha256,omitempty"`
}

// Index holds cached upstream release, RenoDX/Luma mod, and ReShade shader pack metadata in ~/.cache/solas/catalog.json.
type Index struct {
	UpdatedAt    time.Time              `json:"updated_at,omitzero"`
	Sources      map[string]SourceState `json:"sources,omitempty"`
	ReShade      []Release              `json:"reshade,omitempty"`
	OptiScaler   []Release              `json:"optiscaler,omitempty"`
	SpecialK     []Release              `json:"specialk,omitempty"`
	RenoDX       []RenoDXMod            `json:"renodx,omitempty"`
	RenoDXAssets []RenoDXAsset          `json:"renodx_assets,omitempty"`
	Luma         []LumaAsset            `json:"luma,omitempty"`
	ShaderPacks  []ShaderPack           `json:"shader_packs,omitempty"`
}

// IsFresh reports whether the index was refreshed within ttl.
func (idx Index) IsFresh(now time.Time, ttl time.Duration) bool {
	if idx.UpdatedAt.IsZero() {
		return false
	}
	return now.Sub(idx.UpdatedAt) < ttl
}

// IsSourceFresh reports whether a specific catalog source was refreshed within ttl.
// Falls back to the legacy top-level UpdatedAt when per-source metadata is absent.
func (idx Index) IsSourceFresh(source string, now time.Time, ttl time.Duration) bool {
	if len(idx.Sources) > 0 {
		st, ok := idx.Sources[source]
		if !ok || st.UpdatedAt.IsZero() {
			return false
		}
		return now.Sub(st.UpdatedAt) < ttl
	}
	return idx.IsFresh(now, ttl)
}

// Client fetches and caches upstream release lists, RenoDX/Luma mod metadata, and ReShade shader packs.
type Client struct {
	CachePath             string
	HTTPClient            *http.Client
	UserAgent             string
	GitHubToken           string
	ReShadeTagsURL        string
	OptiScalerReleasesURL string
	SpecialKReleasesURL   string
	RenoDXModsURL         string
	RenoDXSnapshotURL     string
	LumaReleasesURL       string
	ShaderPacksURL        string
	FreshnessTTL          time.Duration

	mu sync.Mutex
}

// DefaultCachePath returns ~/.cache/solas/catalog.json (respecting XDG_CACHE_HOME).
func DefaultCachePath() (string, error) {
	if xdg := strings.TrimSpace(os.Getenv("XDG_CACHE_HOME")); xdg != "" && filepath.IsAbs(xdg) {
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
		SpecialKReleasesURL:   defaultSpecialKReleasesURL,
		RenoDXModsURL:         defaultRenoDXModsURL,
		RenoDXSnapshotURL:     defaultRenoDXSnapshotURL,
		LumaReleasesURL:       defaultLumaReleasesURL,
		ShaderPacksURL:        defaultShaderPacksURL,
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
	data, err := json.MarshalIndent(idx, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal catalog: %w", err)
	}
	data = append(data, '\n')
	if err := config.WriteFileAtomic(c.CachePath, data, 0o644); err != nil {
		return fmt.Errorf("commit catalog: %w", err)
	}
	return nil
}

// Refresh queries upstream GitHub APIs, the RenoDX wiki index, and EffectPackages.ini
// concurrently and updates catalog.json.
func (c *Client) Refresh(ctx context.Context) (Index, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	unlock, lockErr := config.AcquireFileLock(c.CachePath + ".lock")
	if lockErr == nil {
		defer unlock()
	}

	prev, _ := c.Load()
	now := time.Now().UTC()
	nextSources := maps.Clone(prev.Sources)
	if nextSources == nil {
		nextSources = make(map[string]SourceState, 7)
	}
	next := Index{
		UpdatedAt:    prev.UpdatedAt,
		Sources:      nextSources,
		ReShade:      prev.ReShade,
		OptiScaler:   prev.OptiScaler,
		SpecialK:     prev.SpecialK,
		RenoDX:       prev.RenoDX,
		RenoDXAssets: prev.RenoDXAssets,
		Luma:         prev.Luma,
		ShaderPacks:  prev.ShaderPacks,
	}

	etagFor := func(source string, hasData bool) string {
		if !hasData {
			return ""
		}
		return prev.Sources[source].ETag
	}

	var (
		rs          []Release
		rsETag      string
		rsNotMod    bool
		rsErr       error
		opti        []Release
		optiETag    string
		optiNotMod  bool
		optiErr     error
		sk          []Release
		skETag      string
		skNotMod    bool
		skErr       error
		mods        []RenoDXMod
		modsETag    string
		modsNotMod  bool
		modsErr     error
		assets      []RenoDXAsset
		assetsETag  string
		assetsNoMod bool
		assetsErr   error
		luma        []LumaAsset
		lumaETag    string
		lumaNotMod  bool
		lumaErr     error
		shaders     []ShaderPack
		shadersETag string
		shadersNoM  bool
		shadersErr  error
		wg          sync.WaitGroup
	)

	wg.Go(func() {
		rs, rsETag, rsNotMod, rsErr = c.fetchReShadeReleasesConditional(ctx, etagFor(sourceReShade, len(prev.ReShade) > 0))
	})
	wg.Go(func() {
		opti, optiETag, optiNotMod, optiErr = c.fetchOptiScalerReleasesConditional(ctx, etagFor(sourceOptiScaler, len(prev.OptiScaler) > 0))
	})
	wg.Go(func() {
		sk, skETag, skNotMod, skErr = c.fetchSpecialKReleasesConditional(ctx, etagFor(sourceSpecialK, len(prev.SpecialK) > 0))
	})
	wg.Go(func() {
		mods, modsETag, modsNotMod, modsErr = c.fetchRenoDXModsConditional(ctx, etagFor(sourceRenoDXMods, len(prev.RenoDX) > 0))
	})
	wg.Go(func() {
		assets, assetsETag, assetsNoMod, assetsErr = c.fetchRenoDXSnapshotAssetsConditional(ctx, etagFor(sourceRenoDXAssets, len(prev.RenoDXAssets) > 0))
	})
	wg.Go(func() {
		luma, lumaETag, lumaNotMod, lumaErr = c.fetchLumaAssetsConditional(ctx, etagFor(sourceLuma, len(prev.Luma) > 0))
	})
	wg.Go(func() {
		shaders, shadersETag, shadersNoM, shadersErr = c.fetchShaderPacksConditional(ctx, etagFor(sourceShaderPacks, len(prev.ShaderPacks) > 0))
	})
	wg.Wait()

	var errs []error
	if rsErr != nil {
		errs = append(errs, fmt.Errorf("reshade releases: %w", rsErr))
	} else {
		if !rsNotMod && len(rs) > 0 {
			next.ReShade = rs
		}
		next.Sources[sourceReShade] = SourceState{UpdatedAt: now, ETag: rsETag}
	}

	if optiErr != nil {
		errs = append(errs, fmt.Errorf("optiscaler releases: %w", optiErr))
	} else {
		if !optiNotMod && len(opti) > 0 {
			next.OptiScaler = opti
		}
		next.Sources[sourceOptiScaler] = SourceState{UpdatedAt: now, ETag: optiETag}
	}

	if skErr != nil {
		errs = append(errs, fmt.Errorf("specialk releases: %w", skErr))
	} else {
		if !skNotMod && len(sk) > 0 {
			next.SpecialK = sk
		}
		next.Sources[sourceSpecialK] = SourceState{UpdatedAt: now, ETag: skETag}
	}

	if modsErr != nil {
		errs = append(errs, fmt.Errorf("renodx mods index: %w", modsErr))
	} else {
		if !modsNotMod && len(mods) > 0 {
			next.RenoDX = mods
		}
		next.Sources[sourceRenoDXMods] = SourceState{UpdatedAt: now, ETag: modsETag}
	}

	if assetsErr != nil {
		errs = append(errs, fmt.Errorf("renodx snapshot assets: %w", assetsErr))
	} else {
		if !assetsNoMod && len(assets) > 0 {
			next.RenoDXAssets = assets
		}
		next.Sources[sourceRenoDXAssets] = SourceState{UpdatedAt: now, ETag: assetsETag}
	}

	if lumaErr != nil {
		errs = append(errs, fmt.Errorf("luma releases: %w", lumaErr))
	} else {
		if !lumaNotMod && len(luma) > 0 {
			next.Luma = luma
		}
		next.Sources[sourceLuma] = SourceState{UpdatedAt: now, ETag: lumaETag}
	}

	if shadersErr != nil {
		errs = append(errs, fmt.Errorf("reshade shader packs: %w", shadersErr))
	} else {
		if !shadersNoM && len(shaders) > 0 {
			next.ShaderPacks = shaders
		}
		next.Sources[sourceShaderPacks] = SourceState{UpdatedAt: now, ETag: shadersETag}
	}

	if len(errs) == 7 {
		return prev, errors.Join(errs...)
	}

	next.UpdatedAt = now
	if saveErr := c.Save(next); saveErr != nil {
		errs = append(errs, saveErr)
	}
	return next, errors.Join(errs...)
}

func (c *Client) freshnessTTL() time.Duration {
	if c.FreshnessTTL > 0 {
		return c.FreshnessTTL
	}
	return defaultFreshnessTTL
}

func (c *Client) getJSON(ctx context.Context, url string, dst any) error {
	_, _, err := c.getJSONConditional(ctx, url, "", dst)
	return err
}

func (c *Client) getJSONConditional(ctx context.Context, rawURL, etag string, dst any) (newETag string, notModified bool, err error) {
	body, newETag, notModified, err := c.doGetConditional(ctx, rawURL, "application/vnd.github+json", etag)
	if err != nil || notModified {
		return newETag, notModified, err
	}
	if err := json.Unmarshal(body, dst); err != nil {
		return "", false, fmt.Errorf("decode %s: %w", rawURL, err)
	}
	return newETag, false, nil
}

func (c *Client) getTextConditional(ctx context.Context, rawURL, etag string) (text, newETag string, notModified bool, err error) {
	body, newETag, notModified, err := c.doGetConditional(ctx, rawURL, "text/plain, text/markdown;q=0.9, */*;q=0.8", etag)
	if err != nil || notModified {
		return "", newETag, notModified, err
	}
	return string(body), newETag, false, nil
}

var defaultCatalogHTTPClient = &http.Client{Timeout: 20 * time.Second}

func (c *Client) githubToken() string {
	if tok := strings.TrimSpace(c.GitHubToken); tok != "" {
		return tok
	}
	return strings.TrimSpace(os.Getenv("GITHUB_TOKEN"))
}

func isGitHubAPIURL(rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return false
	}
	return strings.EqualFold(u.Scheme, "https") && strings.EqualFold(u.Hostname(), "api.github.com")
}

func (c *Client) doGetConditional(ctx context.Context, rawURL, accept, etag string) ([]byte, string, bool, error) {
	if err := validateCatalogURL(rawURL); err != nil {
		return nil, "", false, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, "", false, fmt.Errorf("build request %s: %w", rawURL, err)
	}
	ua := c.UserAgent
	if ua == "" {
		ua = defaultUserAgent
	}
	req.Header.Set("User-Agent", ua)
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	if strings.TrimSpace(etag) != "" {
		req.Header.Set("If-None-Match", strings.TrimSpace(etag))
	}
	if tok := c.githubToken(); tok != "" && isGitHubAPIURL(rawURL) {
		req.Header.Set("Authorization", "Bearer "+tok)
	}

	hc := c.HTTPClient
	if hc == nil {
		hc = defaultCatalogHTTPClient
	}
	hc = noDowngradeHTTPClient(hc)
	resp, err := hc.Do(req)
	if err != nil {
		return nil, "", false, fmt.Errorf("GET %s: %w", rawURL, err)
	}
	defer resp.Body.Close()

	respETag := strings.TrimSpace(resp.Header.Get("ETag"))
	if resp.StatusCode == http.StatusNotModified {
		if respETag == "" {
			respETag = strings.TrimSpace(etag)
		}
		return nil, respETag, true, nil
	}

	if resp.StatusCode == http.StatusTooManyRequests ||
		(resp.StatusCode == http.StatusForbidden && strings.TrimSpace(resp.Header.Get("X-RateLimit-Remaining")) == "0") {
		resetHint := ""
		if rawReset := strings.TrimSpace(resp.Header.Get("X-RateLimit-Reset")); rawReset != "" {
			if unixSec, parseErr := strconv.ParseInt(rawReset, 10, 64); parseErr == nil && unixSec > 0 {
				resetHint = fmt.Sprintf(", resets at %s", time.Unix(unixSec, 0).UTC().Format(time.RFC3339))
			}
		}
		return nil, "", false, fmt.Errorf("%w: GET %s (HTTP %d%s; set GITHUB_TOKEN for higher limits)", ErrRateLimited, rawURL, resp.StatusCode, resetHint)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, "", false, fmt.Errorf("GET %s: HTTP %d", rawURL, resp.StatusCode)
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxCatalogResponseBytes+1))
	if err != nil {
		return nil, "", false, fmt.Errorf("read %s: %w", rawURL, err)
	}
	if int64(len(data)) > maxCatalogResponseBytes {
		return nil, "", false, fmt.Errorf("GET %s: response exceeded %d bytes", rawURL, maxCatalogResponseBytes)
	}
	return data, respETag, false, nil
}

func validateCatalogURL(rawURL string) error {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Host == "" {
		return fmt.Errorf("invalid URL %q", rawURL)
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		return nil
	case "http":
		host := strings.ToLower(u.Hostname())
		if host == "127.0.0.1" || host == "localhost" || host == "::1" {
			return nil
		}
		return fmt.Errorf("insecure HTTP URL rejected: %s", rawURL)
	default:
		return fmt.Errorf("unsupported URL scheme %q in %s", u.Scheme, rawURL)
	}
}

func noDowngradeHTTPClient(hc *http.Client) *http.Client {
	if hc.CheckRedirect != nil {
		return hc
	}
	clone := *hc
	clone.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		if len(via) > 0 && strings.EqualFold(via[len(via)-1].URL.Scheme, "https") && !strings.EqualFold(req.URL.Scheme, "https") {
			return fmt.Errorf("refusing HTTPS downgrade redirect to %s", req.URL)
		}
		if len(via) > 0 && !strings.EqualFold(via[0].URL.Host, req.URL.Host) {
			req.Header.Del("Authorization")
		}
		return validateCatalogURL(req.URL.String())
	}
	return &clone
}
