package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

const guiBinaryName = "solas-gui"

// defaultLibexecDir may be set at build time via -ldflags "-X main.defaultLibexecDir=...".
var defaultLibexecDir string

func launchGUI() int {
	exePath, _ := os.Executable()
	errStyle := newStyle("auto", os.Stderr)
	guiBin, err := resolveGUIBinary(exePath, exec.LookPath)
	if err != nil {
		printCLIError(os.Stderr, "solas", err.Error(), false, errStyle)
		return 1
	}

	if err := syscall.Exec(guiBin, []string{guiBin}, os.Environ()); err != nil {
		printCLIError(os.Stderr, "solas", fmt.Sprintf("exec %s: %v", guiBin, err), false, errStyle)
		return 1
	}
	return 0
}

func resolveGUIBinary(exePath string, lookPath func(string) (string, error)) (string, error) {
	return resolveGUIBinaryWithLibexec(exePath, defaultLibexecDir, lookPath)
}

func resolveGUIBinaryWithLibexec(exePath, libexecDir string, lookPath func(string) (string, error)) (string, error) {
	var bases []string
	if exePath != "" {
		bases = append(bases, exePath)
		if resolved, err := filepath.EvalSymlinks(exePath); err == nil && resolved != "" && resolved != exePath {
			bases = append(bases, resolved)
		}
	}

	var candidates []string
	for _, base := range bases {
		candidates = append(candidates, filepath.Join(filepath.Dir(base), guiBinaryName))
	}
	if dir := strings.TrimSpace(libexecDir); dir != "" {
		candidates = append(candidates, filepath.Join(dir, guiBinaryName))
	}
	for _, base := range bases {
		dir := filepath.Dir(base)
		candidates = append(candidates,
			filepath.Join(dir, "..", "libexec", guiBinaryName),
			filepath.Join(dir, "..", "libexec", "solas", guiBinaryName),
			filepath.Join(dir, "..", "lib", "solas", guiBinaryName),
			filepath.Join(dir, "..", "lib64", "solas", guiBinaryName),
		)
	}

	seen := make(map[string]bool, len(candidates))
	for _, cand := range candidates {
		clean := filepath.Clean(cand)
		if seen[clean] {
			continue
		}
		seen[clean] = true
		if isExecutableFile(clean) {
			return clean, nil
		}
	}

	if lookPath != nil {
		if path, err := lookPath(guiBinaryName); err == nil && isExecutableFile(path) {
			return path, nil
		}
	}

	return "", fmt.Errorf("GUI binary %q not found next to solas, in ../libexec, or in PATH", guiBinaryName)
}

func isExecutableFile(path string) bool {
	fi, err := os.Stat(path)
	if err != nil || fi.IsDir() {
		return false
	}
	return fi.Mode().Perm()&0o111 != 0
}
