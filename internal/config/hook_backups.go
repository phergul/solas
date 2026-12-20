package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/phergul/solas/internal/safeio"
)

// HookBackupsPath returns the path to the persisted pre-hook Steam LaunchOptions map.
func (s *Store) HookBackupsPath() string {
	return filepath.Join(s.BaseDir, "steam_hooks.json")
}

func (s *Store) hookBackupsLockPath() string {
	return filepath.Join(s.BaseDir, "steam_hooks.lock")
}

func (s *Store) readHookBackups() (map[string]string, error) {
	path := s.HookBackupsPath()
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("read steam hook backups %s: %w", path, err)
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return nil, nil
	}
	var out map[string]string
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("parse steam hook backups %s: %w", path, err)
	}
	return out, nil
}

func (s *Store) writeHookBackups(backups map[string]string) error {
	path := s.HookBackupsPath()
	if len(backups) == 0 {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("remove empty steam hook backups %s: %w", path, err)
		}
		return nil
	}
	if err := safeio.WriteJSONAtomic(path, backups, 0o600); err != nil {
		return fmt.Errorf("write steam hook backups: %w", err)
	}
	return nil
}

// LoadHookBackup returns the saved pre-hook Steam LaunchOptions for appID, if any.
func (s *Store) LoadHookBackup(appID string) (string, bool, error) {
	id, err := safeio.ValidateAppID(appID)
	if err != nil {
		return "", false, err
	}
	backups, err := s.readHookBackups()
	if err != nil {
		return "", false, err
	}
	val, ok := backups[id]
	return val, ok, nil
}

// SaveHookBackup records the previous Steam LaunchOptions for appID so unhooking can restore them.
// Passing empty launchOptions deletes any existing entry for appID.
func (s *Store) SaveHookBackup(appID, launchOptions string) error {
	id, err := safeio.ValidateAppID(appID)
	if err != nil {
		return err
	}
	opts := strings.TrimSpace(launchOptions)
	if opts == "" {
		return s.DeleteHookBackup(id)
	}

	unlock, err := safeio.AcquireFileLock(s.hookBackupsLockPath())
	if err != nil {
		return err
	}
	defer unlock()

	backups, err := s.readHookBackups()
	if err != nil {
		return err
	}
	if backups == nil {
		backups = make(map[string]string)
	}
	backups[id] = opts
	return s.writeHookBackups(backups)
}

// DeleteHookBackup removes the saved pre-hook LaunchOptions entry for appID.
func (s *Store) DeleteHookBackup(appID string) error {
	id, err := safeio.ValidateAppID(appID)
	if err != nil {
		return err
	}

	unlock, err := safeio.AcquireFileLock(s.hookBackupsLockPath())
	if err != nil {
		return err
	}
	defer unlock()

	backups, err := s.readHookBackups()
	if err != nil {
		return err
	}
	if _, ok := backups[id]; !ok {
		return nil
	}
	delete(backups, id)
	return s.writeHookBackups(backups)
}
