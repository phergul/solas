package config

import (
	"maps"
	"slices"
	"strings"
)

// ParseExtraEnv parses whitespace-separated KEY=VALUE tokens (supporting simple quotes).
func ParseExtraEnv(input string) map[string]string {
	tokens := SplitShellWords(input)
	if len(tokens) == 0 {
		return nil
	}
	out := make(map[string]string, len(tokens))
	for _, tok := range tokens {
		k, v, ok := strings.Cut(tok, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		if k == "" || strings.ContainsAny(k, "=\x00\r\n") {
			continue
		}
		out[k] = v
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// FormatExtraEnv formats extra env vars deterministically as KEY=VALUE tokens.
func FormatExtraEnv(env map[string]string) string {
	if len(env) == 0 {
		return ""
	}
	keys := slices.Sorted(maps.Keys(env))

	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+"="+QuoteShellWord(env[k]))
	}
	return strings.Join(parts, " ")
}

// ParseExtraArgs splits a shell-like argument string into individual arguments.
func ParseExtraArgs(input string) []string {
	return SplitShellWords(input)
}

// FormatExtraArgs formats arguments into a space-separated shell-friendly string.
func FormatExtraArgs(args []string) string {
	if len(args) == 0 {
		return ""
	}
	parts := make([]string, len(args))
	for i, a := range args {
		parts[i] = QuoteShellWord(a)
	}
	return strings.Join(parts, " ")
}

// SplitShellWords splits a command-like string on whitespace while respecting single/double quotes and backslashes.
func SplitShellWords(s string) []string {
	var (
		words    []string
		cur      strings.Builder
		inToken  bool
		inSingle bool
		inDouble bool
		escaped  bool
	)

	for i := range len(s) {
		ch := s[i]
		if escaped {
			cur.WriteByte(ch)
			inToken = true
			escaped = false
			continue
		}
		if inSingle {
			if ch == '\'' {
				inSingle = false
			} else {
				cur.WriteByte(ch)
			}
			inToken = true
			continue
		}
		if inDouble {
			switch ch {
			case '"':
				inDouble = false
			case '\\':
				if i+1 < len(s) && (s[i+1] == '"' || s[i+1] == '\\' || s[i+1] == '$' || s[i+1] == '`') {
					escaped = true
				} else {
					cur.WriteByte(ch)
				}
			default:
				cur.WriteByte(ch)
			}
			inToken = true
			continue
		}

		switch ch {
		case ' ', '\t', '\n', '\r':
			if inToken {
				words = append(words, cur.String())
				cur.Reset()
				inToken = false
			}
		case '\'':
			inSingle = true
			inToken = true
		case '"':
			inDouble = true
			inToken = true
		case '\\':
			escaped = true
			inToken = true
		default:
			cur.WriteByte(ch)
			inToken = true
		}
	}

	if inToken {
		words = append(words, cur.String())
	}
	return words
}

// QuoteShellWord wraps a token in quotes when it contains shell metacharacters or whitespace.
func QuoteShellWord(s string) string {
	if s == "" {
		return `""`
	}
	if strings.ContainsAny(s, "\n\r") {
		return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
	}
	needsQuote := false
	for i := range len(s) {
		c := s[i]
		if c <= ' ' || strings.IndexByte("\"'\\$&|<>()*?[]{}!;`~", c) >= 0 {
			needsQuote = true
			break
		}
	}
	if !needsQuote {
		return s
	}
	escaped := strings.ReplaceAll(s, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, `"`, `\"`)
	escaped = strings.ReplaceAll(escaped, `$`, `\$`)
	escaped = strings.ReplaceAll(escaped, "`", "\\`")
	return `"` + escaped + `"`
}
