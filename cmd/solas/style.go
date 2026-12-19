package main

import (
	"fmt"
	"io"
	"os"
	"strings"
	"unicode/utf8"
)

const (
	ansiReset  = "\x1b[0m"
	ansiBold   = "\x1b[1m"
	ansiDim    = "\x1b[2m"
	ansiRed    = "\x1b[31m"
	ansiGreen  = "\x1b[32m"
	ansiYellow = "\x1b[33m"
	ansiCyan   = "\x1b[36m"
)

type cliStyle struct {
	enabled bool
}

func validateColorMode(mode string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "", "auto":
		return "auto", nil
	case "always":
		return "always", nil
	case "never":
		return "never", nil
	default:
		return "", fmt.Errorf("invalid --color value %q (expected auto, always, or never)", mode)
	}
}

func newStyle(mode string, w io.Writer) cliStyle {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "always":
		return cliStyle{enabled: true}
	case "never":
		return cliStyle{enabled: false}
	default:
		return cliStyle{enabled: autoColorEnabled(w, os.LookupEnv)}
	}
}

func autoColorEnabled(w io.Writer, lookupEnv func(string) (string, bool)) bool {
	if v, ok := lookupEnv("CLICOLOR_FORCE"); ok && v != "" && v != "0" {
		return true
	}
	if v, ok := lookupEnv("NO_COLOR"); ok && v != "" {
		return false
	}
	if v, ok := lookupEnv("TERM"); ok && strings.EqualFold(strings.TrimSpace(v), "dumb") {
		return false
	}
	return isTerminal(w)
}

func isTerminal(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	fi, err := f.Stat()
	if err != nil {
		return false
	}
	return fi.Mode()&os.ModeCharDevice != 0
}

func (s cliStyle) wrap(code, text string) string {
	if !s.enabled || text == "" {
		return text
	}
	return code + text + ansiReset
}

func (s cliStyle) heading(text string) string { return s.wrap(ansiBold, text) }
func (s cliStyle) accent(text string) string  { return s.wrap(ansiCyan, text) }
func (s cliStyle) bold(text string) string    { return s.wrap(ansiBold, text) }
func (s cliStyle) dim(text string) string     { return s.wrap(ansiDim, text) }
func (s cliStyle) green(text string) string   { return s.wrap(ansiGreen, text) }
func (s cliStyle) yellow(text string) string  { return s.wrap(ansiYellow, text) }
func (s cliStyle) red(text string) string     { return s.wrap(ansiRed, text) }

func formatGameLabel(gameName, appID string, st cliStyle) string {
	if gameName != "" {
		return fmt.Sprintf("%s %s", st.bold(gameName), st.dim("(AppID "+appID+")"))
	}
	return "AppID " + appID
}

func formatSeverityTag(severity string, st cliStyle) string {
	tag := "[" + strings.ToUpper(severity) + "]"
	if strings.EqualFold(severity, "error") {
		return st.red(tag)
	}
	return st.yellow(tag)
}

// tableCell holds raw display text and an optional styling function applied after column padding.
type tableCell struct {
	text  string
	style func(string) string
}

func plainCell(text string) tableCell {
	return tableCell{text: text}
}

func styledCell(text string, fn func(string) string) tableCell {
	return tableCell{text: text, style: fn}
}

// writeTable writes rune-aligned columns so ANSI codes and multi-byte UTF-8 text do not skew widths.
func writeTable(w io.Writer, headers []string, rows [][]tableCell, st cliStyle) {
	if len(headers) == 0 {
		return
	}
	widths := make([]int, len(headers))
	for i, h := range headers {
		widths[i] = utf8.RuneCountInString(h)
	}
	for _, row := range rows {
		for i := 0; i < len(row) && i < len(widths); i++ {
			if n := utf8.RuneCountInString(row[i].text); n > widths[i] {
				widths[i] = n
			}
		}
	}

	var b strings.Builder
	for i, h := range headers {
		if i > 0 {
			b.WriteString("  ")
		}
		b.WriteString(st.heading(h))
		if i < len(headers)-1 {
			if pad := widths[i] - utf8.RuneCountInString(h); pad > 0 {
				b.WriteString(strings.Repeat(" ", pad))
			}
		}
	}
	b.WriteByte('\n')

	for _, row := range rows {
		for i := range headers {
			if i > 0 {
				b.WriteString("  ")
			}
			var cell tableCell
			if i < len(row) {
				cell = row[i]
			}
			rendered := cell.text
			if cell.style != nil {
				rendered = cell.style(rendered)
			}
			b.WriteString(rendered)
			if i < len(headers)-1 {
				if pad := widths[i] - utf8.RuneCountInString(cell.text); pad > 0 {
					b.WriteString(strings.Repeat(" ", pad))
				}
			}
		}
		b.WriteByte('\n')
	}
	_, _ = io.WriteString(w, b.String())
}

type kvPair struct {
	key   string
	value string
}

func writeKV(w io.Writer, pairs []kvPair, st cliStyle) {
	maxKey := 0
	for _, p := range pairs {
		if n := utf8.RuneCountInString(p.key); n > maxKey {
			maxKey = n
		}
	}
	for _, p := range pairs {
		label := p.key + ":"
		pad := maxKey - utf8.RuneCountInString(p.key) + 2
		fmt.Fprintf(w, "%s%s%s\n", st.bold(label), strings.Repeat(" ", pad), p.value)
	}
}
