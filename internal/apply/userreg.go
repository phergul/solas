package apply

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/phergul/solas/internal/planner"
)

const wineDllOverridesSection = `Software\\Wine\\DllOverrides`

// UserRegEntryBackup records the pre-Solas state of a single key inside [Software\\Wine\\DllOverrides]
// so Restore can surgically revert only Solas's changes without clobbering unrelated Wine registry edits.
type UserRegEntryBackup struct {
	Key           string `json:"key"`
	Existed       bool   `json:"existed"`
	PreviousValue string `json:"previous_value,omitempty"`
	AppliedValue  string `json:"applied_value,omitempty"`
}

// FormatWineRegOverrideValue converts a shorthand WINEDLLOVERRIDES mode (e.g. "n,b", "n")
// into the canonical Wine user.reg string value (e.g. "native,builtin", "native").
func FormatWineRegOverrideValue(mode string) string {
	trimmed := strings.ToLower(strings.TrimSpace(mode))
	if trimmed == "" || trimmed == "d" || trimmed == "disabled" {
		return ""
	}
	var out []string
	for part := range strings.SplitSeq(trimmed, ",") {
		switch strings.TrimSpace(part) {
		case "n", "native":
			out = append(out, "native")
		case "b", "builtin":
			out = append(out, "builtin")
		}
	}
	if len(out) == 0 {
		return trimmed
	}
	return strings.Join(out, ",")
}

// PatchUserRegContent surgically updates [Software\\Wine\\DllOverrides] in a Wine user.reg
// file while preserving the WINE REGISTRY Version 2 header, comments, #arch/#time directives,
// section timestamps, ordering, and all other sections/keys.
func PatchUserRegContent(content string, overrides []planner.DLLOverride, now time.Time) (string, []UserRegEntryBackup, bool) {
	if len(overrides) == 0 {
		return content, nil, false
	}

	eol := "\n"
	if strings.Contains(content, "\r\n") {
		eol = "\r\n"
	}

	// Normalize requested overrides in deterministic order.
	type reqOverride struct {
		dll   string
		value string
	}
	var reqOrder []string
	reqMap := make(map[string]reqOverride, len(overrides))
	for _, ov := range overrides {
		dll := normalizeRegDLLKey(ov.DLL)
		if dll == "" {
			continue
		}
		if _, exists := reqMap[dll]; !exists {
			reqOrder = append(reqOrder, dll)
		}
		reqMap[dll] = reqOverride{
			dll:   dll,
			value: FormatWineRegOverrideValue(ov.Mode),
		}
	}
	if len(reqOrder) == 0 {
		return content, nil, false
	}

	lines, hasTrailingEOL := splitLinesPreserve(content)
	if content == "" {
		lines = []string{
			"WINE REGISTRY Version 2",
			"",
			"#arch=win64",
		}
		hasTrailingEOL = true
	}

	var (
		out         = make([]string, 0, len(lines)+len(reqOrder)+2)
		inSection   bool
		foundSec    bool
		changed     bool
		matchedKeys = make(map[string]UserRegEntryBackup, len(reqOrder))
	)

	flushMissing := func() {
		var toInsert []string
		for _, dll := range reqOrder {
			if _, ok := matchedKeys[dll]; ok {
				continue
			}
			req := reqMap[dll]
			toInsert = append(toInsert, formatRegStringEntry(req.dll, req.value))
			matchedKeys[dll] = UserRegEntryBackup{
				Key:          req.dll,
				Existed:      false,
				AppliedValue: req.value,
			}
		}
		if len(toInsert) == 0 {
			return
		}
		insertAt := len(out)
		for insertAt > 0 && strings.TrimSpace(out[insertAt-1]) == "" {
			insertAt--
		}
		out = slices.Insert(out, insertAt, toInsert...)
		changed = true
	}

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)

		if secName, ok := parseWineRegSectionHeader(trimmed); ok {
			if inSection {
				flushMissing()
				inSection = false
			}
			if strings.EqualFold(secName, wineDllOverridesSection) {
				inSection = true
				foundSec = true
			}
			out = append(out, line)
			continue
		}

		if inSection {
			if key, val, ok := parseRegStringEntry(trimmed); ok {
				norm := normalizeRegDLLKey(key)
				if req, want := reqMap[norm]; want {
					if _, already := matchedKeys[norm]; !already {
						matchedKeys[norm] = UserRegEntryBackup{
							Key:           key,
							Existed:       true,
							PreviousValue: val,
							AppliedValue:  req.value,
						}
					}
					if val != req.value {
						line = formatRegStringEntry(key, req.value)
						changed = true
					}
				}
			}
		}

		out = append(out, line)
	}

	if inSection {
		flushMissing()
	}

	if !foundSec {
		if len(out) > 0 && strings.TrimSpace(out[len(out)-1]) != "" {
			out = append(out, "")
		}
		ts := now.Unix()
		if ts <= 0 {
			ts = time.Now().Unix()
		}
		out = append(out, fmt.Sprintf("[%s] %d", wineDllOverridesSection, ts))
		for _, dll := range reqOrder {
			req := reqMap[dll]
			out = append(out, formatRegStringEntry(req.dll, req.value))
			matchedKeys[dll] = UserRegEntryBackup{
				Key:          req.dll,
				Existed:      false,
				AppliedValue: req.value,
			}
		}
		changed = true
	}

	backups := make([]UserRegEntryBackup, 0, len(reqOrder))
	for _, dll := range reqOrder {
		if b, ok := matchedKeys[dll]; ok {
			backups = append(backups, b)
		}
	}

	if !changed {
		return content, backups, false
	}

	result := strings.Join(out, eol)
	if hasTrailingEOL && result != "" {
		result += eol
	}
	return result, backups, true
}

