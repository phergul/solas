package catalog

import (
	"cmp"
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
)

// RenoDXAsset represents an .addon64 or .addon32 binary asset from the RenoDX snapshot release.
type RenoDXAsset struct {
	Name        string    `json:"name"`
	DownloadURL string    `json:"download_url"`
	SHA256      string    `json:"sha256,omitempty"`
	Size        int64     `json:"size,omitempty"`
	UpdatedAt   time.Time `json:"updated_at,omitzero"`
}

// RenoDXMod represents a game mod entry parsed from RenoDX Mods.md.
type RenoDXMod struct {
	GameName   string `json:"game_name"`
	Addon64    string `json:"addon64,omitempty"`
	Addon64URL string `json:"addon64_url,omitempty"`
	Addon32    string `json:"addon32,omitempty"`
	Addon32URL string `json:"addon32_url,omitempty"`
	Maintainer string `json:"maintainer,omitempty"`
	Status     string `json:"status,omitempty"`
	Notes      string `json:"notes,omitempty"`
	SteamAppID string `json:"steam_app_id,omitempty"`
	Generic    bool   `json:"generic,omitempty"`
}

// RenoDXMatch holds the resolved RenoDX addon match for an installed Steam game.
type RenoDXMatch struct {
	GameName    string `json:"game_name,omitempty"`
	AddonName   string `json:"addon_name"`
	DownloadURL string `json:"download_url,omitempty"`
	SHA256      string `json:"sha256,omitempty"`
	Arch        string `json:"arch,omitempty"`
	Status      string `json:"status,omitempty"`
	Maintainer  string `json:"maintainer,omitempty"`
	Notes       string `json:"notes,omitempty"`
	Generic     bool   `json:"generic,omitempty"`
	MatchKind   string `json:"match_kind,omitempty"`
}

// EngineLabel returns the display name of a generic RenoDX fallback match, defaulting to "Engine".
func (m RenoDXMatch) EngineLabel() string {
	if s := strings.TrimSpace(m.GameName); s != "" {
		return s
	}
	return "Engine"
}

// RenoDXOption describes a selectable .addon64/.addon32 entry from the cached catalog.
type RenoDXOption struct {
	AddonName   string
	GameName    string
	DownloadURL string
	SHA256      string
	Arch        string
	Status      string
	Generic     bool
}

// HasRenoDXData reports whether the index contains any cached RenoDX mods or snapshot assets.
func (idx Index) HasRenoDXData() bool {
	return len(idx.RenoDX) > 0 || len(idx.RenoDXAssets) > 0
}

// ResolveRenoDXAddon looks up download metadata for an exact .addon64/.addon32 filename
// across snapshot release assets and Mods.md entries.
func (idx Index) ResolveRenoDXAddon(addonName string) (RenoDXAsset, bool) {
	want := strings.TrimSpace(addonName)
	if !isAddonFilename(want) {
		return RenoDXAsset{}, false
	}

	var snapshotAsset *RenoDXAsset
	for i := range idx.RenoDXAssets {
		if strings.EqualFold(idx.RenoDXAssets[i].Name, want) {
			snapshotAsset = new(idx.RenoDXAssets[i])
			break
		}
	}

	for _, mod := range idx.RenoDX {
		if strings.EqualFold(mod.Addon64, want) && mod.Addon64URL != "" {
			asset := RenoDXAsset{
				Name:        mod.Addon64,
				DownloadURL: mod.Addon64URL,
			}
			if snapshotAsset != nil && strings.EqualFold(snapshotAsset.DownloadURL, mod.Addon64URL) {
				asset.SHA256 = snapshotAsset.SHA256
				asset.Size = snapshotAsset.Size
				asset.UpdatedAt = snapshotAsset.UpdatedAt
			}
			return asset, true
		}
		if strings.EqualFold(mod.Addon32, want) && mod.Addon32URL != "" {
			asset := RenoDXAsset{
				Name:        mod.Addon32,
				DownloadURL: mod.Addon32URL,
			}
			if snapshotAsset != nil && strings.EqualFold(snapshotAsset.DownloadURL, mod.Addon32URL) {
				asset.SHA256 = snapshotAsset.SHA256
				asset.Size = snapshotAsset.Size
				asset.UpdatedAt = snapshotAsset.UpdatedAt
			}
			return asset, true
		}
	}

	if snapshotAsset != nil {
		return *snapshotAsset, true
	}
	return RenoDXAsset{}, false
}

