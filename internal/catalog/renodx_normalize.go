package catalog

import (
	"regexp"
	"slices"
	"strings"
	"sync"
	"unicode"
)

var (
	normalizePatternsOnce sync.Once
	reTechParen           *regexp.Regexp
	reExeSuffix           *regexp.Regexp

	editionSuffixes = []string{
		"game of the year edition",
		"goty edition",
		"goty",
		"definitive edition",
		"ultimate edition",
		"complete edition",
		"digital deluxe edition",
		"digital deluxe",
		"deluxe edition",
		"gold edition",
		"standard edition",
		"special edition",
		"anniversary edition",
		"collectors edition",
		"legendary edition",
		"royal edition",
		"platinum edition",
		"windows edition",
		"pc edition",
		"directors cut",
		"intergrade",
	}
)

func initNormalizePatterns() {
	normalizePatternsOnce.Do(func() {
		reTechParen = regexp.MustCompile(`(?i)\((?:dx9|dx10|dx11|dx12|directx\s*\d+|vulkan|opengl|pc|steam|windows|64-?bit|32-?bit|x64|x86|hdr|win64|win32)\)`)
		reExeSuffix = regexp.MustCompile(`(?i)(?:[-_\s]+(?:win64|win32|shipping|x64|x86|64|32|dx12|dx11|dx9|d3d12|d3d11|vk|vulkan|steam|retail|release|client|game))+$`)
	})
}

func romanNumeralArabic(tok string) (string, bool) {
	switch tok {
	case "ii":
		return "2", true
	case "iii":
		return "3", true
	case "iv":
		return "4", true
	case "v":
		return "5", true
	case "vi":
		return "6", true
	case "vii":
		return "7", true
	case "viii":
		return "8", true
	case "ix":
		return "9", true
	case "x":
		return "10", true
	case "xi":
		return "11", true
	case "xii":
		return "12", true
	case "xiii":
		return "13", true
	case "xiv":
		return "14", true
	case "xv":
		return "15", true
	case "xvi":
		return "16", true
	case "xvii":
		return "17", true
	case "xviii":
		return "18", true
	case "xix":
		return "19", true
	case "xx":
		return "20", true
	default:
		return "", false
	}
}

