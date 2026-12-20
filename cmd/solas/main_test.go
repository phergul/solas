package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/phergul/solas/internal/catalog"
	"github.com/phergul/solas/internal/fetch"
	"github.com/phergul/solas/internal/runner"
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
		{name: "help after color", args: []string{"--color", "never", "--help"}, want: true},
		{name: "help after color equals", args: []string{"--color=always", "-h"}, want: true},
		{name: "help after double dash belongs to command", args: []string{"--", "--help"}, want: false},
		{name: "help after game command belongs to game", args: []string{"--", "game.exe", "--help"}, want: false},
		{name: "help after positional without double dash", args: []string{"game.exe", "--help"}, want: false},
		{name: "app-id value named --help is not help flag", args: []string{"--app-id", "--help", "--", "game.exe"}, want: false},
		{name: "color value named --help is not help flag", args: []string{"--color", "--help", "--", "game.exe"}, want: false},
		{name: "color followed by double dash and help", args: []string{"--color", "--", "--help"}, want: false},
		{name: "app-id followed by double dash and help", args: []string{"--app-id", "--", "--help"}, want: false},
		{name: "color after double dash belongs to command", args: []string{"--", "--color", "never", "--help"}, want: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := wantsRunHelp(tc.args); got != tc.want {
				t.Fatalf("wantsRunHelp(%q) = %v, want %v", tc.args, got, tc.want)
			}
		})
	}
}

