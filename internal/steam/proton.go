package steam

import (
	"os"
	"path/filepath"
	"strings"
)

// knownToolAppIDs lists non-game Steam tools and runtimes that live in steamapps.
var knownToolAppIDs = map[string]bool{
	"228980":  true, // Steamworks Common Redistributables
	"250820":  true, // SteamVR
	"1070560": true, // Steam Linux Runtime 1.0 (scout)
	"1391110": true, // Steam Linux Runtime 2.0 (soldier)
	"1628350": true, // Steam Linux Runtime 3.0 (sniper)
}

func resolveCompatData(libraryPath, steamRoot, steamRootCanonical, appID string) (prefixPath, protonVersion string) {
	candidates := []string{
		filepath.Join(libraryPath, "steamapps", "compatdata", appID),
	}
	if steamRoot != "" && steamRootCanonical != libraryPath {
		candidates = append(candidates, filepath.Join(steamRoot, "steamapps", "compatdata", appID))
	}

	for _, compatDir := range candidates {
		pfx := filepath.Join(compatDir, "pfx")
		if isDir(pfx) {
			prefixPath = pfx
			if raw, err := os.ReadFile(filepath.Join(compatDir, "version")); err == nil {
				protonVersion = strings.TrimSpace(string(raw))
			}
			return prefixPath, protonVersion
		}
	}

	return "", ""
}

func isSteamTool(appID, name, installDir string) bool {
	if knownToolAppIDs[appID] {
		return true
	}

	lowerName := strings.ToLower(strings.TrimSpace(name))
	lowerDir := strings.ToLower(strings.TrimSpace(installDir))

	switch {
	case isProtonRuntimeName(lowerName), isProtonRuntimeName(lowerDir):
		return true
	case strings.HasPrefix(lowerName, "steam linux runtime"):
		return true
	case lowerName == "steamworks common redistributables":
		return true
	}

	return false
}

func isProtonRuntimeName(lower string) bool {
	if lower == "proton" || strings.HasPrefix(lower, "proton-") || strings.HasPrefix(lower, "proton -") || strings.HasPrefix(lower, "ge-proton") {
		return true
	}
	rest, ok := strings.CutPrefix(lower, "proton ")
	if !ok || rest == "" {
		return false
	}
	if rest[0] >= '0' && rest[0] <= '9' {
		return true
	}
	firstWord, _, _ := strings.Cut(rest, " ")
	switch firstWord {
	case "experimental", "hotfix", "next", "easyanticheat", "battleye", "ge", "cachyos", "sniper":
		return true
	}
	return false
}
