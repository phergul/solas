package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWantsRunHelp(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want bool
	}{
		{name: "empty", args: nil, want: false},
		{name: "long help", args: []string{"--help"}, want: true},
		{name: "short help", args: []string{"-h"}, want: true},
		{name: "help after app-id", args: []string{"--app-id", "1091500", "--help"}, want: true},
		{name: "help after app-id equals", args: []string{"--app-id=1091500", "-h"}, want: true},
		{name: "help after double dash belongs to command", args: []string{"--", "--help"}, want: false},
		{name: "help after game command belongs to game", args: []string{"--", "game.exe", "--help"}, want: false},
		{name: "help after positional without double dash", args: []string{"game.exe", "--help"}, want: false},
		{name: "app-id value named --help is not help flag", args: []string{"--app-id", "--help", "--", "game.exe"}, want: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := wantsRunHelp(tc.args); got != tc.want {
				t.Fatalf("wantsRunHelp(%q) = %v, want %v", tc.args, got, tc.want)
			}
		})
	}
}

func TestAutoColorEnabled(t *testing.T) {
	buf := &bytes.Buffer{} // non-TTY writer

	envMap := func(m map[string]string) func(string) (string, bool) {
		return func(k string) (string, bool) {
			v, ok := m[k]
			return v, ok
		}
	}

	if autoColorEnabled(buf, envMap(nil)) {
		t.Fatal("expected color disabled on non-TTY writer by default")
	}
	if !autoColorEnabled(buf, envMap(map[string]string{"CLICOLOR_FORCE": "1"})) {
		t.Fatal("expected CLICOLOR_FORCE=1 to enable color")
	}
	if autoColorEnabled(buf, envMap(map[string]string{"CLICOLOR_FORCE": "0"})) {
		t.Fatal("expected CLICOLOR_FORCE=0 not to enable color")
	}
	if autoColorEnabled(buf, envMap(map[string]string{"NO_COLOR": "1"})) {
		t.Fatal("expected NO_COLOR to disable color")
	}
	if autoColorEnabled(buf, envMap(map[string]string{"TERM": "dumb"})) {
		t.Fatal("expected TERM=dumb to disable color")
	}
}

func TestExecuteCLIHelpAndErrors(t *testing.T) {
	t.Run("root help plain", func(t *testing.T) {
		var out, errOut bytes.Buffer
		code := executeCLI([]string{"--help"}, &out, &errOut)
		if code != 0 {
			t.Fatalf("exit code = %d, want 0 (stderr: %s)", code, errOut.String())
		}
		got := out.String()
		for _, want := range []string{"Game management:", "Steam integration:", "Resources:", "Other:", "--color WHEN", "-v, --version"} {
			if !strings.Contains(got, want) {
				t.Errorf("root help missing %q:\n%s", want, got)
			}
		}
		if strings.Contains(got, "\x1b[") {
			t.Errorf("unexpected ANSI escapes on non-TTY buffer:\n%q", got)
		}
	})

	t.Run("subcommand help with color always", func(t *testing.T) {
		var out, errOut bytes.Buffer
		code := executeCLI([]string{"--color", "always", "apply", "--help"}, &out, &errOut)
		if code != 0 {
			t.Fatalf("exit code = %d, want 0 (stderr: %s)", code, errOut.String())
		}
		got := out.String()
		if !strings.Contains(got, ansiBold+"Usage:"+ansiReset) {
			t.Errorf("expected styled Usage heading:\n%q", got)
		}
		for _, want := range []string{"solas apply <appid> [flags]", "--backup-dir PATH", "-f, --force", "Global options:"} {
			if !strings.Contains(got, want) {
				t.Errorf("apply help missing %q:\n%s", want, got)
			}
		}
	})

	t.Run("nested help command", func(t *testing.T) {
		var out, errOut bytes.Buffer
		code := executeCLI([]string{"help", "shaders", "install"}, &out, &errOut)
		if code != 0 {
			t.Fatalf("exit code = %d, want 0 (stderr: %s)", code, errOut.String())
		}
		if !strings.Contains(out.String(), "solas shaders install <pack>... [flags]") {
			t.Errorf("unexpected shaders install help:\n%s", out.String())
		}
	})

	t.Run("run help works", func(t *testing.T) {
		var out, errOut bytes.Buffer
		code := executeCLI([]string{"run", "--help"}, &out, &errOut)
		if code != 0 {
			t.Fatalf("exit code = %d, want 0 (stderr: %s)", code, errOut.String())
		}
		if !strings.Contains(out.String(), "--app-id APPID") {
			t.Errorf("unexpected run help:\n%s", out.String())
		}
	})

	t.Run("invalid color returns usage exit code", func(t *testing.T) {
		var out, errOut bytes.Buffer
		code := executeCLI([]string{"--color", "rainbow", "version"}, &out, &errOut)
		if code != 2 {
			t.Fatalf("exit code = %d, want 2 (stderr: %s)", code, errOut.String())
		}
		if !strings.Contains(errOut.String(), "invalid --color value") {
			t.Errorf("unexpected stderr:\n%s", errOut.String())
		}
	})

	t.Run("unknown command returns exit code 2", func(t *testing.T) {
		var out, errOut bytes.Buffer
		code := executeCLI([]string{"does-not-exist"}, &out, &errOut)
		if code != 2 {
			t.Fatalf("exit code = %d, want 2", code)
		}
		if !strings.Contains(errOut.String(), "Run 'solas --help' for usage.") {
			t.Errorf("missing usage hint in stderr:\n%s", errOut.String())
		}
	})
}

