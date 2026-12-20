package config

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/phergul/solas/internal/safeio"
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
	var cfg Preferences
	exists, err := safeio.ReadJSON(path, &cfg)
	if err != nil {
		return Preferences{}, fmt.Errorf("load app preferences %s: %w", path, err)
	}
	if !exists {
		return Preferences{}, nil
	}
	cfg.Normalize()
	return cfg, nil
}

// SavePreferences atomically writes global Solas preferences to <BaseDir>/config.json.
func (s *Store) SavePreferences(cfg Preferences) error {
	cfg.Normalize()
	if err := safeio.WriteJSONAtomic(s.PreferencesPath(), cfg, 0o644); err != nil {
		return fmt.Errorf("save app preferences: %w", err)
	}
	return nil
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
