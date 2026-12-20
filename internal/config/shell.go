package config

import (
	"maps"
	"slices"
	"strings"

	"github.com/phergul/solas/internal/safeio"
)

// ParseExtraEnv parses whitespace-separated KEY=VALUE tokens (supporting simple quotes).
func ParseExtraEnv(input string) map[string]string {
	tokens := safeio.SplitShellWords(input)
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
		parts = append(parts, k+"="+safeio.QuoteShellWord(env[k]))
	}
	return strings.Join(parts, " ")
}

// ParseExtraArgs splits a shell-like argument string into individual arguments.
func ParseExtraArgs(input string) []string {
	return safeio.SplitShellWords(input)
}

// FormatExtraArgs formats arguments into a space-separated shell-friendly string.
func FormatExtraArgs(args []string) string {
	if len(args) == 0 {
		return ""
	}
	parts := make([]string, len(args))
	for i, a := range args {
		parts[i] = safeio.QuoteShellWord(a)
	}
	return strings.Join(parts, " ")
}
