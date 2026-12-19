package app

import (
	"runtime/debug"
	"strings"
)

// Version is injected at build time via -ldflags "-X github.com/phergul/solas/internal/app.Version=<version>".
var Version string

// ResolvedVersion returns the injected version, falling back to the Go module
// build info (VCS tag or pseudo-version) and finally "dev".
func ResolvedVersion() string {
	if v := strings.TrimSpace(Version); v != "" {
		return strings.TrimPrefix(v, "v")
	}
	if bi, ok := debug.ReadBuildInfo(); ok {
		if v := bi.Main.Version; v != "" && v != "(devel)" {
			return strings.TrimPrefix(v, "v")
		}
	}
	return "dev"
}
