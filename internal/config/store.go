package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// Store manages per-game JSON config files under a Solas XDG config root.
type Store struct {
	BaseDir string
}

// DefaultBaseDir returns ~/.config/solas (respecting XDG_CONFIG_HOME).
func DefaultBaseDir() (string, error) {
	if xdg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); xdg != "" && filepath.IsAbs(xdg) {
		return filepath.Join(xdg, "solas"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return "", fmt.Errorf("resolve user home directory: %w", err)
	}
	return filepath.Join(home, ".config", "solas"), nil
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
	id, err := ValidateAppID(appID)
	if err != nil {
		return "", err
	}
	return filepath.Join(s.GamesDir(), id+".json"), nil
}

// Load reads a game's configuration from disk.
// When no config file exists, it returns (DefaultGameConfig(appID), false, nil).
func (s *Store) Load(appID string) (GameConfig, bool, error) {
	id, err := ValidateAppID(appID)
	if err != nil {
		return GameConfig{}, false, err
	}
	path := filepath.Join(s.GamesDir(), id+".json")

	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return DefaultGameConfig(id), false, nil
		}
		return GameConfig{}, false, fmt.Errorf("read game config %s: %w", path, err)
	}

	var cfg GameConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return GameConfig{}, false, fmt.Errorf("parse game config %s: %w", path, err)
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

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create config directory %s: %w", dir, err)
	}

	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal game config %s: %w", cfg.AppID, err)
	}
	data = append(data, '\n')

	return WriteFileAtomic(path, data, 0o644)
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

// ValidateAppID validates and trims a Steam AppID or config key, allowing only ASCII alphanumeric, '-', and '_'.
func ValidateAppID(appID string) (string, error) {
	id := strings.TrimSpace(appID)
	if id == "" {
		return "", fmt.Errorf("%w: must not be empty", ErrInvalidAppID)
	}
	for i := range len(id) {
		c := id[i]
		isAlphaNum := (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
		if !isAlphaNum && c != '-' && c != '_' {
			return "", fmt.Errorf("%w %q", ErrInvalidAppID, appID)
		}
	}
	return id, nil
}

// WriteFileAtomic writes data to path atomically via a temporary file in the target directory.
func WriteFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create directory %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, ".solas-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp file in %s: %w", dir, err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp file: %w", err)
	}
	if perm == 0 {
		perm = 0o644
	}
	if err := tmp.Chmod(perm); err != nil && !IsUnsupportedChmodErr(err) {
		_ = tmp.Close()
		return fmt.Errorf("chmod temp file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp file: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("commit file %s: %w", path, err)
	}
	cleanup = false
	return nil
}

// IsUnsupportedChmodErr reports whether err indicates a non-POSIX filesystem (e.g. NTFS/exFAT/vfat)
// that rejects chmod on newly created files.
func IsUnsupportedChmodErr(err error) bool {
	return errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.ENOTSUP) || errors.Is(err, syscall.EOPNOTSUPP)
}

// AcquireFileLock acquires an exclusive advisory flock on lockPath, serializing concurrent
// goroutines and processes. Callers must invoke the returned unlock function.
func AcquireFileLock(lockPath string) (func(), error) {
	dir := filepath.Dir(lockPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("create lock directory %s: %w", dir, err)
	}
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, fmt.Errorf("open lock file %s: %w", lockPath, err)
	}
	for {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX)
		if err == nil {
			break
		}
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		_ = f.Close()
		return nil, fmt.Errorf("lock %s: %w", lockPath, err)
	}
	return func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
	}, nil
}
