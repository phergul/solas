package main

import (
	"runtime/debug"
	"strings"
)

// version is injected at build time via -ldflags "-X main.version=<version>".
var version string

// resolvedVersion returns the injected version, falling back to the Go module
// build info (VCS tag or pseudo-version) and finally "dev".
func resolvedVersion() string {
	if v := strings.TrimSpace(version); v != "" {
		return strings.TrimPrefix(v, "v")
	}
	if bi, ok := debug.ReadBuildInfo(); ok {
		if v := bi.Main.Version; v != "" && v != "(devel)" {
			return strings.TrimPrefix(v, "v")
		}
	}
	return "dev"
}
