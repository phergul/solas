package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/phergul/solas/internal/safeio"
)

// Store manages per-game JSON config files under a Solas XDG config root.
type Store struct {
	BaseDir string
}

// DefaultBaseDir returns ~/.config/solas (respecting XDG_CONFIG_HOME).
func DefaultBaseDir() (string, error) {
	base, err := safeio.XDGConfigHome()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "solas"), nil
}

// DefaultStore opens a Store rooted at the user's XDG config directory.
func DefaultStore() (*Store, error) {
	base, err := DefaultBaseDir()
	if err != nil {
		return nil, err
	}
	return NewStore(base), nil
}

// NewStore creates a Store rooted at baseDir (configs live in <baseDir>/games/<appid>.json).
func NewStore(baseDir string) *Store {
	return &Store{BaseDir: filepath.Clean(baseDir)}
}

// GamesDir returns the directory containing per-game JSON files.
func (s *Store) GamesDir() string {
	return filepath.Join(s.BaseDir, "games")
}

// GamePath returns the validated config file path for appID.
func (s *Store) GamePath(appID string) (string, error) {
	id, err := safeio.ValidateAppID(appID)
	if err != nil {
		return "", err
	}
	return filepath.Join(s.GamesDir(), id+".json"), nil
}

// Load reads a game's configuration from disk.
// When no config file exists, it returns (DefaultGameConfig(appID), false, nil).
func (s *Store) Load(appID string) (GameConfig, bool, error) {
	id, err := safeio.ValidateAppID(appID)
	if err != nil {
		return GameConfig{}, false, err
	}
	path := filepath.Join(s.GamesDir(), id+".json")

	var cfg GameConfig
	exists, err := safeio.ReadJSON(path, &cfg)
	if err != nil {
		return GameConfig{}, false, fmt.Errorf("load game config %s: %w", path, err)
	}
	if !exists {
		return DefaultGameConfig(id), false, nil
	}
	// Always bind AppID to the validated filename ID to prevent mismatched app_id spoofing.
	cfg.AppID = id
	cfg.Normalize()
	return cfg, true, nil
}

// Save atomically writes a game's configuration to <baseDir>/games/<appid>.json.
func (s *Store) Save(cfg GameConfig) error {
	cfg.Normalize()
	path, err := s.GamePath(cfg.AppID)
	if err != nil {
		return err
	}
	if err := safeio.WriteJSONAtomic(path, cfg, 0o644); err != nil {
		return fmt.Errorf("save game config %s: %w", cfg.AppID, err)
	}
	return nil
}

// Delete removes a game's configuration file. Deleting a missing file succeeds.
func (s *Store) Delete(appID string) error {
	path, err := s.GamePath(appID)
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("delete game config %s: %w", path, err)
	}
	return nil
}

// LoadConfigured returns all saved non-default per-game configurations keyed by AppID.
func (s *Store) LoadConfigured() (map[string]GameConfig, error) {
	entries, err := os.ReadDir(s.GamesDir())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("read games config directory %s: %w", s.GamesDir(), err)
	}
	out := make(map[string]GameConfig, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		id, ok := strings.CutSuffix(entry.Name(), ".json")
		if !ok || id == "" {
			continue
		}
		cfg, exists, loadErr := s.Load(id)
		if loadErr != nil || !exists || cfg.IsDefault() {
			continue
		}
		out[cfg.AppID] = cfg
	}
	return out, nil
}

// ConfiguredAppIDs returns the set of AppIDs with a saved non-default configuration.
func (s *Store) ConfiguredAppIDs() (map[string]bool, error) {
	cfgs, err := s.LoadConfigured()
	if err != nil || len(cfgs) == 0 {
		return nil, err
	}
	out := make(map[string]bool, len(cfgs))
	for id := range cfgs {
		out[id] = true
	}
	return out, nil
}

// Load reads appID's config from the default XDG store.
func Load(appID string) (GameConfig, bool, error) {
	s, err := DefaultStore()
	if err != nil {
		return GameConfig{}, false, err
	}
	return s.Load(appID)
}

// Save writes cfg to the default XDG store.
func Save(cfg GameConfig) error {
	s, err := DefaultStore()
	if err != nil {
		return err
	}
	return s.Save(cfg)
}

// Delete removes appID's config from the default XDG store.
func Delete(appID string) error {
	s, err := DefaultStore()
	if err != nil {
		return err
	}
	return s.Delete(appID)
}
