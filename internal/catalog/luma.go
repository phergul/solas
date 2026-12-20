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

// LoadOrRefreshLuma returns a fresh cached Index containing Luma data, refreshes only the Luma
// source from upstream when stale or missing, and falls back to the cached Index when offline.
func (c *Client) LoadOrRefreshLuma(ctx context.Context) (Index, error) {
	return c.loadOrRefreshSources(ctx, Index.HasLumaData, func(idx Index, now time.Time, ttl time.Duration) SourceMask {
		if idx.HasLumaData() && idx.IsSourceFresh(sourceLuma, now, ttl) {
			return 0
		}
		return SourceLuma
	})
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
