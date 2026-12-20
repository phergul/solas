package steam

import (
	"cmp"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// InstallType identifies how Steam is installed on the host.
type InstallType string

const (
	InstallNative  InstallType = "Native"
	InstallFlatpak InstallType = "Flatpak"
	InstallSnap    InstallType = "Snap"
)

// Root describes a discovered Steam installation root directory.
type Root struct {
	Path string
	Type InstallType
}

// Game holds read-only Steam library metadata for an installed game.
type Game struct {
	AppID           string
	Name            string
	InstallDir      string
	LibraryPath     string
	SteamRoot       string
	PrefixPath      string
	ProtonVersion   string
	LaunchOptions   string
	LocalConfigPath string
	SizeOnDisk      int64
	Artwork         Artwork
}

// knownToolAppIDs lists non-game Steam tools and runtimes that live in steamapps.
var knownToolAppIDs = map[string]bool{
	"228980":  true, // Steamworks Common Redistributables
	"250820":  true, // SteamVR
	"1070560": true, // Steam Linux Runtime 1.0 (scout)
	"1391110": true, // Steam Linux Runtime 2.0 (soldier)
	"1628350": true, // Steam Linux Runtime 3.0 (sniper)
}

// DiscoverRoots locates native and Flatpak Steam installations for the current user.
func DiscoverRoots() []Root {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return nil
	}
	return DiscoverRootsFromHome(home, os.Getenv("XDG_DATA_HOME"))
}

// DiscoverRootsFromHome locates Steam roots relative to home and optional xdgDataHome.
func DiscoverRootsFromHome(home, xdgDataHome string) []Root {
	var candidates []Root

	if xdgDataHome = strings.TrimSpace(xdgDataHome); xdgDataHome != "" && filepath.IsAbs(xdgDataHome) {
		candidates = append(candidates, Root{
			Path: filepath.Join(xdgDataHome, "Steam"),
			Type: InstallNative,
		})
	}

	candidates = append(candidates,
		Root{Path: filepath.Join(home, ".local", "share", "Steam"), Type: InstallNative},
		Root{Path: filepath.Join(home, ".steam", "steam"), Type: InstallNative},
		Root{Path: filepath.Join(home, ".steam", "root"), Type: InstallNative},
		Root{Path: filepath.Join(home, ".var", "app", "com.valvesoftware.Steam", ".local", "share", "Steam"), Type: InstallFlatpak},
		Root{Path: filepath.Join(home, "snap", "steam", "common", ".local", "share", "Steam"), Type: InstallSnap},
		Root{Path: filepath.Join(home, "snap", "steam", "common", ".steam", "steam"), Type: InstallSnap},
	)

	var roots []Root
	seen := make(map[string]struct{})

	for _, c := range candidates {
		if !isDir(filepath.Join(c.Path, "steamapps")) {
			continue
		}
		canonical := canonicalPath(c.Path)
		if _, exists := seen[canonical]; exists {
			continue
		}
		seen[canonical] = struct{}{}

		roots = append(roots, Root{
			Path: canonical,
			Type: detectInstallType(canonical, c.Type),
		})
	}

	return roots
}

func detectInstallType(canonical string, fallback InstallType) InstallType {
	if strings.Contains(canonical, filepath.Join(".var", "app", "com.valvesoftware.Steam")) {
		return InstallFlatpak
	}
	if strings.Contains(canonical, filepath.Join("snap", "steam", "common")) {
		return InstallSnap
	}
	return fallback
}

// Scan discovers all Steam installations on the host and returns all installed games.
func Scan() ([]Game, error) {
	roots := DiscoverRoots()
	if len(roots) == 0 {
		return nil, nil
	}
	return ScanRoots(roots)
}

// ScanRoot scans a single explicit Steam root directory and its configured libraries.
func ScanRoot(rootPath string) ([]Game, error) {
	canonical := canonicalPath(rootPath)
	return ScanRoots([]Root{{Path: canonical, Type: detectInstallType(canonical, InstallNative)}})
}

