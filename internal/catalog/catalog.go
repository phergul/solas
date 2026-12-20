package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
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

// SourceMask selects one or more upstream catalog sources for targeted refreshes.
type SourceMask uint32

const (
	SourceReShade SourceMask = 1 << iota
	SourceOptiScaler
	SourceSpecialK
	SourceRenoDXMods
	SourceRenoDXAssets
	SourceLuma
	SourceShaderPacks

	SourceRenoDX = SourceRenoDXMods | SourceRenoDXAssets
	SourceAll    = SourceReShade | SourceOptiScaler | SourceSpecialK | SourceRenoDXMods | SourceRenoDXAssets | SourceLuma | SourceShaderPacks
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

// Refresh queries all upstream GitHub APIs, the RenoDX wiki index, and EffectPackages.ini
// concurrently and updates catalog.json.
func (c *Client) Refresh(ctx context.Context) (Index, error) {
	return c.RefreshSources(ctx, SourceAll)
}

// RefreshSources queries only the selected upstream catalog sources concurrently and merges
// their results into catalog.json, preserving unselected sources, data, timestamps, and ETags.
func (c *Client) RefreshSources(ctx context.Context, sources SourceMask) (Index, error) {
	sources &= SourceAll
	if sources == 0 {
		return c.Load()
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	lockPath := c.CachePath + ".lock"
	unlock, lockErr := config.AcquireFileLock(lockPath)
	if lockErr == nil {
		defer unlock()
	} else {
		slog.Warn("failed to acquire catalog lock; continuing unlocked", "path", lockPath, "err", lockErr)
	}

	prev, _ := c.Load()
	now := time.Now().UTC()
	nextSources := maps.Clone(prev.Sources)
	if nextSources == nil {
		nextSources = make(map[string]SourceState, 7)
		if !prev.UpdatedAt.IsZero() {
			legacyState := SourceState{UpdatedAt: prev.UpdatedAt}
			if len(prev.ReShade) > 0 {
				nextSources[sourceReShade] = legacyState
			}
			if len(prev.OptiScaler) > 0 {
				nextSources[sourceOptiScaler] = legacyState
			}
			if len(prev.SpecialK) > 0 {
				nextSources[sourceSpecialK] = legacyState
			}
			if len(prev.RenoDX) > 0 {
				nextSources[sourceRenoDXMods] = legacyState
			}
			if len(prev.RenoDXAssets) > 0 {
				nextSources[sourceRenoDXAssets] = legacyState
			}
			if len(prev.Luma) > 0 {
				nextSources[sourceLuma] = legacyState
			}
			if len(prev.ShaderPacks) > 0 {
				nextSources[sourceShaderPacks] = legacyState
			}
		}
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

	type sourceTask struct {
		mask  SourceMask
		key   string
		label string
		run   func() (etag string, notMod bool, hasNewData bool, apply func(), err error)
	}

	allTasks := []sourceTask{
		{
			mask:  SourceReShade,
			key:   sourceReShade,
			label: "reshade releases",
			run: func() (string, bool, bool, func(), error) {
				items, etag, notMod, err := c.fetchReShadeReleasesConditional(ctx, etagFor(sourceReShade, len(prev.ReShade) > 0))
				return etag, notMod, len(items) > 0, func() { next.ReShade = items }, err
			},
		},
		{
			mask:  SourceOptiScaler,
			key:   sourceOptiScaler,
			label: "optiscaler releases",
			run: func() (string, bool, bool, func(), error) {
				items, etag, notMod, err := c.fetchOptiScalerReleasesConditional(ctx, etagFor(sourceOptiScaler, len(prev.OptiScaler) > 0))
				return etag, notMod, len(items) > 0, func() { next.OptiScaler = items }, err
			},
		},
		{
			mask:  SourceSpecialK,
			key:   sourceSpecialK,
			label: "specialk releases",
			run: func() (string, bool, bool, func(), error) {
				items, etag, notMod, err := c.fetchSpecialKReleasesConditional(ctx, etagFor(sourceSpecialK, len(prev.SpecialK) > 0))
				return etag, notMod, len(items) > 0, func() { next.SpecialK = items }, err
			},
		},
		{
			mask:  SourceRenoDXMods,
			key:   sourceRenoDXMods,
			label: "renodx mods index",
			run: func() (string, bool, bool, func(), error) {
				items, etag, notMod, err := c.fetchRenoDXModsConditional(ctx, etagFor(sourceRenoDXMods, len(prev.RenoDX) > 0))
				return etag, notMod, len(items) > 0, func() { next.RenoDX = items }, err
			},
		},
		{
			mask:  SourceRenoDXAssets,
			key:   sourceRenoDXAssets,
			label: "renodx snapshot assets",
			run: func() (string, bool, bool, func(), error) {
				items, etag, notMod, err := c.fetchRenoDXSnapshotAssetsConditional(ctx, etagFor(sourceRenoDXAssets, len(prev.RenoDXAssets) > 0))
				return etag, notMod, len(items) > 0, func() { next.RenoDXAssets = items }, err
			},
		},
		{
			mask:  SourceLuma,
			key:   sourceLuma,
			label: "luma releases",
			run: func() (string, bool, bool, func(), error) {
				items, etag, notMod, err := c.fetchLumaAssetsConditional(ctx, etagFor(sourceLuma, len(prev.Luma) > 0))
				return etag, notMod, len(items) > 0, func() { next.Luma = items }, err
			},
		},
		{
			mask:  SourceShaderPacks,
			key:   sourceShaderPacks,
			label: "reshade shader packs",
			run: func() (string, bool, bool, func(), error) {
				items, etag, notMod, err := c.fetchShaderPacksConditional(ctx, etagFor(sourceShaderPacks, len(prev.ShaderPacks) > 0))
				return etag, notMod, len(items) > 0, func() { next.ShaderPacks = items }, err
			},
		},
	}

	tasks := make([]sourceTask, 0, len(allTasks))
	for _, task := range allTasks {
		if sources&task.mask != 0 {
			tasks = append(tasks, task)
		}
	}

	type sourceResult struct {
		key        string
		label      string
		etag       string
		notMod     bool
		hasNewData bool
		apply      func()
		err        error
	}
	results := make([]sourceResult, len(tasks))
	if len(tasks) == 1 {
		task := tasks[0]
		etag, notMod, hasNewData, applyFn, err := task.run()
		results[0] = sourceResult{
			key:        task.key,
			label:      task.label,
			etag:       etag,
			notMod:     notMod,
			hasNewData: hasNewData,
			apply:      applyFn,
			err:        err,
		}
	} else {
		var wg sync.WaitGroup
		for i, task := range tasks {
			wg.Go(func() {
				etag, notMod, hasNewData, applyFn, err := task.run()
				results[i] = sourceResult{
					key:        task.key,
					label:      task.label,
					etag:       etag,
					notMod:     notMod,
					hasNewData: hasNewData,
					apply:      applyFn,
					err:        err,
				}
			})
		}
		wg.Wait()
	}

	var errs []error
	for _, r := range results {
		if r.err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", r.label, r.err))
			continue
		}
		if r.notMod {
			next.Sources[r.key] = SourceState{UpdatedAt: now, ETag: r.etag}
			continue
		}
		if r.hasNewData {
			r.apply()
			next.Sources[r.key] = SourceState{UpdatedAt: now, ETag: r.etag}
		}
	}

	if len(errs) == len(tasks) {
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
	if err != nil {
		return fmt.Errorf("invalid URL %q", rawURL)
	}
	return validateParsedCatalogURL(u, rawURL)
}

func validateParsedCatalogURL(u *url.URL, rawURL string) error {
	if u == nil || u.Host == "" {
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
	origCheckRedirect := hc.CheckRedirect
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
		if err := validateParsedCatalogURL(req.URL, req.URL.String()); err != nil {
			return err
		}
		if origCheckRedirect != nil {
			return origCheckRedirect(req, via)
		}
		return nil
	}
	return &clone
}
