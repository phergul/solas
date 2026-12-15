package catalog

import (
	"net/url"
	"path"
	"regexp"
	"strings"
)

var (
	reMarkdownLink   = regexp.MustCompile(`\[([^\]]*)\]\(([^)\s]+)(?:\s+"[^"]*")?\)`)
	reBareURL        = regexp.MustCompile(`https?://[^\s<>)"'` + "`" + `|]+`)
	reAddonFile      = regexp.MustCompile(`(?i)\b([a-z0-9][a-z0-9._-]*\.addon(?:64|32))\b`)
	reSteamAppURL    = regexp.MustCompile(`(?i)(?:store\.steampowered\.com|steamdb\.info)/app/(\d+)`)
	reHTMLBreak      = regexp.MustCompile(`(?i)<br\s*/?>`)
	reHTMLTag        = regexp.MustCompile(`<[^>]+>`)
	reEmojiShortcode = regexp.MustCompile(`:[a-zA-Z0-9_+-]+:`)

	markdownFormatReplacer = strings.NewReplacer(
		"**", "",
		"__", "",
		"~~", "",
		"`", "",
		"*", "",
	)
)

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
		inCodeFence      bool
		codeFenceMarker  string
		inHTMLComment    bool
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
		rawLine := lines[i]
		trimmed := strings.TrimSpace(rawLine)

		// Skip fenced code blocks (``` or ~~~).
		if inCodeFence {
			if strings.HasPrefix(trimmed, codeFenceMarker) {
				inCodeFence = false
				codeFenceMarker = ""
			}
			continue
		}
		if strings.HasPrefix(trimmed, "```") {
			inTable = false
			inCodeFence = true
			codeFenceMarker = "```"
			continue
		}
		if strings.HasPrefix(trimmed, "~~~") {
			inTable = false
			inCodeFence = true
			codeFenceMarker = "~~~"
			continue
		}

		// Strip / skip HTML comments (<!-- ... -->), including multi-line blocks.
		line, stillInComment := stripHTMLCommentsLine(rawLine, inHTMLComment)
		inHTMLComment = stillInComment
		trimmed = strings.TrimSpace(line)
		if trimmed == "" {
			if !inHTMLComment {
				inTable = false
			}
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
		if strings.HasPrefix(trimmed, "- ") || strings.HasPrefix(trimmed, "* ") {
			lower := strings.ToLower(trimmed)
			if strings.Contains(lower, ".addon64") || strings.Contains(lower, ".addon32") {
				if mod, ok := parseModsBulletLine(trimmed[2:], inGenericSection); ok {
					addMod(mod)
				}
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
		if addonName == "" || validateCatalogURL(cleanURL) != nil {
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
	if mod.Addon64 != "" && mod.Addon32 != "" {
		return
	}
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

func stripHTMLCommentsLine(line string, inComment bool) (string, bool) {
	if !inComment && !strings.Contains(line, "<!--") {
		return line, false
	}
	var out strings.Builder
	s := line
	for len(s) > 0 {
		if inComment {
			_, after, ok := strings.Cut(s, "-->")
			if !ok {
				return out.String(), true
			}
			inComment = false
			s = after
			continue
		}
		before, after, ok := strings.Cut(s, "<!--")
		if !ok {
			out.WriteString(s)
			break
		}
		out.WriteString(before)
		inComment = true
		s = after
	}
	return out.String(), inComment
}