// RevertUserRegContent surgically reverts only the keys recorded in backups inside
// [Software\\Wine\\DllOverrides], preserving all other Wine registry sections and entries.
func RevertUserRegContent(content string, backups []UserRegEntryBackup) (string, bool) {
	if len(backups) == 0 || content == "" {
		return content, false
	}

	eol := "\n"
	if strings.Contains(content, "\r\n") {
		eol = "\r\n"
	}

	var backupOrder []string
	backupByNorm := make(map[string]UserRegEntryBackup, len(backups))
	for _, b := range backups {
		norm := normalizeRegDLLKey(b.Key)
		if norm == "" {
			continue
		}
		if _, exists := backupByNorm[norm]; !exists {
			backupOrder = append(backupOrder, norm)
		}
		backupByNorm[norm] = b
	}
	if len(backupOrder) == 0 {
		return content, false
	}

	lines, hasTrailingEOL := splitLinesPreserve(content)
	var (
		out       = make([]string, 0, len(lines)+len(backupOrder))
		inSection bool
		changed   bool
		handled   = make(map[string]bool, len(backupOrder))
	)

	flushRestored := func() {
		var toInsert []string
		for _, norm := range backupOrder {
			if handled[norm] {
				continue
			}
			b := backupByNorm[norm]
			if !b.Existed {
				continue
			}
			toInsert = append(toInsert, formatRegStringEntry(b.Key, b.PreviousValue))
			handled[norm] = true
		}
		if len(toInsert) == 0 {
			return
		}
		insertAt := len(out)
		for insertAt > 0 && strings.TrimSpace(out[insertAt-1]) == "" {
			insertAt--
		}
		out = slices.Insert(out, insertAt, toInsert...)
		changed = true
	}

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)

		if secName, ok := parseWineRegSectionHeader(trimmed); ok {
			if inSection {
				flushRestored()
				inSection = false
			}
			if strings.EqualFold(secName, wineDllOverridesSection) {
				inSection = true
			}
			out = append(out, line)
			continue
		}

		if inSection {
			if key, val, ok := parseRegStringEntry(trimmed); ok {
				norm := normalizeRegDLLKey(key)
				if b, tracked := backupByNorm[norm]; tracked {
					handled[norm] = true
					if !b.Existed {
						// Drop line added by Solas.
						changed = true
						continue
					}
					if val != b.PreviousValue {
						line = formatRegStringEntry(key, b.PreviousValue)
						changed = true
					}
				}
			}
		}

		out = append(out, line)
	}

	if inSection {
		flushRestored()
	}

	if !changed {
		return content, false
	}

	result := strings.Join(out, eol)
	if hasTrailingEOL && result != "" {
		result += eol
	}
	return result, true
}

func parseWineRegSectionHeader(trimmed string) (string, bool) {
	if !strings.HasPrefix(trimmed, "[") {
		return "", false
	}
	closeIdx := strings.IndexByte(trimmed, ']')
	if closeIdx <= 1 {
		return "", false
	}
	return trimmed[1:closeIdx], true
}

func parseRegStringEntry(trimmed string) (key, val string, ok bool) {
	if !strings.HasPrefix(trimmed, `"`) {
		return "", "", false
	}
	key, rest, ok := parseQuotedRegString(trimmed)
	if !ok {
		return "", "", false
	}
	rest = strings.TrimSpace(rest)
	rest, ok = strings.CutPrefix(rest, "=")
	if !ok {
		return "", "", false
	}
	rest = strings.TrimSpace(rest)
	if !strings.HasPrefix(rest, `"`) {
		return "", "", false
	}
	val, tail, ok := parseQuotedRegString(rest)
	if !ok || strings.TrimSpace(tail) != "" {
		return "", "", false
	}
	return key, val, true
}

func parseQuotedRegString(s string) (unquoted, rest string, ok bool) {
	if len(s) < 2 || s[0] != '"' {
		return "", "", false
	}
	escaped := false
	for i := 1; i < len(s); i++ {
		ch := s[i]
		if escaped {
			escaped = false
			continue
		}
		if ch == '\\' {
			escaped = true
			continue
		}
		if ch == '"' {
			val, err := strconv.Unquote(s[:i+1])
			if err != nil {
				return "", "", false
			}
			return val, s[i+1:], true
		}
	}
	return "", "", false
}

func formatRegStringEntry(key, val string) string {
	return strconv.Quote(key) + "=" + strconv.Quote(val)
}

func normalizeRegDLLKey(key string) string {
	k := strings.ToLower(strings.TrimSpace(key))
	k = strings.TrimPrefix(k, "*")
	k = strings.TrimSuffix(k, ".dll")
	return k
}
