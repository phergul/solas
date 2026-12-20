package catalog

import (
	"net/url"
	"path"
	"regexp"
	"strings"
	"sync"

	"github.com/phergul/solas/internal/safeio"
)

var (
	markdownPatternsOnce   sync.Once
	reMarkdownLink         *regexp.Regexp
	reBareURL              *regexp.Regexp
	reAddonFile            *regexp.Regexp
	reSteamAppURL          *regexp.Regexp
	reHTMLBreak            *regexp.Regexp
	reHTMLTag              *regexp.Regexp
	reEmojiShortcode       *regexp.Regexp
	markdownFormatReplacer *strings.Replacer
)

func initMarkdownPatterns() {
	markdownPatternsOnce.Do(func() {
		reMarkdownLink = regexp.MustCompile(`\[([^\]]*)\]\(([^)\s]+)(?:\s+"[^"]*")?\)`)
		reBareURL = regexp.MustCompile(`https?://[^\s<>)"'` + "`" + `|]+`)
		reAddonFile = regexp.MustCompile(`(?i)\b([a-z0-9][a-z0-9._-]*\.addon(?:64|32))\b`)
		reSteamAppURL = regexp.MustCompile(`(?i)(?:store\.steampowered\.com|steamdb\.info)/app/(\d+)`)
		reHTMLBreak = regexp.MustCompile(`(?i)<br\s*/?>`)
		reHTMLTag = regexp.MustCompile(`<[^>]+>`)
		reEmojiShortcode = regexp.MustCompile(`:[a-zA-Z0-9_+-]+:`)
		markdownFormatReplacer = strings.NewReplacer(
			"**", "",
			"__", "",
			"~~", "",
			"`", "",
			"*", "",
		)
	})
}

func extractRowLinksAndAddons(text string, mod *RenoDXMod) {
	initMarkdownPatterns()

	considerURL := func(rawURL string) {
		cleanURL := strings.TrimRight(strings.TrimSpace(rawURL), ".,;)")
		if cleanURL == "" {
			return
		}
		u, err := url.Parse(cleanURL)
		if err != nil || u.Host == "" {
			if mod.SteamAppID == "" {
				if m := reSteamAppURL.FindStringSubmatch(cleanURL); len(m) == 2 {
					mod.SteamAppID = m[1]
				}
			}
			return
		}
		if mod.SteamAppID == "" {
			host := u.Hostname()
			if strings.EqualFold(host, "store.steampowered.com") || strings.EqualFold(host, "steamdb.info") {
				if m := reSteamAppURL.FindStringSubmatch(cleanURL); len(m) == 2 {
					mod.SteamAppID = m[1]
				}
			}
		}

		addonName := extractAddonNameFromParsedURL(u)
		if addonName == "" || safeio.ValidateParsedHTTPSURL(u, cleanURL) != nil {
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

	var mdMatches [][]int
	if strings.Contains(text, "](") {
		mdMatches = reMarkdownLink.FindAllStringSubmatchIndex(text, -1)
		for _, m := range mdMatches {
			if len(m) >= 6 && m[4] >= 0 && m[5] >= m[4] {
				considerURL(text[m[4]:m[5]])
			}
		}
	}

	scanBareURLs := func(segment string) {
		if !strings.Contains(segment, "://") {
			return
		}
		for _, u := range reBareURL.FindAllString(segment, -1) {
			considerURL(u)
		}
	}
	if len(mdMatches) == 0 {
		scanBareURLs(text)
	} else {
		pos := 0
		for _, m := range mdMatches {
			if len(m) >= 6 && m[4] >= pos {
				scanBareURLs(text[pos:m[4]])
				pos = m[5]
			}
		}
		if pos < len(text) {
			scanBareURLs(text[pos:])
		}
	}

	// Also pick up inline addon filenames (e.g. `renodx-cp2077.addon64`) that lack a direct URL.
	if mod.Addon64 != "" && mod.Addon32 != "" {
		return
	}
	if strings.IndexByte(text, '.') < 0 {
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

func extractAddonNameFromParsedURL(u *url.URL) string {
	base := path.Base(u.Path)
	if strings.ContainsRune(base, '%') {
		if unescaped, err := url.PathUnescape(base); err == nil {
			base = unescaped
		}
	}
	if !isAddonFilename(base) {
		return ""
	}
	return base
}

func cleanMarkdownText(raw string) string {
	initMarkdownPatterns()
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
	initMarkdownPatterns()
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
