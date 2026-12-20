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

type libraryCacheIndex struct {
	cacheDir  string
	appDirs   map[string]bool
	flatFiles map[string]bool
	exists    bool
}

// newLibraryCacheIndex scans <steamRoot>/appcache/librarycache once so ScanRoots can
// resolve artwork for all games without probing up to 12 legacy paths via os.Stat per game.
func newLibraryCacheIndex(steamRoot string) *libraryCacheIndex {
	if steamRoot == "" {
		return &libraryCacheIndex{}
	}
	cacheDir := filepath.Join(steamRoot, "appcache", "librarycache")
	entries, err := os.ReadDir(cacheDir)
	if err != nil {
		return &libraryCacheIndex{cacheDir: cacheDir}
	}

	appDirs := make(map[string]bool)
	flatFiles := make(map[string]bool, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() {
			appDirs[name] = true
			continue
		}
		if entry.Type()&os.ModeSymlink != 0 {
			if fi, statErr := os.Stat(filepath.Join(cacheDir, name)); statErr == nil {
				if fi.IsDir() {
					appDirs[name] = true
				} else {
					flatFiles[name] = true
				}
			}
			continue
		}
		flatFiles[name] = true
	}

	return &libraryCacheIndex{
		cacheDir:  cacheDir,
		appDirs:   appDirs,
		flatFiles: flatFiles,
		exists:    true,
	}
}

func (idx *libraryCacheIndex) findArtwork(appID string) Artwork {
	if idx == nil || !idx.exists || appID == "" {
		return Artwork{}
	}
	appDir := filepath.Join(idx.cacheDir, appID)
	var (
		directFiles map[string]bool
		subdirs     []artworkDirIndex
	)
	if idx.appDirs[appID] {
		directFiles, subdirs = readArtworkAppDir(appDir)
	}
	return Artwork{
		Capsule: resolveArtworkSlot(idx.cacheDir, appDir, appID, directFiles, subdirs, idx.flatFiles, capsuleCandidates),
		Hero:    resolveArtworkSlot(idx.cacheDir, appDir, appID, directFiles, subdirs, idx.flatFiles, heroCandidates),
		Logo:    resolveArtworkSlot(idx.cacheDir, appDir, appID, directFiles, subdirs, idx.flatFiles, logoCandidates),
	}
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
	directFiles, subdirs := readArtworkAppDir(appDir)

	return Artwork{
		Capsule: resolveArtworkSlot(cacheDir, appDir, appID, directFiles, subdirs, nil, capsuleCandidates),
		Hero:    resolveArtworkSlot(cacheDir, appDir, appID, directFiles, subdirs, nil, heroCandidates),
		Logo:    resolveArtworkSlot(cacheDir, appDir, appID, directFiles, subdirs, nil, logoCandidates),
	}
}

func readArtworkAppDir(appDir string) (map[string]bool, []artworkDirIndex) {
	entries, err := os.ReadDir(appDir)
	if err != nil {
		return nil, nil
	}
	directFiles := make(map[string]bool, len(entries))
	var subdirs []artworkDirIndex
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
	return directFiles, subdirs
}

func resolveArtworkSlot(cacheDir, appDir, appID string, directFiles map[string]bool, subdirs []artworkDirIndex, flatFiles map[string]bool, candidates []string) string {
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
		flatName := appID + "_" + name
		if flatFiles != nil {
			if flatFiles[flatName] {
				return filepath.Join(cacheDir, flatName)
			}
			continue
		}
		p := filepath.Join(cacheDir, flatName)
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
