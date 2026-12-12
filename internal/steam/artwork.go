package steam

import (
	"os"
	"path/filepath"
	"sort"
)

// Artwork holds resolved paths to cached Steam library artwork files.
type Artwork struct {
	Capsule string
	Hero    string
	Logo    string
}

var (
	capsuleCandidates = []string{
		"library_600x900.jpg",
		"library_600x900.png",
		"library_capsule.jpg",
		"library_capsule.png",
		"library_header.jpg",
		"library_header.png",
		"header.jpg",
		"header.png",
	}
	heroCandidates = []string{
		"library_hero.jpg",
		"library_hero.png",
	}
	logoCandidates = []string{
		"logo.png",
		"logo.jpg",
	}
)

// FindArtwork locates cached capsule, hero, and logo images for appID under steamRoot.
// Checks <root>/appcache/librarycache/<appid>/<file>, hashed subdirectories
// <root>/appcache/librarycache/<appid>/*/<file>, and legacy flat <appid>_<file>.
func FindArtwork(steamRoot, appID string) Artwork {
	if steamRoot == "" || appID == "" {
		return Artwork{}
	}

	cacheDir := filepath.Join(steamRoot, "appcache", "librarycache")
	appDir := filepath.Join(cacheDir, appID)

	var subdirs []string
	if entries, err := os.ReadDir(appDir); err == nil {
		for _, entry := range entries {
			if entry.IsDir() {
				subdirs = append(subdirs, filepath.Join(appDir, entry.Name()))
			}
		}
		sort.Strings(subdirs)
	}

	return Artwork{
		Capsule: resolveArtworkSlot(cacheDir, appDir, appID, subdirs, capsuleCandidates),
		Hero:    resolveArtworkSlot(cacheDir, appDir, appID, subdirs, heroCandidates),
		Logo:    resolveArtworkSlot(cacheDir, appDir, appID, subdirs, logoCandidates),
	}
}

func resolveArtworkSlot(cacheDir, appDir, appID string, subdirs, candidates []string) string {
	// 1. Direct under <cacheDir>/<appID>/<file>
	for _, name := range candidates {
		p := filepath.Join(appDir, name)
		if isRegularFile(p) {
			return p
		}
	}

	// 2. Inside hashed subdirectories <cacheDir>/<appID>/*/<file>
	for _, name := range candidates {
		for _, sub := range subdirs {
			p := filepath.Join(sub, name)
			if isRegularFile(p) {
				return p
			}
		}
	}

	// 3. Legacy flat naming <cacheDir>/<appID>_<file>
	for _, name := range candidates {
		p := filepath.Join(cacheDir, appID+"_"+name)
		if isRegularFile(p) {
			return p
		}
	}

	return ""
}

func isRegularFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}
