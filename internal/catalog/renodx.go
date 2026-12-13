package catalog

import (
	"cmp"
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"path"
	"regexp"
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

var (
	reMarkdownLink = regexp.MustCompile(`\[([^\]]*)\]\(([^)\s]+)(?:\s+"[^"]*")?\)`)
	reBareURL      = regexp.MustCompile(`https?://[^\s<>)"'` + "`" + `|]+`)
	reAddonFile    = regexp.MustCompile(`(?i)\b([a-z0-9][a-z0-9._-]*\.addon(?:64|32))\b`)
	reSteamAppURL  = regexp.MustCompile(`(?i)(?:store\.steampowered\.com|steamdb\.info)/app/(\d+)`)
	reHTMLBreak      = regexp.MustCompile(`(?i)<br\s*/?>`)
	reHTMLTag        = regexp.MustCompile(`<[^>]+>`)
	reEmojiShortcode = regexp.MustCompile(`:[a-zA-Z0-9_+-]+:`)
)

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
			a := idx.RenoDXAssets[i]
			snapshotAsset = &a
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

func (c *Client) fetchRenoDXMods(ctx context.Context) ([]RenoDXMod, error) {
	u := c.RenoDXModsURL
	if u == "" {
		u = defaultRenoDXModsURL
	}
	md, err := c.getText(ctx, u)
	if err != nil {
		return nil, err
	}
	return ParseRenoDXModsMarkdown(md), nil
}

func (c *Client) fetchRenoDXSnapshotAssets(ctx context.Context) ([]RenoDXAsset, error) {
	u := c.RenoDXSnapshotURL
	if u == "" {
		u = defaultRenoDXSnapshotURL
	}
	body, err := c.doGet(ctx, u, "application/vnd.github+json")
	if err != nil {
		return nil, err
	}
	return ParseRenoDXSnapshotJSON(body)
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

type modsTableColumns struct {
	name       int
	maintainer int
	status     int
	notes      int
}

// ParseRenoDXModsMarkdown extracts game mod entries and .addon64/.addon32 links
// from the clshortfuse/renodx wiki Mods.md document.
func ParseRenoDXModsMarkdown(markdown string) []RenoDXMod {
	lines := strings.Split(strings.ReplaceAll(markdown, "\r\n", "\n"), "\n")

	var (
		out              []RenoDXMod
		byKey            = make(map[string]int)
		inGenericSection bool
		inTable          bool
		cols             modsTableColumns
	)

	addMod := func(m RenoDXMod) {
		if m.GameName == "" || (m.Addon64 == "" && m.Addon32 == "") {
			return
		}
		key := normalizeStrictTitle(m.GameName)
		if key == "" {
			return
		}
		if idx, exists := byKey[key]; exists {
			existing := &out[idx]
			if existing.Addon64 == "" && m.Addon64 != "" {
				existing.Addon64 = m.Addon64
				existing.Addon64URL = m.Addon64URL
			} else if existing.Addon64URL == "" && m.Addon64URL != "" && strings.EqualFold(existing.Addon64, m.Addon64) {
				existing.Addon64URL = m.Addon64URL
			}
			if existing.Addon32 == "" && m.Addon32 != "" {
				existing.Addon32 = m.Addon32
				existing.Addon32URL = m.Addon32URL
			} else if existing.Addon32URL == "" && m.Addon32URL != "" && strings.EqualFold(existing.Addon32, m.Addon32) {
				existing.Addon32URL = m.Addon32URL
			}
			if existing.SteamAppID == "" {
				existing.SteamAppID = m.SteamAppID
			}
			if existing.Maintainer == "" {
				existing.Maintainer = m.Maintainer
			}
			if existing.Status == "" {
				existing.Status = m.Status
			}
			if existing.Notes == "" {
				existing.Notes = m.Notes
			}
			return
		}
		byKey[key] = len(out)
		out = append(out, m)
	}

	for i := 0; i < len(lines); i++ {
		trimmed := strings.TrimSpace(lines[i])
		if trimmed == "" {
			inTable = false
			continue
		}

		if strings.HasPrefix(trimmed, "#") {
			inTable = false
			heading := strings.ToLower(strings.TrimSpace(strings.TrimLeft(trimmed, "#")))
			inGenericSection = strings.Contains(heading, "generic") || strings.Contains(heading, "universal")
			continue
		}

		// Detect Markdown table header + separator pair.
		if !inTable && strings.Contains(trimmed, "|") && i+1 < len(lines) {
			nextTrimmed := strings.TrimSpace(lines[i+1])
			if isMarkdownTableSeparator(nextTrimmed) {
				headerCells := splitMarkdownTableRow(trimmed)
				cols = detectModsTableColumns(headerCells)
				inTable = true
				i++ // skip separator line
				continue
			}
		}

		if inTable {
			if !strings.Contains(trimmed, "|") {
				inTable = false
			} else {
				if isMarkdownTableSeparator(trimmed) {
					continue
				}
				cells := splitMarkdownTableRow(trimmed)
				if mod, ok := parseModsTableRow(cells, cols, inGenericSection); ok {
					addMod(mod)
				}
				continue
			}
		}

		// Fallback for bullet-list entries containing an explicit .addon64/.addon32 link.
		if (strings.HasPrefix(trimmed, "- ") || strings.HasPrefix(trimmed, "* ")) &&
			(strings.Contains(strings.ToLower(trimmed), ".addon64") || strings.Contains(strings.ToLower(trimmed), ".addon32")) {
			if mod, ok := parseModsBulletLine(trimmed[2:], inGenericSection); ok {
				addMod(mod)
			}
		}
	}

	return out
}

func detectModsTableColumns(headers []string) modsTableColumns {
	cols := modsTableColumns{
		name:       0,
		maintainer: -1,
		status:     -1,
		notes:      -1,
	}
	foundName := false
	for i, h := range headers {
		lh := strings.ToLower(cleanMarkdownText(h))
		switch {
		case !foundName && (strings.Contains(lh, "game") || strings.Contains(lh, "name") || strings.Contains(lh, "title")):
			cols.name = i
			foundName = true
		case cols.maintainer < 0 && (strings.Contains(lh, "maintainer") || strings.Contains(lh, "author") || strings.Contains(lh, "developer") || strings.Contains(lh, "creator")):
			cols.maintainer = i
		case cols.status < 0 && (strings.Contains(lh, "status") || strings.Contains(lh, "state")):
			cols.status = i
		case cols.notes < 0 && (strings.Contains(lh, "note") || strings.Contains(lh, "comment") || strings.Contains(lh, "detail") || strings.Contains(lh, "info")):
			cols.notes = i
		}
	}
	return cols
}

func parseModsTableRow(cells []string, cols modsTableColumns, inGenericSection bool) (RenoDXMod, bool) {
	if len(cells) == 0 || cols.name < 0 || cols.name >= len(cells) {
		return RenoDXMod{}, false
	}

	rawName := cells[cols.name]
	name := cleanMarkdownText(rawName)
	if name == "" || strings.EqualFold(name, "game") || strings.EqualFold(name, "name") || strings.EqualFold(name, "title") {
		return RenoDXMod{}, false
	}

	mod := RenoDXMod{
		GameName: name,
	}

	if cols.maintainer >= 0 && cols.maintainer < len(cells) {
		mod.Maintainer = cleanMarkdownText(cells[cols.maintainer])
	}
	if cols.status >= 0 && cols.status < len(cells) {
		mod.Status = NormalizeRenoDXStatus(cells[cols.status])
	}
	if cols.notes >= 0 && cols.notes < len(cells) {
		mod.Notes = cleanMarkdownText(cells[cols.notes])
	}

	rowText := strings.Join(cells, " ")
	extractRowLinksAndAddons(rowText, &mod)
	if mod.Addon64 == "" && mod.Addon32 == "" {
		return RenoDXMod{}, false
	}

	mod.Generic = isGenericModRow(mod.GameName, mod.Addon64, mod.Addon32, inGenericSection)

	return mod, true
}

func parseModsBulletLine(line string, inGenericSection bool) (RenoDXMod, bool) {
	mod := RenoDXMod{}
	extractRowLinksAndAddons(line, &mod)
	if mod.Addon64 == "" && mod.Addon32 == "" {
		return RenoDXMod{}, false
	}

	// Derive title from prefix before the first download link or separator.
	candidate := line
	if idx := strings.Index(candidate, " - "); idx > 0 {
		candidate = candidate[:idx]
	} else if idx := strings.Index(candidate, ": "); idx > 0 {
		candidate = candidate[:idx]
	}
	name := cleanMarkdownText(candidate)
	if name == "" || isAddonFilename(name) {
		return RenoDXMod{}, false
	}
	mod.GameName = name
	mod.Generic = isGenericModRow(mod.GameName, mod.Addon64, mod.Addon32, inGenericSection)
	return mod, true
}

func extractRowLinksAndAddons(text string, mod *RenoDXMod) {
	considerURL := func(rawURL string) {
		cleanURL := strings.TrimRight(strings.TrimSpace(rawURL), ".,;)")
		if cleanURL == "" {
			return
		}
		if mod.SteamAppID == "" {
			if m := reSteamAppURL.FindStringSubmatch(cleanURL); len(m) == 2 {
				mod.SteamAppID = m[1]
			}
		}

		addonName := extractAddonNameFromURL(cleanURL)
		if addonName == "" {
			return
		}
		lower := strings.ToLower(addonName)
		if strings.HasSuffix(lower, ".addon64") {
			if mod.Addon64 == "" || mod.Addon64URL == "" {
				mod.Addon64 = addonName
				mod.Addon64URL = cleanURL
			}
		} else if strings.HasSuffix(lower, ".addon32") {
			if mod.Addon32 == "" || mod.Addon32URL == "" {
				mod.Addon32 = addonName
				mod.Addon32URL = cleanURL
			}
		}
	}

	for _, m := range reMarkdownLink.FindAllStringSubmatch(text, -1) {
		if len(m) >= 3 {
			considerURL(m[2])
		}
	}
	for _, u := range reBareURL.FindAllString(text, -1) {
		considerURL(u)
	}

	// Also pick up inline addon filenames (e.g. `renodx-cp2077.addon64`) that lack a direct URL.
	for _, m := range reAddonFile.FindAllStringSubmatch(text, -1) {
		if len(m) < 2 {
			continue
		}
		name := m[1]
		lower := strings.ToLower(name)
		if strings.HasSuffix(lower, ".addon64") && mod.Addon64 == "" {
			mod.Addon64 = name
		} else if strings.HasSuffix(lower, ".addon32") && mod.Addon32 == "" {
			mod.Addon32 = name
		}
	}
}

func extractAddonNameFromURL(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	base := path.Base(u.Path)
	if unescaped, err := url.PathUnescape(base); err == nil {
		base = unescaped
	}
	if !isAddonFilename(base) {
		return ""
	}
	return base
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

func isMarkdownTableSeparator(line string) bool {
	if !strings.Contains(line, "-") {
		return false
	}
	cells := splitMarkdownTableRow(line)
	if len(cells) == 0 {
		return false
	}
	for _, cell := range cells {
		c := strings.TrimSpace(cell)
		if c == "" {
			return false
		}
		dashes := 0
		for _, r := range c {
			switch r {
			case '-':
				dashes++
			case ':', ' ':
			default:
				return false
			}
		}
		if dashes == 0 {
			return false
		}
	}
	return true
}

func splitMarkdownTableRow(line string) []string {
	s := strings.TrimSpace(line)
	s = strings.TrimPrefix(s, "|")
	s = strings.TrimSuffix(s, "|")

	var (
		cells []string
		cur   strings.Builder
	)
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) && s[i+1] == '|' {
			cur.WriteByte('|')
			i++
			continue
		}
		if s[i] == '|' {
			cells = append(cells, strings.TrimSpace(cur.String()))
			cur.Reset()
			continue
		}
		cur.WriteByte(s[i])
	}
	cells = append(cells, strings.TrimSpace(cur.String()))
	return cells
}

var markdownFormatReplacer = strings.NewReplacer(
	"**", "",
	"__", "",
	"~~", "",
	"`", "",
	"*", "",
)

func cleanMarkdownText(raw string) string {
	s := raw
	if strings.ContainsRune(s, '<') {
		s = reHTMLBreak.ReplaceAllString(s, " ")
	}
	if strings.ContainsRune(s, '[') {
		s = reMarkdownLink.ReplaceAllString(s, "$1")
	}
	if strings.ContainsRune(s, '<') {
		s = reHTMLTag.ReplaceAllString(s, "")
	}
	s = markdownFormatReplacer.Replace(s)
	return strings.Join(strings.Fields(s), " ")
}

// NormalizeRenoDXStatus cleans markdown formatting and GitHub emoji shortcodes
// (such as ":white_check_mark:") from a RenoDX wiki status cell into plain text.
func NormalizeRenoDXStatus(raw string) string {
	cleaned := cleanMarkdownText(raw)
	if cleaned == "" {
		return ""
	}
	if !strings.Contains(cleaned, ":") {
		return cleaned
	}

	withoutShortcodes := strings.Join(strings.Fields(reEmojiShortcode.ReplaceAllString(cleaned, " ")), " ")
	if withoutShortcodes != "" {
		return withoutShortcodes
	}

	for _, code := range reEmojiShortcode.FindAllString(cleaned, -1) {
		switch strings.ToLower(code) {
		case ":white_check_mark:", ":heavy_check_mark:", ":ballot_box_with_check:", ":green_circle:":
			return "Working"
		case ":construction:", ":hammer:", ":wrench:", ":hammer_and_wrench:":
			return "WIP"
		case ":warning:", ":yellow_circle:", ":large_orange_diamond:":
			return "Partial"
		case ":test_tube:", ":alembic:", ":beta:":
			return "Beta"
		case ":x:", ":heavy_multiplication_x:", ":no_entry:", ":no_entry_sign:", ":red_circle:":
			return "Broken"
		}
	}
	return ""
}