// ScanRoots scans the provided Steam roots and returns deduplicated, sorted games.
func ScanRoots(roots []Root) ([]Game, error) {
	var (
		games   []Game
		seenApp = make(map[string]struct{})
	)

	for _, root := range roots {
		rootCanonical := canonicalPath(root.Path)
		launchOptsByApp, defaultLocalCfgPath := readAllLaunchOptions(root.Path)
		libs := resolveLibraries(root.Path)
		for _, lib := range libs {
			steamappsDir := filepath.Join(lib, "steamapps")
			entries, err := os.ReadDir(steamappsDir)
			if err != nil {
				continue
			}
			var matches []string
			for _, entry := range entries {
				if entry.IsDir() {
					continue
				}
				name := entry.Name()
				if strings.HasPrefix(name, "appmanifest_") && strings.HasSuffix(name, ".acf") {
					matches = append(matches, filepath.Join(steamappsDir, name))
				}
			}

			for _, acfPath := range matches {
				manifest, err := ParseAppManifest(acfPath)
				if err != nil {
					continue
				}
				// Steam StateFlags bit 4 (StateFullyInstalled) marks an installed game.
				if manifest.HasStateFlags && manifest.StateFlags&4 == 0 {
					continue
				}
				if isSteamTool(manifest.AppID, manifest.Name, manifest.InstallDir) {
					continue
				}
				if _, exists := seenApp[manifest.AppID]; exists {
					continue
				}

				installPath, ok := resolveSafeInstallPath(steamappsDir, manifest.InstallDir)
				if !ok || !isDir(installPath) {
					continue
				}

				prefixPath, protonVersion := resolveCompatData(lib, root.Path, rootCanonical, manifest.AppID)
				launchOpts := ""
				localCfgPath := defaultLocalCfgPath
				if entry, ok := launchOptsByApp[manifest.AppID]; ok {
					launchOpts = entry.options
					localCfgPath = entry.vdfPath
				}

				seenApp[manifest.AppID] = struct{}{}
				games = append(games, Game{
					AppID:           manifest.AppID,
					Name:            manifest.Name,
					InstallDir:      installPath,
					LibraryPath:     lib,
					SteamRoot:       root.Path,
					PrefixPath:      prefixPath,
					ProtonVersion:   protonVersion,
					LaunchOptions:   launchOpts,
					LocalConfigPath: localCfgPath,
					SizeOnDisk:      manifest.SizeOnDisk,
					Artwork:         FindArtwork(root.Path, manifest.AppID),
				})
			}
		}
	}

	slices.SortFunc(games, func(a, b Game) int {
		if c := cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); c != 0 {
			return c
		}
		return cmp.Compare(a.AppID, b.AppID)
	})

	return games, nil
}

func resolveLibraries(rootPath string) []string {
	var (
		libs []string
		seen = make(map[string]struct{})
	)

	add := func(p string) {
		if !isDir(filepath.Join(p, "steamapps")) {
			return
		}
		canonical := canonicalPath(p)
		if _, exists := seen[canonical]; exists {
			return
		}
		seen[canonical] = struct{}{}
		libs = append(libs, canonical)
	}

	add(rootPath)

	vdfPath := filepath.Join(rootPath, "steamapps", "libraryfolders.vdf")
	if parsedLibs, err := ParseLibraryFolders(vdfPath); err == nil {
		for _, lib := range parsedLibs {
			add(lib)
		}
	}

	return libs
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

func canonicalPath(path string) string {
	cleaned := filepath.Clean(path)
	if resolved, err := filepath.EvalSymlinks(cleaned); err == nil {
		return resolved
	}
	return cleaned
}

func resolveSafeInstallPath(steamappsDir, installDir string) (string, bool) {
	trimmed := strings.TrimSpace(installDir)
	if trimmed == "" || filepath.IsAbs(trimmed) || strings.ContainsAny(trimmed, "\\\x00") {
		return "", false
	}
	commonDir := filepath.Clean(filepath.Join(steamappsDir, "common"))
	installPath := filepath.Clean(filepath.Join(commonDir, trimmed))
	rel, err := filepath.Rel(commonDir, installPath)
	if err != nil || rel == "" || rel == "." || rel == ".." ||
		strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", false
	}
	return installPath, true
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}
