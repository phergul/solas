package steam

import (
	"os"
	"path/filepath"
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

type artworkDirIndex struct {
	path  string
	files map[string]bool
}

// FindArtwork locates cached capsule, hero, and logo images for appID under steamRoot.
// Checks <root>/appcache/librarycache/<appid>/<file>, hashed subdirectories
// <root>/appcache/librarycache/<appid>/*/<file>, and legacy flat <appid>_<file>.
func FindArtwork(steamRoot, appID string) Artwork {
	if steamRoot == "" || appID == "" {
		return Artwork{}
	}

	cacheDir := filepath.Join(steamRoot, "appcache", "librarycache")
	appDir := filepath.Join(cacheDir, appID)

	var (
		directFiles map[string]bool
		subdirs     []artworkDirIndex
	)
	if entries, err := os.ReadDir(appDir); err == nil {
		directFiles = make(map[string]bool, len(entries))
		for _, entry := range entries {
			name := entry.Name()
			if entry.IsDir() {
				subdirs = append(subdirs, artworkDirIndex{path: filepath.Join(appDir, name)})
				continue
			}
			if entry.Type()&os.ModeSymlink != 0 {
				if isRegularFile(filepath.Join(appDir, name)) {
					directFiles[name] = true
				}
				continue
			}
			directFiles[name] = true
		}
	}

	return Artwork{
		Capsule: resolveArtworkSlot(cacheDir, appDir, appID, directFiles, subdirs, capsuleCandidates),
		Hero:    resolveArtworkSlot(cacheDir, appDir, appID, directFiles, subdirs, heroCandidates),
		Logo:    resolveArtworkSlot(cacheDir, appDir, appID, directFiles, subdirs, logoCandidates),
	}
}

func resolveArtworkSlot(cacheDir, appDir, appID string, directFiles map[string]bool, subdirs []artworkDirIndex, candidates []string) string {
	// 1. Direct under <cacheDir>/<appID>/<file>
	for _, name := range candidates {
		if directFiles[name] {
			return filepath.Join(appDir, name)
		}
	}

	// 2. Inside hashed subdirectories <cacheDir>/<appID>/*/<file>
	for _, name := range candidates {
		for i := range subdirs {
			if subdirs[i].files == nil {
				subdirs[i].files = listRegularFiles(subdirs[i].path)
			}
			if subdirs[i].files[name] {
				return filepath.Join(subdirs[i].path, name)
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

func listRegularFiles(dir string) map[string]bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return map[string]bool{}
	}
	files := make(map[string]bool, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if entry.Type()&os.ModeSymlink != 0 {
			if !isRegularFile(filepath.Join(dir, name)) {
				continue
			}
		}
		files[name] = true
	}
	return files
}

func isRegularFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}
