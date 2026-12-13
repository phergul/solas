package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// AppSettings holds global Solas preferences in ~/.config/solas/config.json.
type AppSettings struct {
	ReShadeVersion    string `json:"reshade_version,omitempty"`    // "" means latest
	OptiScalerVersion string `json:"optiscaler_version,omitempty"` // "" means latest
}

// Normalize trims and canonicalizes global settings fields.
func (s *AppSettings) Normalize() {
	s.ReShadeVersion = strings.TrimSpace(s.ReShadeVersion)
	s.OptiScalerVersion = strings.TrimSpace(s.OptiScalerVersion)
}

// SettingsPath returns the path to global Solas settings (<BaseDir>/config.json).
func (s *Store) SettingsPath() string {
	return filepath.Join(s.BaseDir, "config.json")
}

// LoadSettings reads global Solas settings from disk.
// When no file exists, it returns zero-value AppSettings (defaults to latest versions).
func (s *Store) LoadSettings() (AppSettings, error) {
	path := s.SettingsPath()
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return AppSettings{}, nil
		}
		return AppSettings{}, fmt.Errorf("read app settings %s: %w", path, err)
	}

	var cfg AppSettings
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return AppSettings{}, fmt.Errorf("parse app settings %s: %w", path, err)
	}
	cfg.Normalize()
	return cfg, nil
}

// SaveSettings atomically writes global Solas settings to <BaseDir>/config.json.
func (s *Store) SaveSettings(cfg AppSettings) error {
	cfg.Normalize()
	path := s.SettingsPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create config directory %s: %w", filepath.Dir(path), err)
	}

	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal app settings: %w", err)
	}
	data = append(data, '\n')

	return writeFileAtomic(path, data, 0o644)
}

// LoadSettings reads global settings from the default XDG store.
func LoadSettings() (AppSettings, error) {
	s, err := DefaultStore()
	if err != nil {
		return AppSettings{}, err
	}
	return s.LoadSettings()
}

// SaveSettings writes global settings to the default XDG store.
func SaveSettings(cfg AppSettings) error {
	s, err := DefaultStore()
	if err != nil {
		return err
	}
	return s.SaveSettings(cfg)
}
