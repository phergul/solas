package catalog

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"sync"
	"time"

	"github.com/phergul/solas/internal/safeio"
)

const (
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
	base, err := safeio.XDGCacheHome()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "solas", "catalog.json"), nil
}

// NewClient constructs a catalog Client backed by cachePath.
func NewClient(cachePath string) *Client {
	return &Client{
		CachePath:             filepath.Clean(cachePath),
		HTTPClient:            &http.Client{Timeout: 20 * time.Second},
		UserAgent:             safeio.UserAgent,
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
	var idx Index
	exists, err := safeio.ReadJSON(c.CachePath, &idx)
	if err != nil {
		return Index{}, fmt.Errorf("load catalog %s: %w", c.CachePath, err)
	}
	if !exists {
		return Index{}, nil
	}
	return idx, nil
}

// Save writes idx atomically to c.CachePath.
func (c *Client) Save(idx Index) error {
	if err := safeio.WriteJSONAtomic(c.CachePath, idx, 0o644); err != nil {
		return fmt.Errorf("commit catalog: %w", err)
	}
	return nil
}

func (c *Client) freshnessTTL() time.Duration {
	if c.FreshnessTTL > 0 {
		return c.FreshnessTTL
	}
	return defaultFreshnessTTL
}

// loadOrRefreshSources returns a fresh cached Index when hasData(idx) is true and staleMask(idx, now, ttl) == 0;
// otherwise it refreshes the stale sources and falls back to the cached Index when offline.
func (c *Client) loadOrRefreshSources(
	ctx context.Context,
	hasData func(Index) bool,
	staleMask func(Index, time.Time, time.Duration) SourceMask,
) (Index, error) {
	idx, loadErr := c.Load()
	need := staleMask(idx, time.Now().UTC(), c.freshnessTTL())
	if hasData(idx) && need == 0 {
		return idx, nil
	}

	refreshed, refreshErr := c.RefreshSources(ctx, need)
	if hasData(refreshed) {
		return refreshed, nil
	}
	if hasData(idx) {
		return idx, nil
	}
	if refreshErr != nil {
		return idx, refreshErr
	}
	return idx, loadErr
}

func appendUniqueIdx(dst map[string][]int, key string, idxVal int) {
	if key == "" {
		return
	}
	cur := dst[key]
	if len(cur) > 0 && cur[len(cur)-1] == idxVal {
		return
	}
	dst[key] = append(cur, idxVal)
}