func TestWriteTableUTF8Alignment(t *testing.T) {
	var buf bytes.Buffer
	st := cliStyle{enabled: true}
	headers := []string{"APPID", "NAME", "MODS"}
	rows := [][]tableCell{
		{styledCell("292030", st.accent), plainCell("The Witcher® 3"), styledCell("Applied", st.green)},
		{styledCell("1091500", st.accent), plainCell("Cyberpunk 2077"), styledCell("-", st.dim)},
	}
	writeTable(&buf, headers, rows, st)

	lines := strings.Split(strings.TrimSuffix(buf.String(), "\n"), "\n")
	if len(lines) != 3 {
		t.Fatalf("got %d lines, want 3:\n%s", len(lines), buf.String())
	}
	// Both game titles are 14 runes long ("The Witcher® 3" is 15 bytes due to ®),
	// so the third column must start at the exact same rune offset on both rows.
	stripANSI := func(s string) string {
		for _, code := range []string{ansiReset, ansiBold, ansiDim, ansiRed, ansiGreen, ansiYellow, ansiCyan} {
			s = strings.ReplaceAll(s, code, "")
		}
		return s
	}
	row1 := []rune(stripANSI(lines[1]))
	row2 := []rune(stripANSI(lines[2]))
	col3Row1 := strings.Index(string(row1), "Applied")
	col3Row2 := strings.Index(string(row2), "-")
	// Compare rune positions of the 3rd column.
	runePos := func(s string, byteIdx int) int {
		return len([]rune(s[:byteIdx]))
	}
	if got1, got2 := runePos(string(row1), col3Row1), runePos(string(row2), col3Row2); got1 != got2 {
		t.Fatalf("third column misaligned: row1 rune col %d vs row2 rune col %d\n%s", got1, got2, buf.String())
	}
}

func TestResolveGUIBinary(t *testing.T) {
	noLookPath := func(string) (string, error) { return "", errors.New("not found") }

	makeExec := func(t *testing.T, path string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("sibling in bin", func(t *testing.T) {
		root := t.TempDir()
		solasBin := filepath.Join(root, "bin", "solas")
		guiBin := filepath.Join(root, "bin", "solas-gui")
		makeExec(t, solasBin)
		makeExec(t, guiBin)

		got, err := resolveGUIBinary(solasBin, noLookPath)
		if err != nil {
			t.Fatalf("resolveGUIBinary error: %v", err)
		}
		if got != guiBin {
			t.Fatalf("resolveGUIBinary = %q, want %q", got, guiBin)
		}
	})

	t.Run("prefix libexec layout", func(t *testing.T) {
		root := t.TempDir()
		solasBin := filepath.Join(root, "bin", "solas")
		guiBin := filepath.Join(root, "libexec", "solas-gui")
		makeExec(t, solasBin)
		makeExec(t, guiBin)

		got, err := resolveGUIBinary(solasBin, noLookPath)
		if err != nil {
			t.Fatalf("resolveGUIBinary error: %v", err)
		}
		if got != guiBin {
			t.Fatalf("resolveGUIBinary = %q, want %q", got, guiBin)
		}
	})

	t.Run("distro lib/solas layout via symlink", func(t *testing.T) {
		root := t.TempDir()
		realSolas := filepath.Join(root, "opt", "bin", "solas")
		guiBin := filepath.Join(root, "opt", "lib", "solas", "solas-gui")
		linkSolas := filepath.Join(root, "usr", "bin", "solas")
		makeExec(t, realSolas)
		makeExec(t, guiBin)
		if err := os.MkdirAll(filepath.Dir(linkSolas), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(realSolas, linkSolas); err != nil {
			t.Fatal(err)
		}

		got, err := resolveGUIBinary(linkSolas, noLookPath)
		if err != nil {
			t.Fatalf("resolveGUIBinary error: %v", err)
		}
		if got != guiBin {
			t.Fatalf("resolveGUIBinary = %q, want %q", got, guiBin)
		}
	})

	t.Run("missing returns error", func(t *testing.T) {
		root := t.TempDir()
		solasBin := filepath.Join(root, "bin", "solas")
		makeExec(t, solasBin)

		if _, err := resolveGUIBinary(solasBin, noLookPath); err == nil {
			t.Fatal("expected error when solas-gui is missing")
		}
	})
}
