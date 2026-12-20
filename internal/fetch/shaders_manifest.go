package fetch

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/phergul/solas/internal/safeio"
)

// ManifestPath returns the path to the shader packs manifest (<Dir>/installed.json).
func (s *ShaderStore) ManifestPath() string {
	return filepath.Join(s.Dir, shaderManifestFilename)
}

// LoadManifest reads installed.json from disk, returning an empty manifest when absent.
func (s *ShaderStore) LoadManifest() (ShaderManifest, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loadManifestLocked()
}

// ListInstalled returns all installed shader packs sorted by name.
func (s *ShaderStore) ListInstalled() ([]InstalledShaderPack, error) {
	m, err := s.LoadManifest()
	if err != nil {
		return nil, err
	}
	packs := slices.Clone(m.Packs)
	slices.SortFunc(packs, func(a, b InstalledShaderPack) int {
		return cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return packs, nil
}

func (s *ShaderStore) lockStore() func() {
	lockPath := filepath.Join(s.Dir, ".solas-shaders.lock")
	unlock, lockErr := safeio.AcquireFileLock(lockPath)
	if lockErr != nil {
		slog.Warn("failed to acquire shader store lock; continuing unlocked", "path", lockPath, "err", lockErr)
		return func() {}
	}
	return unlock
}

func (s *ShaderStore) loadManifestLocked() (ShaderManifest, error) {
	p := s.ManifestPath()
	raw, err := os.ReadFile(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ShaderManifest{Version: shaderManifestVersion}, nil
		}
		return ShaderManifest{}, fmt.Errorf("read shader manifest %s: %w", p, err)
	}
	var m ShaderManifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return ShaderManifest{}, fmt.Errorf("parse shader manifest %s: %w", p, err)
	}
	if m.Version == 0 {
		m.Version = shaderManifestVersion
	}
	return m, nil
}

func (s *ShaderStore) saveManifestLocked(m ShaderManifest) error {
	m.Version = shaderManifestVersion
	if err := safeio.WriteJSONAtomic(s.ManifestPath(), m, 0o644); err != nil {
		return fmt.Errorf("write shader manifest: %w", err)
	}
	return nil
}

func (s *ShaderStore) allFilesPresent(files []string) bool {
	if len(files) == 0 {
		return false
	}
	safeCheck := newSafeDirChecker(s.Dir)
	for _, rel := range files {
		if !safeCheck.isSafe(rel) {
			return false
		}
		fi, err := os.Stat(filepath.Join(s.Dir, filepath.FromSlash(rel)))
		if err != nil || fi.IsDir() {
			return false
		}
	}
	return true
}

func (s *ShaderStore) removeRelativeFiles(files []string) int {
	removed := 0
	shadersRoot := filepath.Clean(filepath.Join(s.Dir, "Shaders"))
	texturesRoot := filepath.Clean(filepath.Join(s.Dir, "Textures"))
	safeCheck := newSafeDirChecker(s.Dir)

	for _, rel := range files {
		if !safeCheck.isSafe(rel) {
			continue
		}
		full := filepath.Join(s.Dir, filepath.FromSlash(rel))
		if err := os.Remove(full); err == nil {
			removed++
			pruneEmptyParents(filepath.Dir(full), shadersRoot, texturesRoot)
		}
	}
	return removed
}

func (s *ShaderStore) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func ownedByOtherPacks(packs []InstalledShaderPack, excludeID string) map[string]bool {
	owned := make(map[string]bool)
	for _, p := range packs {
		if strings.EqualFold(p.ID, excludeID) {
			continue
		}
		for _, f := range p.Files {
			owned[f] = true
		}
	}
	return owned
}
