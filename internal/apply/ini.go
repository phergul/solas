package apply

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/phergul/solas/internal/fetch"
	"github.com/phergul/solas/internal/inspect"
)

// INISetting represents a single section/key/value update for a surgical INI edit.
type INISetting struct {
	Section  string
	Key      string
	Value    string
	MergeCSV bool // when true, append missing comma-separated entries instead of replacing existing ones
}

// ToWinePath converts an absolute Linux path into a Wine Z:\ drive path.
func ToWinePath(linuxPath string) string {
	clean := filepath.Clean(strings.TrimSpace(linuxPath))
	if clean == "" || clean == "." {
		return `.\`
	}
	if strings.HasPrefix(clean, "/") {
		return `Z:` + strings.ReplaceAll(clean, "/", `\`)
	}
	return strings.ReplaceAll(clean, "/", `\`)
}

// ReShadeINISettings builds the surgical ReShade.ini updates for shared shaders and addons.
func ReShadeINISettings(shaders fetch.ShadersPaths, addonsEnabled bool) []INISetting {
	effectPath := `.\`
	texturePath := `.\`
	if strings.TrimSpace(shaders.Shaders) != "" {
		effectPath = `.\,` + ToWinePath(shaders.Shaders) + `\**`
	}
	if strings.TrimSpace(shaders.Textures) != "" {
		texturePath = `.\,` + ToWinePath(shaders.Textures) + `\**`
	}

	settings := []INISetting{
		{Section: "GENERAL", Key: "EffectSearchPaths", Value: effectPath, MergeCSV: true},
		{Section: "GENERAL", Key: "TextureSearchPaths", Value: texturePath, MergeCSV: true},
	}
	if addonsEnabled {
		settings = append(settings, INISetting{
			Section: "ADDON",
			Key:     "AddonPath",
			Value:   `.\`,
		})
	}
	return settings
}

// OptiScalerINISettings builds the surgical OptiScaler.ini updates for ReShade proxy chaining.
// Upscaler backend keys under [Upscalers] are intentionally left untouched so choices saved
// in-game via OptiScaler's Insert overlay are never overwritten.
func OptiScalerINISettings(loadReShade bool) []INISetting {
	loadVal := "false"
	if loadReShade {
		loadVal = "true"
	}
	return []INISetting{
		{Section: "Plugins", Key: "LoadReshade", Value: loadVal},
	}
}

// SpecialKINISettings builds the surgical <primary_stem>.ini updates for Special K.
// When loadReShade is true, it enables plugin loading and registers ReShade64/ReShade32
// under PlugIns\ThirdParty\ReShade\.
func SpecialKINISettings(loadReShade bool, arch inspect.Arch) []INISetting {
	if !loadReShade {
		return []INISetting{
			{Section: "Plugin.System", Key: "LoadPlugins", Value: "false"},
		}
	}
	section := "Import.ReShade64"
	archVal := "x64"
	filename := `PlugIns\ThirdParty\ReShade\ReShade64.dll`
	if arch == inspect.ArchX86 {
		section = "Import.ReShade32"
		archVal = "Win32"
		filename = `PlugIns\ThirdParty\ReShade\ReShade32.dll`
	}
	return []INISetting{
		{Section: "Plugin.System", Key: "LoadPlugins", Value: "true"},
		{Section: section, Key: "Architecture", Value: archVal},
		{Section: section, Key: "Role", Value: "ThirdParty"},
		{Section: section, Key: "When", Value: "PlugIn"},
		{Section: section, Key: "Filename", Value: filename},
	}
}

// PatchINIContent surgically updates or inserts section/key values in content while
// preserving comments, formatting, ordering, whitespace, BOM, and line endings.
// Running PatchINIContent again with the same updates is idempotent (changed == false).
func PatchINIContent(content string, updates []INISetting) (string, bool) {
	if len(updates) == 0 {
		return content, false
	}

	// Preserve UTF-8 BOM if present.
	bom := ""
	if after, ok := strings.CutPrefix(content, "\xef\xbb\xbf"); ok {
		bom = "\xef\xbb\xbf"
		content = after
	}

	eol := detectEOL(content)

	// Group deduplicated updates by lowercase section preserving insertion order.
	type secUpdates struct {
		name  string
		order []string // lowercase keys in insertion order
		byKey map[string]INISetting
	}
	var secOrder []string
	bySec := make(map[string]*secUpdates)
	for _, u := range updates {
		sec := strings.TrimSpace(u.Section)
		key := strings.TrimSpace(u.Key)
		if sec == "" || key == "" {
			continue
		}
		secKey := strings.ToLower(sec)
		su := bySec[secKey]
		if su == nil {
			su = &secUpdates{name: sec, byKey: make(map[string]INISetting)}
			bySec[secKey] = su
			secOrder = append(secOrder, secKey)
		}
		lk := strings.ToLower(key)
		if _, exists := su.byKey[lk]; !exists {
			su.order = append(su.order, lk)
		}
		su.byKey[lk] = INISetting{Section: sec, Key: key, Value: u.Value, MergeCSV: u.MergeCSV}
	}
	if len(secOrder) == 0 {
		return bom + content, false
	}

	lines, hasTrailingEOL := splitLinesPreserve(content)
	if content == "" {
		lines = nil
		hasTrailingEOL = true
	}

	applied := make(map[string]map[string]bool)
	seenSec := make(map[string]bool)
	out := make([]string, 0, len(lines)+len(updates)+2)
	currentSec := ""
	changed := false

	flushMissingForSection := func(secKey string) {
		su := bySec[secKey]
		if su == nil {
			return
		}
		var toInsert []string
		for _, lk := range su.order {
			if applied[secKey][lk] {
				continue
			}
			u := su.byKey[lk]
			toInsert = append(toInsert, u.Key+"="+u.Value)
			if applied[secKey] == nil {
				applied[secKey] = make(map[string]bool)
			}
			applied[secKey][lk] = true
		}
		if len(toInsert) == 0 {
			return
		}

		out = insertBeforeTrailingBlanks(out, toInsert)
		changed = true
	}

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)

		if secName, ok := parseINISectionHeader(trimmed); ok {
			if currentSec != "" {
				flushMissingForSection(currentSec)
			}
			currentSec = strings.ToLower(secName)
			seenSec[currentSec] = true
			out = append(out, line)
			continue
		}

		if currentSec != "" && trimmed != "" && !strings.HasPrefix(trimmed, ";") && !strings.HasPrefix(trimmed, "#") {
			if su := bySec[currentSec]; su != nil {
				if keyRaw, sep, valRaw, commentSuffix, ok := parseINIKeyValue(line); ok {
					lk := strings.ToLower(strings.TrimSpace(keyRaw))
					if u, want := su.byKey[lk]; want {
						if applied[currentSec] == nil {
							applied[currentSec] = make(map[string]bool)
						}
						applied[currentSec][lk] = true
						existingVal := strings.TrimSpace(valRaw)
						targetVal := u.Value
						if u.MergeCSV && existingVal != "" {
							targetVal = mergeCSVValues(existingVal, u.Value)
						}
						if existingVal != targetVal {
							line = keyRaw + sep + targetVal + commentSuffix
							changed = true
						}
					}
				}
			}
		}

		out = append(out, line)
	}

	if currentSec != "" {
		flushMissingForSection(currentSec)
	}

	// Append any sections that did not exist in the file.
	for _, secKey := range secOrder {
		if seenSec[secKey] {
			continue
		}
		su := bySec[secKey]
		if len(out) > 0 && strings.TrimSpace(out[len(out)-1]) != "" {
			out = append(out, "")
		}
		out = append(out, "["+su.name+"]")
		for _, lk := range su.order {
			u := su.byKey[lk]
			out = append(out, u.Key+"="+u.Value)
		}
		changed = true
	}

	if !changed {
		return bom + content, false
	}

	return bom + joinLinesPreserve(out, eol, hasTrailingEOL), true
}

func parseINISectionHeader(trimmed string) (string, bool) {
	if !strings.HasPrefix(trimmed, "[") {
		return "", false
	}
	closeIdx := strings.IndexByte(trimmed, ']')
	if closeIdx <= 1 {
		return "", false
	}
	rest := strings.TrimSpace(trimmed[closeIdx+1:])
	if rest != "" && !strings.HasPrefix(rest, ";") && !strings.HasPrefix(rest, "#") {
		return "", false
	}
	sec := strings.TrimSpace(trimmed[1:closeIdx])
	if sec == "" {
		return "", false
	}
	return sec, true
}

// parseINIKeyValue splits "Key = Value ; comment" preserving exact key text,
// separator spacing, and any inline ';' comment suffix.
func parseINIKeyValue(line string) (keyRaw, sep, valRaw, commentSuffix string, ok bool) {
	eq := strings.IndexByte(line, '=')
	if eq <= 0 {
		return "", "", "", "", false
	}
	keyRaw = line[:eq]
	if strings.TrimSpace(keyRaw) == "" {
		return "", "", "", "", false
	}
	afterEq := line[eq+1:]
	// Preserve leading horizontal whitespace immediately after '='.
	wsEnd := 0
	for wsEnd < len(afterEq) && (afterEq[wsEnd] == ' ' || afterEq[wsEnd] == '\t') {
		wsEnd++
	}
	sep = "=" + afterEq[:wsEnd]
	rest := afterEq[wsEnd:]
	valRaw, commentSuffix = splitINIInlineComment(rest)
	return keyRaw, sep, valRaw, commentSuffix, true
}

func splitINIInlineComment(raw string) (val, commentSuffix string) {
	for i := range len(raw) {
		if raw[i] == ';' && (i == 0 || raw[i-1] == ' ' || raw[i-1] == '\t') {
			// Include preceding whitespace before ';' in commentSuffix so spacing is preserved.
			start := i
			for start > 0 && (raw[start-1] == ' ' || raw[start-1] == '\t') {
				start--
			}
			return raw[:start], raw[start:]
		}
	}
	return raw, ""
}

func mergeCSVValues(existing, additions string) string {
	var out []string
	seen := make(map[string]bool)
	addList := func(raw string) {
		for part := range strings.SplitSeq(raw, ",") {
			item := strings.TrimSpace(part)
			if item == "" {
				continue
			}
			key := strings.ToLower(item)
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, item)
		}
	}
	addList(existing)
	addList(additions)
	return strings.Join(out, ",")
}

func splitLinesPreserve(content string) ([]string, bool) {
	if content == "" {
		return nil, false
	}
	hasTrailing := strings.HasSuffix(content, "\n")
	trimmed := strings.TrimSuffix(content, "\n")
	trimmed = strings.TrimSuffix(trimmed, "\r")
	rawLines := strings.Split(trimmed, "\n")
	for i, l := range rawLines {
		rawLines[i] = strings.TrimSuffix(l, "\r")
	}
	return rawLines, hasTrailing
}

func detectEOL(content string) string {
	if strings.Contains(content, "\r\n") {
		return "\r\n"
	}
	return "\n"
}

func insertBeforeTrailingBlanks(out, toInsert []string) []string {
	insertAt := len(out)
	for insertAt > 0 && strings.TrimSpace(out[insertAt-1]) == "" {
		insertAt--
	}
	return slices.Insert(out, insertAt, toInsert...)
}

func joinLinesPreserve(lines []string, eol string, hasTrailingEOL bool) string {
	result := strings.Join(lines, eol)
	if hasTrailingEOL && result != "" {
		result += eol
	}
	return result
}
