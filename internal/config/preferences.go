package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Preferences holds global Solas preferences in ~/.config/solas/config.json.
type Preferences struct {
	ReShadeVersion     string `json:"reshade_version,omitempty"`      // "" means latest
	OptiScalerVersion  string `json:"optiscaler_version,omitempty"`   // "" means latest
	SpecialKVersion    string `json:"specialk_version,omitempty"`     // "" means latest
	HideWindowControls bool   `json:"hide_window_controls,omitempty"` // hide main window close/minimize/maximize buttons
}

// Normalize trims and canonicalizes global preferences fields.
func (p *Preferences) Normalize() {
	p.ReShadeVersion = strings.TrimSpace(p.ReShadeVersion)
	p.OptiScalerVersion = strings.TrimSpace(p.OptiScalerVersion)
	p.SpecialKVersion = strings.TrimSpace(p.SpecialKVersion)
}

// PreferencesPath returns the path to global Solas preferences (<BaseDir>/config.json).
func (s *Store) PreferencesPath() string {
	return filepath.Join(s.BaseDir, "config.json")
}

// LoadPreferences reads global Solas preferences from disk.
// When no file exists, it returns zero-value Preferences (defaults to latest versions).
func (s *Store) LoadPreferences() (Preferences, error) {
	path := s.PreferencesPath()
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Preferences{}, nil
		}
		return Preferences{}, fmt.Errorf("read app preferences %s: %w", path, err)
	}

	var cfg Preferences
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return Preferences{}, fmt.Errorf("parse app preferences %s: %w", path, err)
	}
	cfg.Normalize()
	return cfg, nil
}

// SavePreferences atomically writes global Solas preferences to <BaseDir>/config.json.
func (s *Store) SavePreferences(cfg Preferences) error {
	cfg.Normalize()
	path := s.PreferencesPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create config directory %s: %w", filepath.Dir(path), err)
	}

	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal app preferences: %w", err)
	}
	data = append(data, '\n')

	return WriteFileAtomic(path, data, 0o644)
}

// LoadPreferences reads global preferences from the default XDG store.
func LoadPreferences() (Preferences, error) {
	s, err := DefaultStore()
	if err != nil {
		return Preferences{}, err
	}
	return s.LoadPreferences()
}

// SavePreferences writes global preferences to the default XDG store.
func SavePreferences(cfg Preferences) error {
	s, err := DefaultStore()
	if err != nil {
		return err
	}
	return s.SavePreferences(cfg)
}