func splitGameAliases(title string) []string {
	raw := strings.TrimSpace(title)
	if raw == "" {
		return nil
	}
	if !strings.Contains(raw, " / ") {
		return []string{raw}
	}
	var out []string
	for part := range strings.SplitSeq(raw, " / ") {
		if p := strings.TrimSpace(part); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func extractPathCandidateSlugs(base string) []string {
	var slugs []string
	add := func(s string) {
		if len(s) < 5 || isIgnoredExeDirSlug(s) {
			return
		}
		if !slices.Contains(slugs, s) {
			slugs = append(slugs, s)
		}
	}
	add(compactSlug(normalizeCanonicalTitle(base)))
	add(compactSlug(normalizeEditionStrippedTitle(base)))
	return slugs
}

func extractExeCandidateSlugs(stem string) []string {
	initNormalizePatterns()
	var slugs []string
	add := func(s string) {
		if len(s) < 5 || isIgnoredExeDirSlug(s) {
			return
		}
		if !slices.Contains(slugs, s) {
			slugs = append(slugs, s)
		}
	}
	trimmed := strings.TrimSpace(reExeSuffix.ReplaceAllString(strings.TrimSpace(stem), ""))
	if trimmed != "" {
		add(compactSlug(normalizeCanonicalTitle(trimmed)))
	}
	add(compactSlug(normalizeCanonicalTitle(stem)))
	return slugs
}

// normalizeStrictTitle folds Unicode accents/symbols, strips trademarks and apostrophes,
// and collapses punctuation into single ASCII spaces.
func normalizeStrictTitle(s string) string {
	var b strings.Builder
	b.Grow(len(s))

	lastSpace := true
	writeSpace := func() {
		if !lastSpace {
			b.WriteByte(' ')
			lastSpace = true
		}
	}
	writeWord := func(w string) {
		b.WriteString(w)
		lastSpace = false
	}

	for _, r := range s {
		if unicode.Is(unicode.Mn, r) {
			// Drop NFD combining diacritical marks so "Poke\u0301mon" normalizes to "pokemon".
			continue
		}
		switch r {
		case '™', '®', '©':
			continue
		case '\'', '’', '‘', '`':
			// Remove apostrophes inside words ("Baldur's" -> "baldurs", "Assassin's" -> "assassins").
			continue
		case '&':
			writeSpace()
			writeWord("&")
			writeSpace()
			continue
		case 'Δ', 'δ':
			writeSpace()
			writeWord("delta")
			writeSpace()
			continue
		case '×':
			writeSpace()
			writeWord("x")
			writeSpace()
			continue
		case 'æ', 'Æ':
			writeWord("ae")
			continue
		case 'œ', 'Œ':
			writeWord("oe")
			continue
		case 'ß':
			writeWord("ss")
			continue
		}

		folded := foldLatinRune(unicode.ToLower(r))
		if (folded >= 'a' && folded <= 'z') || (folded >= '0' && folded <= '9') {
			b.WriteRune(folded)
			lastSpace = false
		} else {
			writeSpace()
		}
	}

	return strings.TrimSpace(b.String())
}

// normalizeCanonicalTitle applies strict normalization plus Roman numeral folding,
// "&" -> "and", and optional leading "the " removal.
func normalizeCanonicalTitle(s string) string {
	return normalizeCanonicalFromStrict(normalizeStrictTitle(s))
}

func normalizeCanonicalFromStrict(strict string) string {
	tokens := strings.Fields(strict)
	if len(tokens) == 0 {
		return ""
	}
	if len(tokens) > 1 && tokens[0] == "the" {
		tokens = tokens[1:]
	}
	for i, tok := range tokens {
		if tok == "&" {
			tokens[i] = "and"
			continue
		}
		if arabic, ok := romanNumeralArabic(tok); ok {
			tokens[i] = arabic
			continue
		}
		if tok == "i" && i > 0 {
			prev := tokens[i-1]
			if prev == "part" || prev == "episode" || prev == "chapter" || prev == "act" || prev == "vol" || prev == "volume" {
				tokens[i] = "1"
			}
		}
	}
	return strings.Join(tokens, " ")
}

// normalizeEditionStrippedTitle removes technical parentheticals and trailing edition suffixes
// before canonical normalization.
func normalizeEditionStrippedTitle(s string) string {
	if strings.ContainsRune(s, '(') {
		initNormalizePatterns()
		s = reTechParen.ReplaceAllString(s, " ")
	}
	return stripEditionSuffixes(normalizeCanonicalTitle(s))
}

func normalizeEditionStrippedFromCanon(raw, canon string) string {
	if strings.ContainsRune(raw, '(') {
		initNormalizePatterns()
		canon = normalizeCanonicalTitle(reTechParen.ReplaceAllString(raw, " "))
	}
	return stripEditionSuffixes(canon)
}

func stripEditionSuffixes(canon string) string {
	if canon == "" {
		return ""
	}

	for {
		changed := false
		for _, suffix := range editionSuffixes {
			if before, ok := strings.CutSuffix(canon, " "+suffix); ok && strings.TrimSpace(before) != "" {
				canon = strings.TrimSpace(before)
				changed = true
				break
			}
		}
		if !changed {
			break
		}
	}
	return canon
}

func compactSlug(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func foldLatinRune(r rune) rune {
	switch r {
	case 'á', 'à', 'â', 'ä', 'ã', 'å', 'ā', 'ă', 'ą':
		return 'a'
	case 'ç', 'ć', 'č', 'ĉ':
		return 'c'
	case 'ď', 'đ':
		return 'd'
	case 'é', 'è', 'ê', 'ë', 'ē', 'ĕ', 'ė', 'ę', 'ě':
		return 'e'
	case 'ğ', 'ĝ':
		return 'g'
	case 'í', 'ì', 'î', 'ï', 'ĩ', 'ī', 'ĭ', 'į':
		return 'i'
	case 'ł', 'ĺ', 'ľ':
		return 'l'
	case 'ñ', 'ń', 'ň', 'ņ':
		return 'n'
	case 'ó', 'ò', 'ô', 'ö', 'õ', 'ø', 'ō', 'ŏ', 'ő':
		return 'o'
	case 'ŕ', 'ř':
		return 'r'
	case 'ś', 'š', 'ş', 'ŝ':
		return 's'
	case 'ť', 'ţ':
		return 't'
	case 'ú', 'ù', 'û', 'ü', 'ũ', 'ū', 'ŭ', 'ů', 'ű', 'ų':
		return 'u'
	case 'ý', 'ÿ', 'ŷ':
		return 'y'
	case 'ź', 'ž', 'ż':
		return 'z'
	default:
		return r
	}
}
