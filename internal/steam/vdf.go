package steam

import (
	"cmp"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/andygrunwald/vdf"
)

// AppManifest holds the read-only metadata parsed from an appmanifest_<appid>.acf file.
type AppManifest struct {
	AppID         string
	Name          string
	InstallDir    string
	SizeOnDisk    int64
	StateFlags    int
	HasStateFlags bool
	LastUpdated   int64
}

// ParseLibraryFolders reads a Steam libraryfolders.vdf file and returns the configured library paths.
func ParseLibraryFolders(path string) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return ParseLibraryFoldersReader(f)
}

// ParseLibraryFoldersReader parses libraryfolders.vdf content from r.
func ParseLibraryFoldersReader(r io.Reader) ([]string, error) {
	parsed, err := vdf.NewParser(r).Parse()
	if err != nil {
		return nil, fmt.Errorf("parse libraryfolders.vdf: %w", err)
	}

	section, ok := lookupMapCI(parsed, "libraryfolders")
	if !ok {
		return nil, fmt.Errorf("libraryfolders section not found")
	}

	// Sort keys so the returned slice order is deterministic.
	keys := slices.Collect(maps.Keys(section))
	slices.SortFunc(keys, func(a, b string) int {
		na, erra := strconv.Atoi(a)
		nb, errb := strconv.Atoi(b)
		if erra == nil && errb == nil {
			return cmp.Compare(na, nb)
		}
		return cmp.Compare(a, b)
	})

	var paths []string
	seen := make(map[string]struct{})
	for _, k := range keys {
		raw := section[k]
		var libPath string

		switch v := raw.(type) {
		case map[string]any:
			// Modern format: "0" { "path" "/path/to/library" ... }
			libPath = lookupStringCI(v, "path")
		case string:
			// Legacy format: "1" "/path/to/library"
			if isDigits(k) {
				libPath = v
			}
		}

		libPath = strings.TrimSpace(libPath)
		if libPath == "" {
			continue
		}
		cleaned := filepath.Clean(libPath)
		if _, exists := seen[cleaned]; exists {
			continue
		}
		seen[cleaned] = struct{}{}
		paths = append(paths, cleaned)
	}

	return paths, nil
}

// ParseAppManifest reads a Steam appmanifest_<appid>.acf file.
func ParseAppManifest(path string) (AppManifest, error) {
	f, err := os.Open(path)
	if err != nil {
		return AppManifest{}, err
	}
	defer f.Close()
	return ParseAppManifestReader(f)
}

// ParseAppManifestReader parses appmanifest_<appid>.acf content from r.
func ParseAppManifestReader(r io.Reader) (AppManifest, error) {
	parsed, err := vdf.NewParser(r).Parse()
	if err != nil {
		return AppManifest{}, fmt.Errorf("parse appmanifest: %w", err)
	}

	state, ok := lookupMapCI(parsed, "AppState")
	if !ok {
		return AppManifest{}, fmt.Errorf("AppState section not found")
	}

	stateFlagsRaw := strings.TrimSpace(lookupStringCI(state, "StateFlags"))
	manifest := AppManifest{
		AppID:         strings.TrimSpace(lookupStringCI(state, "appid")),
		Name:          strings.TrimSpace(lookupStringCI(state, "name")),
		InstallDir:    strings.TrimSpace(lookupStringCI(state, "installdir")),
		SizeOnDisk:    parseInt64(lookupStringCI(state, "SizeOnDisk")),
		StateFlags:    int(parseInt64(stateFlagsRaw)),
		HasStateFlags: stateFlagsRaw != "",
		LastUpdated:   parseInt64(lookupStringCI(state, "LastUpdated")),
	}

	if manifest.AppID == "" {
		return AppManifest{}, fmt.Errorf("appmanifest missing appid")
	}
	if manifest.InstallDir == "" {
		return AppManifest{}, fmt.Errorf("appmanifest %s missing installdir", manifest.AppID)
	}
	if manifest.Name == "" {
		manifest.Name = manifest.InstallDir
	}

	return manifest, nil
}

func lookupMapCI(m map[string]any, key string) (map[string]any, bool) {
	for k, v := range m {
		if strings.EqualFold(k, key) {
			if sub, ok := v.(map[string]any); ok {
				return sub, true
			}
		}
	}
	return nil, false
}

func lookupStringCI(m map[string]any, key string) string {
	for k, v := range m {
		if strings.EqualFold(k, key) {
			if s, ok := v.(string); ok {
				return s
			}
		}
	}
	return ""
}

func parseInt64(s string) int64 {
	v, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	if err != nil {
		return 0
	}
	return v
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}