// LoadOrRefreshRenoDX returns a fresh cached Index containing RenoDX data, refreshes
// only stale or missing RenoDX sources from upstream, and falls back to the cached Index when offline.
func (c *Client) LoadOrRefreshRenoDX(ctx context.Context) (Index, error) {
	return c.loadOrRefreshSources(ctx, Index.HasRenoDXData, func(idx Index, now time.Time, ttl time.Duration) SourceMask {
		var need SourceMask
		if !idx.HasRenoDXData() || !idx.IsSourceFresh(sourceRenoDXMods, now, ttl) {
			need |= SourceRenoDXMods
		}
		if !idx.HasRenoDXData() || !idx.IsSourceFresh(sourceRenoDXAssets, now, ttl) {
			need |= SourceRenoDXAssets
		}
		return need
	})
}

func (c *Client) fetchRenoDXModsConditional(ctx context.Context, etag string) ([]RenoDXMod, string, bool, error) {
	u := c.RenoDXModsURL
	if u == "" {
		u = defaultRenoDXModsURL
	}
	md, newETag, notModified, err := c.getTextConditional(ctx, u, etag)
	if err != nil || notModified {
		return nil, newETag, notModified, err
	}
	return ParseRenoDXModsMarkdown(md), newETag, false, nil
}

func (c *Client) fetchRenoDXSnapshotAssetsConditional(ctx context.Context, etag string) ([]RenoDXAsset, string, bool, error) {
	u := c.RenoDXSnapshotURL
	if u == "" {
		u = defaultRenoDXSnapshotURL
	}
	body, newETag, notModified, err := c.doGetConditional(ctx, u, "application/vnd.github+json", etag)
	if err != nil || notModified {
		return nil, newETag, notModified, err
	}
	assets, err := ParseRenoDXSnapshotJSON(body)
	if err != nil {
		return nil, "", false, err
	}
	return assets, newETag, false, nil
}

// ParseRenoDXSnapshotJSON parses a GitHub release JSON payload for RenoDX snapshot
// releases and returns sorted .addon64/.addon32 assets.
func ParseRenoDXSnapshotJSON(raw []byte) ([]RenoDXAsset, error) {
	var release struct {
		TagName string `json:"tag_name"`
		Assets  []struct {
			Name               string    `json:"name"`
			BrowserDownloadURL string    `json:"browser_download_url"`
			Size               int64     `json:"size"`
			UpdatedAt          time.Time `json:"updated_at"`
			Digest             string    `json:"digest"`
		} `json:"assets"`
	}
	if err := json.Unmarshal(raw, &release); err != nil {
		return nil, fmt.Errorf("decode renodx snapshot json: %w", err)
	}

	seen := make(map[string]struct{}, len(release.Assets))
	var out []RenoDXAsset
	for _, a := range release.Assets {
		name := strings.TrimSpace(a.Name)
		dlURL := strings.TrimSpace(a.BrowserDownloadURL)
		if !isAddonFilename(name) || dlURL == "" {
			continue
		}
		key := strings.ToLower(name)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}

		out = append(out, RenoDXAsset{
			Name:        name,
			DownloadURL: dlURL,
			SHA256:      parseGitHubSHA256Digest(a.Digest),
			Size:        a.Size,
			UpdatedAt:   a.UpdatedAt,
		})
	}

	slices.SortFunc(out, func(a, b RenoDXAsset) int {
		return cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return out, nil
}

func isAddonFilename(name string) bool {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" || strings.ContainsAny(trimmed, `/\*?`) {
		return false
	}
	lower := strings.ToLower(trimmed)
	return (strings.HasSuffix(lower, ".addon64") && len(lower) > len(".addon64")) ||
		(strings.HasSuffix(lower, ".addon32") && len(lower) > len(".addon32"))
}

func parseGitHubSHA256Digest(digest string) string {
	s := strings.ToLower(strings.TrimSpace(digest))
	hexDigest, ok := strings.CutPrefix(s, "sha256:")
	if !ok || len(hexDigest) != 64 {
		return ""
	}
	if _, err := hex.DecodeString(hexDigest); err != nil {
		return ""
	}
	return hexDigest
}
