package main

import (
	"errors"
	"flag"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestReorderFlagsFirstWithDoubleDash(t *testing.T) {
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	fs.Bool("json", false, "")
	fs.String("steam-root", "", "")

	args := []string{"1091500", "--json", "--steam-root", "/steam", "--", "--literal-flag", "extra"}
	got := reorderFlagsFirst(args, fs)
	want := []string{"--json", "--steam-root", "/steam", "--", "1091500", "--literal-flag", "extra"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("reorderFlagsFirst = %q, want %q", got, want)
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
