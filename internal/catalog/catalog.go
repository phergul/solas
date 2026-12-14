package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/phergul/solas/internal/config"
)

const (
	defaultUserAgent             = "Solas/0.1"
	defaultReShadeTagsURL        = "https://api.github.com/repos/crosire/reshade/tags?per_page=30"
	defaultOptiScalerReleasesURL = "https://api.github.com/repos/optiscaler/OptiScaler/releases?per_page=30"
	defaultRenoDXModsURL         = "https://raw.githubusercontent.com/wiki/clshortfuse/renodx/Mods.md"
	defaultRenoDXSnapshotURL     = "https://api.github.com/repos/clshortfuse/renodx/releases/tags/snapshot"
	defaultShaderPacksURL        = "https://raw.githubusercontent.com/crosire/reshade-shaders/list/EffectPackages.ini"
	defaultFreshnessTTL          = 24 * time.Hour
	maxCatalogResponseBytes      = 8 << 20 // 8 MiB
)

// ErrNoVersionAvailable indicates no version could be resolved from remote catalog or local cache.
var ErrNoVersionAvailable = errors.New("no release version available")

// Release represents a discoverable upstream release for a graphics mod.
type Release struct {
	Version     string    `json:"version"`
	PublishedAt time.Time `json:"published_at,omitzero"`
	Prerelease  bool      `json:"prerelease,omitempty"`
	AssetURL    string    `json:"asset_url,omitempty"`
	SHA256      string    `json:"sha256,omitempty"`
}

// Index holds cached upstream release, RenoDX mod, and ReShade shader pack metadata in ~/.cache/solas/catalog.json.
type Index struct {
	UpdatedAt    time.Time     `json:"updated_at,omitzero"`
	ReShade      []Release     `json:"reshade,omitempty"`
	OptiScaler   []Release     `json:"optiscaler,omitempty"`
	RenoDX       []RenoDXMod   `json:"renodx,omitempty"`
	RenoDXAssets []RenoDXAsset `json:"renodx_assets,omitempty"`
	ShaderPacks  []ShaderPack  `json:"shader_packs,omitempty"`
}

// IsFresh reports whether the index was refreshed within ttl.
func (idx Index) IsFresh(now time.Time, ttl time.Duration) bool {
	if idx.UpdatedAt.IsZero() {
		return false
	}
	return now.Sub(idx.UpdatedAt) < ttl
}

// Client fetches and caches upstream release lists, RenoDX mod metadata, and ReShade shader packs.
type Client struct {
	CachePath             string
	HTTPClient            *http.Client
	UserAgent             string
	ReShadeTagsURL        string
	OptiScalerReleasesURL string
	RenoDXModsURL         string
	RenoDXSnapshotURL     string
	ShaderPacksURL        string
	FreshnessTTL          time.Duration

	mu sync.Mutex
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
		RenoDXModsURL:         defaultRenoDXModsURL,
		RenoDXSnapshotURL:     defaultRenoDXSnapshotURL,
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
	next := Index{
		UpdatedAt:    time.Now().UTC(),
		ReShade:      prev.ReShade,
		OptiScaler:   prev.OptiScaler,
		RenoDX:       prev.RenoDX,
		RenoDXAssets: prev.RenoDXAssets,
		ShaderPacks:  prev.ShaderPacks,
	}

	var (
		rs         []Release
		rsErr      error
		opti       []Release
		optiErr    error
		mods       []RenoDXMod
		modsErr    error
		assets     []RenoDXAsset
		assetsErr  error
		shaders    []ShaderPack
		shadersErr error
		wg         sync.WaitGroup
	)

	wg.Go(func() { rs, rsErr = c.fetchReShadeReleases(ctx) })
	wg.Go(func() { opti, optiErr = c.fetchOptiScalerReleases(ctx) })
	wg.Go(func() { mods, modsErr = c.fetchRenoDXMods(ctx) })
	wg.Go(func() { assets, assetsErr = c.fetchRenoDXSnapshotAssets(ctx) })
	wg.Go(func() { shaders, shadersErr = c.fetchShaderPacks(ctx) })
	wg.Wait()

	var errs []error
	if rsErr != nil {
		errs = append(errs, fmt.Errorf("reshade releases: %w", rsErr))
	} else if len(rs) > 0 {
		next.ReShade = rs
	}

	if optiErr != nil {
		errs = append(errs, fmt.Errorf("optiscaler releases: %w", optiErr))
	} else if len(opti) > 0 {
		next.OptiScaler = opti
	}

	if modsErr != nil {
		errs = append(errs, fmt.Errorf("renodx mods index: %w", modsErr))
	} else if len(mods) > 0 {
		next.RenoDX = mods
	}

	if assetsErr != nil {
		errs = append(errs, fmt.Errorf("renodx snapshot assets: %w", assetsErr))
	} else if len(assets) > 0 {
		next.RenoDXAssets = assets
	}

	if shadersErr != nil {
		errs = append(errs, fmt.Errorf("reshade shader packs: %w", shadersErr))
	} else if len(shaders) > 0 {
		next.ShaderPacks = shaders
	}

	if len(errs) == 5 {
		return prev, errors.Join(errs...)
	}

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
	body, err := c.doGet(ctx, url, "application/vnd.github+json")
	if err != nil {
		return err
	}
	if err := json.Unmarshal(body, dst); err != nil {
		return fmt.Errorf("decode %s: %w", url, err)
	}
	return nil
}

func (c *Client) getText(ctx context.Context, url string) (string, error) {
	body, err := c.doGet(ctx, url, "text/plain, text/markdown;q=0.9, */*;q=0.8")
	if err != nil {
		return "", err
	}
	return string(body), nil
}

var defaultCatalogHTTPClient = &http.Client{Timeout: 20 * time.Second}

func (c *Client) doGet(ctx context.Context, rawURL, accept string) ([]byte, error) {
	if err := validateCatalogURL(rawURL); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, fmt.Errorf("build request %s: %w", rawURL, err)
	}
	ua := c.UserAgent
	if ua == "" {
		ua = defaultUserAgent
	}
	req.Header.Set("User-Agent", ua)
	if accept != "" {
		req.Header.Set("Accept", accept)
	}

	hc := c.HTTPClient
	if hc == nil {
		hc = defaultCatalogHTTPClient
	}
	hc = noDowngradeHTTPClient(hc)
	resp, err := hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("GET %s: %w", rawURL, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: HTTP %d", rawURL, resp.StatusCode)
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxCatalogResponseBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", rawURL, err)
	}
	if int64(len(data)) > maxCatalogResponseBytes {
		return nil, fmt.Errorf("GET %s: response exceeded %d bytes", rawURL, maxCatalogResponseBytes)
	}
	return data, nil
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
		return validateCatalogURL(req.URL.String())
	}
	return &clone
}
