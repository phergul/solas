package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

const guiBinaryName = "solas-gui"

func launchGUI() int {
	exePath, _ := os.Executable()
	guiBin, err := resolveGUIBinary(exePath, exec.LookPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "solas: %v\n", err)
		return 1
	}

	if err := syscall.Exec(guiBin, []string{guiBin}, os.Environ()); err != nil {
		fmt.Fprintf(os.Stderr, "solas: exec %s: %v\n", guiBin, err)
		return 1
	}
	return 0
}

func resolveGUIBinary(exePath string, lookPath func(string) (string, error)) (string, error) {
	var bases []string
	if exePath != "" {
		bases = append(bases, exePath)
		if resolved, err := filepath.EvalSymlinks(exePath); err == nil && resolved != "" && resolved != exePath {
			bases = append(bases, resolved)
		}
	}

	seen := make(map[string]bool)
	for _, base := range bases {
		dir := filepath.Dir(base)
		candidates := []string{
			filepath.Join(dir, guiBinaryName),
			filepath.Join(dir, "..", "libexec", guiBinaryName),
			filepath.Join(dir, "..", "libexec", "solas", guiBinaryName),
			filepath.Join(dir, "..", "lib", "solas", guiBinaryName),
			filepath.Join(dir, "..", "lib64", "solas", guiBinaryName),
		}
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
