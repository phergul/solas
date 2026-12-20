package safeio

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// XDGConfigHome returns $XDG_CONFIG_HOME (when absolute) or ~/.config.
func XDGConfigHome() (string, error) {
	return xdgDir("XDG_CONFIG_HOME", ".config")
}

// XDGDataHome returns $XDG_DATA_HOME (when absolute) or ~/.local/share.
func XDGDataHome() (string, error) {
	return xdgDir("XDG_DATA_HOME", ".local", "share")
}

// XDGCacheHome returns $XDG_CACHE_HOME (when absolute) or ~/.cache.
func XDGCacheHome() (string, error) {
	return xdgDir("XDG_CACHE_HOME", ".cache")
}

// XDGStateHome returns $XDG_STATE_HOME (when absolute) or ~/.local/state.
func XDGStateHome() (string, error) {
	return xdgDir("XDG_STATE_HOME", ".local", "state")
}

func xdgDir(envVar string, fallback ...string) (string, error) {
	if xdg := strings.TrimSpace(os.Getenv(envVar)); xdg != "" && filepath.IsAbs(xdg) {
		return filepath.Clean(xdg), nil
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return "", fmt.Errorf("resolve user home directory: %w", err)
	}
	parts := make([]string, 0, 1+len(fallback))
	parts = append(parts, home)
	parts = append(parts, fallback...)
	return filepath.Join(parts...), nil
}
