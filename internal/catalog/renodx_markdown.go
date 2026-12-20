package catalog

import "strings"

type modsTableColumns struct {
	name       int
	maintainer int
	status     int
	notes      int
}

// ParseRenoDXModsMarkdown extracts game mod entries and .addon64/.addon32 links
// from the clshortfuse/renodx wiki Mods.md document.
func ParseRenoDXModsMarkdown(markdown string) []RenoDXMod {
	initMarkdownPatterns()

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

	rest := markdown
	hasMore := true
	for hasMore {
		var rawLine string
		rawLine, rest, hasMore = strings.Cut(rest, "\n")
		rawLine = strings.TrimSuffix(rawLine, "\r")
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
		if !inTable && strings.Contains(trimmed, "|") && hasMore {
			nextRaw, afterNext, nextHasMore := strings.Cut(rest, "\n")
			nextTrimmed := strings.TrimSpace(strings.TrimSuffix(nextRaw, "\r"))
			if isMarkdownTableSeparator(nextTrimmed) {
				headerCells := splitMarkdownTableRow(trimmed)
				cols = detectModsTableColumns(headerCells)
				inTable = true
				rest = afterNext
				hasMore = nextHasMore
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
	if before, _, ok := strings.Cut(candidate, " - "); ok && before != "" {
		candidate = before
	} else if before, _, ok := strings.Cut(candidate, ": "); ok && before != "" {
		candidate = before
	}
	name := cleanMarkdownText(candidate)
	if name == "" || isAddonFilename(name) {
		return RenoDXMod{}, false
	}
	mod.GameName = name
	mod.Generic = isGenericModRow(mod.GameName, mod.Addon64, mod.Addon32, inGenericSection)
	return mod, true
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