func TestRunFastPath(t *testing.T) {
	t.Run("run with --color never after run", func(t *testing.T) {
		var errOut bytes.Buffer
		var gotArgs []string
		handled, code := tryRunFastPath([]string{"run", "--color", "never", "--", "/bin/true"}, &errOut, func(args []string) error {
			gotArgs = args
			return nil
		})
		if !handled || code != 0 {
			t.Fatalf("handled=%v code=%d, want true 0 (stderr: %s)", handled, code, errOut.String())
		}
		if want := []string{"--", "/bin/true"}; !slices.Equal(gotArgs, want) {
			t.Fatalf("forwarded args = %q, want %q", gotArgs, want)
		}
	})

	t.Run("run with --color=never after run", func(t *testing.T) {
		var errOut bytes.Buffer
		var gotArgs []string
		handled, code := tryRunFastPath([]string{"run", "--color=never", "--", "/bin/true"}, &errOut, func(args []string) error {
			gotArgs = args
			return nil
		})
		if !handled || code != 0 {
			t.Fatalf("handled=%v code=%d, want true 0 (stderr: %s)", handled, code, errOut.String())
		}
		if want := []string{"--", "/bin/true"}; !slices.Equal(gotArgs, want) {
			t.Fatalf("forwarded args = %q, want %q", gotArgs, want)
		}
	})

	t.Run("leading --color never before run", func(t *testing.T) {
		var errOut bytes.Buffer
		var gotArgs []string
		handled, code := tryRunFastPath([]string{"--color", "never", "run", "--app-id", "1091500", "--", "/bin/true"}, &errOut, func(args []string) error {
			gotArgs = args
			return nil
		})
		if !handled || code != 0 {
			t.Fatalf("handled=%v code=%d, want true 0 (stderr: %s)", handled, code, errOut.String())
		}
		if want := []string{"--app-id", "1091500", "--", "/bin/true"}; !slices.Equal(gotArgs, want) {
			t.Fatalf("forwarded args = %q, want %q", gotArgs, want)
		}
	})

	t.Run("leading --color always before run --help defers to cobra", func(t *testing.T) {
		var errOut bytes.Buffer
		called := false
		handled, code := tryRunFastPath([]string{"--color", "always", "run", "--help"}, &errOut, func(_ []string) error {
			called = true
			return nil
		})
		if handled || code != 0 || called {
			t.Fatalf("handled=%v code=%d called=%v, want false 0 false", handled, code, called)
		}
	})

	t.Run("invalid --color after run fails with exit 2", func(t *testing.T) {
		var errOut bytes.Buffer
		called := false
		handled, code := tryRunFastPath([]string{"run", "--color=invalid", "--", "/bin/true"}, &errOut, func(_ []string) error {
			called = true
			return nil
		})
		if !handled || code != 2 || called {
			t.Fatalf("handled=%v code=%d called=%v, want true 2 false", handled, code, called)
		}
		if !strings.Contains(errOut.String(), "invalid --color value") {
			t.Fatalf("unexpected stderr: %s", errOut.String())
		}
	})

	t.Run("invalid leading --color before run fails with exit 2", func(t *testing.T) {
		var errOut bytes.Buffer
		called := false
		handled, code := tryRunFastPath([]string{"--color=invalid", "run", "--", "/bin/true"}, &errOut, func(_ []string) error {
			called = true
			return nil
		})
		if !handled || code != 2 || called {
			t.Fatalf("handled=%v code=%d called=%v, want true 2 false", handled, code, called)
		}
		if !strings.Contains(errOut.String(), "invalid --color value") {
			t.Fatalf("unexpected stderr: %s", errOut.String())
		}
	})

	t.Run("missing --color value before double dash fails with exit 2", func(t *testing.T) {
		var errOut bytes.Buffer
		handled, code := tryRunFastPath([]string{"run", "--color", "--", "/bin/true"}, &errOut, func(_ []string) error {
			t.Fatal("runFn should not be called")
			return nil
		})
		if !handled || code != 2 {
			t.Fatalf("handled=%v code=%d, want true 2", handled, code)
		}
		if !strings.Contains(errOut.String(), "--color requires a value") {
			t.Fatalf("unexpected stderr: %s", errOut.String())
		}
	})

	t.Run("preserves --color passed to target command after double dash", func(t *testing.T) {
		var errOut bytes.Buffer
		var gotArgs []string
		handled, code := tryRunFastPath([]string{"run", "--", "/bin/echo", "--color", "invalid"}, &errOut, func(args []string) error {
			gotArgs = args
			return nil
		})
		if !handled || code != 0 {
			t.Fatalf("handled=%v code=%d, want true 0 (stderr: %s)", handled, code, errOut.String())
		}
		if want := []string{"--", "/bin/echo", "--color", "invalid"}; !slices.Equal(gotArgs, want) {
			t.Fatalf("forwarded args = %q, want %q", gotArgs, want)
		}
	})

	t.Run("preserves --color when used as --app-id value", func(t *testing.T) {
		var errOut bytes.Buffer
		var gotArgs []string
		handled, code := tryRunFastPath([]string{"run", "--app-id", "--color", "--", "/bin/true"}, &errOut, func(args []string) error {
			gotArgs = args
			return nil
		})
		if !handled || code != 0 {
			t.Fatalf("handled=%v code=%d, want true 0 (stderr: %s)", handled, code, errOut.String())
		}
		if want := []string{"--app-id", "--color", "--", "/bin/true"}; !slices.Equal(gotArgs, want) {
			t.Fatalf("forwarded args = %q, want %q", gotArgs, want)
		}
	})

	t.Run("runner usage error omits redundant prefix and respects --color always", func(t *testing.T) {
		var errOut bytes.Buffer
		handled, code := tryRunFastPath([]string{"--color", "always", "run", "--bogus", "--", "/bin/true"}, &errOut, func(_ []string) error {
			return fmt.Errorf("%w: unknown flag %q", runner.ErrUsage, "--bogus")
		})
		if !handled || code != 2 {
			t.Fatalf("handled=%v code=%d, want true 2", handled, code)
		}
		got := errOut.String()
		if !strings.Contains(got, ansiRed+"solas run:"+ansiReset) {
			t.Fatalf("expected ANSI-colored prefix in stderr:\n%q", got)
		}
		if !strings.Contains(got, `unknown flag "--bogus"`) {
			t.Fatalf("missing flag detail in stderr:\n%s", got)
		}
		if strings.Contains(got, "usage: solas run") {
			t.Fatalf("unexpected redundant usage prefix in stderr:\n%s", got)
		}
	})

	t.Run("bare runner.ErrUsage formats cleanly with --color never", func(t *testing.T) {
		var errOut bytes.Buffer
		handled, code := tryRunFastPath([]string{"run", "--color", "never"}, &errOut, func(_ []string) error {
			return runner.ErrUsage
		})
		if !handled || code != 2 {
			t.Fatalf("handled=%v code=%d, want true 2", handled, code)
		}
		got := errOut.String()
		if strings.Contains(got, "\x1b[") {
			t.Fatalf("unexpected ANSI escapes with --color never:\n%q", got)
		}
		if !strings.Contains(got, "solas run: missing target command") {
			t.Fatalf("unexpected stderr:\n%s", got)
		}
		if strings.Contains(got, "usage: solas run") {
			t.Fatalf("unexpected redundant usage prefix in stderr:\n%s", got)
		}
	})

	t.Run("non-run subcommand after leading --color is not fast-pathed", func(t *testing.T) {
		var errOut bytes.Buffer
		handled, code := tryRunFastPath([]string{"--color", "never", "version"}, &errOut, func(_ []string) error {
			t.Fatal("runFn should not be called")
			return nil
		})
		if handled || code != 0 {
			t.Fatalf("handled=%v code=%d, want false 0", handled, code)
		}
	})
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

	t.Run("leading color always with run --help", func(t *testing.T) {
		var out, errOut bytes.Buffer
		code := executeCLI([]string{"--color", "always", "run", "--help"}, &out, &errOut)
		if code != 0 {
			t.Fatalf("exit code = %d, want 0 (stderr: %s)", code, errOut.String())
		}
		got := out.String()
		if !strings.Contains(got, ansiBold+"Usage:"+ansiReset) {
			t.Errorf("expected styled Usage heading:\n%q", got)
		}
		if !strings.Contains(got, "--app-id APPID") {
			t.Errorf("unexpected run help:\n%s", got)
		}
	})

	t.Run("post-run color always with --help", func(t *testing.T) {
		var out, errOut bytes.Buffer
		code := executeCLI([]string{"run", "--color=always", "--help"}, &out, &errOut)
		if code != 0 {
			t.Fatalf("exit code = %d, want 0 (stderr: %s)", code, errOut.String())
		}
		if !strings.Contains(out.String(), ansiBold+"Usage:"+ansiReset) {
			t.Errorf("expected styled Usage heading:\n%q", out.String())
		}
	})

	t.Run("run with invalid color returns usage exit code", func(t *testing.T) {
		var out, errOut bytes.Buffer
		code := executeCLI([]string{"run", "--color=invalid", "--", "/bin/true"}, &out, &errOut)
		if code != 2 {
			t.Fatalf("exit code = %d, want 2 (stderr: %s)", code, errOut.String())
		}
		if !strings.Contains(errOut.String(), "invalid --color value") {
			t.Errorf("unexpected stderr:\n%s", errOut.String())
		}
	})

	t.Run("run missing command formats usage cleanly", func(t *testing.T) {
		var out, errOut bytes.Buffer
		code := executeCLI([]string{"run", "--color", "never"}, &out, &errOut)
		if code != 2 {
			t.Fatalf("exit code = %d, want 2 (stderr: %s)", code, errOut.String())
		}
		got := errOut.String()
		if !strings.Contains(got, "solas run: missing target command") {
			t.Errorf("unexpected stderr:\n%s", got)
		}
		if strings.Contains(got, "usage: solas run") {
			t.Errorf("unexpected redundant usage prefix:\n%s", got)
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

func TestEmptyJSONSlices(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", t.TempDir())

	t.Run("scan --json emits empty array", func(t *testing.T) {
		steamRoot := t.TempDir()
		backupDir := t.TempDir()
		var out, errOut bytes.Buffer
		code := executeCLI([]string{"scan", "--json", "--steam-root", steamRoot, "--backup-dir", backupDir}, &out, &errOut)
		if code != 0 {
			t.Fatalf("exit code = %d, want 0 (stderr: %s)", code, errOut.String())
		}
		if got := strings.TrimSpace(out.String()); got != "[]" {
			t.Fatalf("scan --json output = %q, want %q", got, "[]")
		}
		if errOut.Len() != 0 {
			t.Fatalf("unexpected stderr output: %q", errOut.String())
		}
	})

	t.Run("shaders list --installed --json emits empty packs array", func(t *testing.T) {
		shadersDir := t.TempDir()
		var out, errOut bytes.Buffer
		code := executeCLI([]string{"shaders", "list", "--installed", "--json", "--shaders-dir", shadersDir}, &out, &errOut)
		if code != 0 {
			t.Fatalf("exit code = %d, want 0 (stderr: %s)", code, errOut.String())
		}
		if !strings.Contains(out.String(), `"packs": []`) {
			t.Fatalf("expected empty packs array in JSON:\n%s", out.String())
		}
		if errOut.Len() != 0 {
			t.Fatalf("unexpected stderr output: %q", errOut.String())
		}
	})
}

func TestInvalidAppIDReturnsUsageExitCode(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", t.TempDir())

	commands := []string{"apply", "preview", "restore", "hook", "unhook"}
	badIDs := []string{"   ", "../bad"}
	for _, cmd := range commands {
		for _, badID := range badIDs {
			t.Run(cmd+"_"+badID, func(t *testing.T) {
				var out, errOut bytes.Buffer
				code := executeCLI([]string{cmd, badID}, &out, &errOut)
				if code != 2 {
					t.Fatalf("executeCLI(%s %q) exit code = %d, want 2 (stderr: %s)", cmd, badID, code, errOut.String())
				}
				wantHint := fmt.Sprintf("Run 'solas %s --help' for usage.", cmd)
				if !strings.Contains(errOut.String(), wantHint) {
					t.Errorf("stderr missing %q:\n%s", wantHint, errOut.String())
				}
			})
		}
	}
}

func TestShadersValidateAllBeforeMutating(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())

	t.Run("shaders remove validates all arguments before removing", func(t *testing.T) {
		shadersDir := t.TempDir()
		fxPath := filepath.Join(shadersDir, "Shaders", "SweetFX", "LiftGammaGain.fx")
		if err := os.MkdirAll(filepath.Dir(fxPath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(fxPath, []byte("// shader"), 0o644); err != nil {
			t.Fatal(err)
		}
		manifest := fetch.ShaderManifest{
			Version: 1,
			Packs: []fetch.InstalledShaderPack{
				{
					ID:    "SweetFX",
					Name:  "SweetFX",
					Files: []string{"Shaders/SweetFX/LiftGammaGain.fx"},
				},
			},
		}
		data, err := json.MarshalIndent(manifest, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(shadersDir, "installed.json"), data, 0o644); err != nil {
			t.Fatal(err)
		}

		var out, errOut bytes.Buffer
		code := executeCLI([]string{"shaders", "remove", "SweetFX", "does-not-exist", "--shaders-dir", shadersDir}, &out, &errOut)
		if code != 1 {
			t.Fatalf("exit code = %d, want 1 (stderr: %s)", code, errOut.String())
		}
		if !strings.Contains(errOut.String(), "does-not-exist") {
			t.Fatalf("unexpected stderr: %s", errOut.String())
		}
		if _, err := os.Stat(fxPath); err != nil {
			t.Fatalf("expected SweetFX shader file to remain intact after validation failure: %v", err)
		}
		installed, err := fetch.NewShaderStore(shadersDir).ListInstalled()
		if err != nil {
			t.Fatal(err)
		}
		if len(installed) != 1 || installed[0].ID != "SweetFX" {
			t.Fatalf("expected SweetFX to remain installed, got %+v", installed)
		}
	})

	t.Run("shaders install validates all arguments before installing", func(t *testing.T) {
		cacheHome := t.TempDir()
		t.Setenv("XDG_CACHE_HOME", cacheHome)

		now := time.Now().UTC()
		idx := catalog.Index{
			UpdatedAt: now,
			Sources: map[string]catalog.SourceState{
				"shader_packs": {UpdatedAt: now},
			},
			ShaderPacks: []catalog.ShaderPack{
				{
					ID:          "SweetFX",
					Name:        "SweetFX",
					DownloadURL: "https://example.invalid/sweetfx.zip",
				},
			},
		}
		catDir := filepath.Join(cacheHome, "solas")
		if err := os.MkdirAll(catDir, 0o755); err != nil {
			t.Fatal(err)
		}
		catBytes, err := json.MarshalIndent(idx, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(catDir, "catalog.json"), catBytes, 0o644); err != nil {
			t.Fatal(err)
		}

		shadersDir := t.TempDir()
		var out, errOut bytes.Buffer
		code := executeCLI([]string{"shaders", "install", "SweetFX", "typo-pack", "--shaders-dir", shadersDir}, &out, &errOut)
		if code != 1 {
			t.Fatalf("exit code = %d, want 1 (stderr: %s)", code, errOut.String())
		}
		if !strings.Contains(errOut.String(), `unknown shader pack "typo-pack"`) {
			t.Fatalf("expected unknown shader pack error before any install attempt, got:\n%s", errOut.String())
		}
	})
}

func TestCompleteColorMode(t *testing.T) {
	cases := []struct {
		prefix string
		want   []string
	}{
		{prefix: "", want: []string{"auto", "always", "never"}},
		{prefix: "a", want: []string{"auto", "always"}},
		{prefix: "al", want: []string{"always"}},
		{prefix: "N", want: []string{"never"}},
		{prefix: "z", want: nil},
	}

	for _, tc := range cases {
		items, _ := completeColorMode(nil, nil, tc.prefix)
		got := make([]string, 0, len(items))
		for _, item := range items {
			val, _, _ := strings.Cut(item, "\t")
			got = append(got, val)
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("completeColorMode(%q) = %q, want %q", tc.prefix, got, tc.want)
		}
	}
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
	row1 := stripANSI(lines[1])
	row2 := stripANSI(lines[2])
	before1, _, ok1 := strings.Cut(row1, "Applied")
	before2, _, ok2 := strings.Cut(row2, "-")
	if !ok1 || !ok2 {
		t.Fatalf("missing expected third column markers:\n%s", buf.String())
	}
	if got1, got2 := utf8.RuneCountInString(before1), utf8.RuneCountInString(before2); got1 != got2 {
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

		got, err := resolveGUIBinaryWithLibexec(solasBin, "", noLookPath)
		if err != nil {
			t.Fatalf("resolveGUIBinaryWithLibexec error: %v", err)
		}
		if got != guiBin {
			t.Fatalf("resolveGUIBinaryWithLibexec = %q, want %q", got, guiBin)
		}
	})

	t.Run("sibling beats configured libexecdir", func(t *testing.T) {
		root := t.TempDir()
		solasBin := filepath.Join(root, "bin", "solas")
		siblingGUI := filepath.Join(root, "bin", "solas-gui")
		customLibexec := filepath.Join(root, "custom-libexec")
		customGUI := filepath.Join(customLibexec, "solas-gui")
		makeExec(t, solasBin)
		makeExec(t, siblingGUI)
		makeExec(t, customGUI)

		got, err := resolveGUIBinaryWithLibexec(solasBin, customLibexec, noLookPath)
		if err != nil {
			t.Fatalf("resolveGUIBinaryWithLibexec error: %v", err)
		}
		if got != siblingGUI {
			t.Fatalf("resolveGUIBinaryWithLibexec = %q, want sibling %q", got, siblingGUI)
		}
	})

	t.Run("configured libexecdir beats fallback relative libexec", func(t *testing.T) {
		root := t.TempDir()
		solasBin := filepath.Join(root, "bin", "solas")
		fallbackGUI := filepath.Join(root, "libexec", "solas-gui")
		customLibexec := filepath.Join(root, "opt", "libexec")
		customGUI := filepath.Join(customLibexec, "solas-gui")
		makeExec(t, solasBin)
		makeExec(t, fallbackGUI)
		makeExec(t, customGUI)

		got, err := resolveGUIBinaryWithLibexec(solasBin, customLibexec, noLookPath)
		if err != nil {
			t.Fatalf("resolveGUIBinaryWithLibexec error: %v", err)
		}
		if got != customGUI {
			t.Fatalf("resolveGUIBinaryWithLibexec = %q, want custom %q", got, customGUI)
		}
	})

	t.Run("prefix libexec layout", func(t *testing.T) {
		root := t.TempDir()
		solasBin := filepath.Join(root, "bin", "solas")
		guiBin := filepath.Join(root, "libexec", "solas-gui")
		makeExec(t, solasBin)
		makeExec(t, guiBin)

		got, err := resolveGUIBinaryWithLibexec(solasBin, "", noLookPath)
		if err != nil {
			t.Fatalf("resolveGUIBinaryWithLibexec error: %v", err)
		}
		if got != guiBin {
			t.Fatalf("resolveGUIBinaryWithLibexec = %q, want %q", got, guiBin)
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

		got, err := resolveGUIBinaryWithLibexec(linkSolas, "", noLookPath)
		if err != nil {
			t.Fatalf("resolveGUIBinaryWithLibexec error: %v", err)
		}
		if got != guiBin {
			t.Fatalf("resolveGUIBinaryWithLibexec = %q, want %q", got, guiBin)
		}
	})

	t.Run("missing returns error", func(t *testing.T) {
		root := t.TempDir()
		solasBin := filepath.Join(root, "bin", "solas")
		makeExec(t, solasBin)

		if _, err := resolveGUIBinaryWithLibexec(solasBin, "", noLookPath); err == nil {
			t.Fatal("expected error when solas-gui is missing")
		}
	})
}
