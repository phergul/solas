package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// HDRMode selects how HDR output is enabled for a game.
type HDRMode string

const (
	HDROff       HDRMode = "off"
	HDRWayland   HDRMode = "wayland"
	HDRGamescope HDRMode = "gamescope"
)

// GamescopeConfig holds Gamescope micro-compositor wrapper settings.
type GamescopeConfig struct {
	Enabled     bool `json:"enabled,omitempty"`
	Width       int  `json:"width,omitempty"`
	Height      int  `json:"height,omitempty"`
	RefreshRate int  `json:"refresh_rate,omitempty"`
	VRR         bool `json:"vrr,omitempty"`
}

// ReShadeMode selects whether ReShade is disabled, standard, or built with addon support.
type ReShadeMode string

const (
	ReShadeOff      ReShadeMode = ""
	ReShadeStandard ReShadeMode = "standard"
	ReShadeAddon    ReShadeMode = "addon"
)

// ModsConfig holds per-game graphics mod toggles and chaining options.
type ModsConfig struct {
	ReShade          ReShadeMode `json:"reshade,omitempty"`
	RenoDX           bool        `json:"renodx,omitempty"`
	OptiScaler       bool        `json:"optiscaler,omitempty"`
	AltProxyFallback bool        `json:"alt_proxy_fallback,omitempty"`
	DLSSSpoofing     bool        `json:"dlss_spoofing,omitempty"`
	ProxyDLL         string      `json:"proxy_dll,omitempty"`
	RenoDXAddon      string      `json:"renodx_addon,omitempty"`
}

// ReShadeEnabled reports whether ReShade (standard or addon) is explicitly enabled.
func (m ModsConfig) ReShadeEnabled() bool {
	return m.ReShade == ReShadeStandard || m.ReShade == ReShadeAddon
}

// AnyEnabled reports whether any DLL-injecting graphics mod is enabled.
func (m ModsConfig) AnyEnabled() bool {
	return m.ReShadeEnabled() || m.RenoDX || m.OptiScaler
}

// GameConfig is the persisted per-game desired state in ~/.config/solas/games/<appid>.json.
type GameConfig struct {
	AppID         string            `json:"app_id"`
	HDRMode       HDRMode           `json:"hdr_mode,omitempty"`
	WaylandDriver bool              `json:"wayland_driver,omitempty"`
	Gamescope     GamescopeConfig   `json:"gamescope,omitzero"`
	MangoHud      bool              `json:"mangohud,omitempty"`
	GameMode      bool              `json:"gamemode,omitempty"`
	LSFGVK        bool              `json:"lsfg_vk,omitempty"`
	NTSync        bool              `json:"ntsync,omitempty"`
	FSR4Upgrade   bool              `json:"fsr4_upgrade,omitempty"`
	Mods          ModsConfig        `json:"mods,omitzero"`
	ExtraEnv      map[string]string `json:"extra_env,omitempty"`
	ExtraArgs     []string          `json:"extra_args,omitempty"`
}

// DefaultGameConfig returns a clean default configuration for appID.
func DefaultGameConfig(appID string) GameConfig {
	return GameConfig{
		AppID:   strings.TrimSpace(appID),
		HDRMode: HDROff,
	}
}

// Normalize canonicalizes field values in-place.
func (c *GameConfig) Normalize() {
	c.AppID = strings.TrimSpace(c.AppID)
	switch c.HDRMode {
	case HDRWayland, HDRGamescope:
	default:
		c.HDRMode = HDROff
	}

	c.Gamescope.Width = max(c.Gamescope.Width, 0)
	c.Gamescope.Height = max(c.Gamescope.Height, 0)
	c.Gamescope.RefreshRate = max(c.Gamescope.RefreshRate, 0)

	switch c.Mods.ReShade {
	case ReShadeStandard, ReShadeAddon:
	default:
		c.Mods.ReShade = ReShadeOff
	}

	c.Mods.ProxyDLL = strings.ToLower(strings.TrimSpace(c.Mods.ProxyDLL))
	c.Mods.RenoDXAddon = strings.TrimSpace(c.Mods.RenoDXAddon)

	if len(c.ExtraEnv) > 0 {
		needsClean := false
		for k := range c.ExtraEnv {
			if strings.TrimSpace(k) != k || k == "" {
				needsClean = true
				break
			}
		}
		if needsClean {
			clean := make(map[string]string, len(c.ExtraEnv))
			for k, v := range c.ExtraEnv {
				k = strings.TrimSpace(k)
				if k == "" {
					continue
				}
				clean[k] = v
			}
			if len(clean) == 0 {
				c.ExtraEnv = nil
			} else {
				c.ExtraEnv = clean
			}
		}
	} else {
		c.ExtraEnv = nil
	}

	if len(c.ExtraArgs) > 0 {
		if slices.Contains(c.ExtraArgs, "") {
			clean := make([]string, 0, len(c.ExtraArgs))
			for _, a := range c.ExtraArgs {
				if a != "" {
					clean = append(clean, a)
				}
			}
			if len(clean) == 0 {
				c.ExtraArgs = nil
			} else {
				c.ExtraArgs = clean
			}
		}
	} else {
		c.ExtraArgs = nil
	}
}

// IsDefault reports whether no options, mods, env vars, or args are active.
func (c GameConfig) IsDefault() bool {
	hdrActive := c.HDRMode == HDRWayland || c.HDRMode == HDRGamescope
	return !hdrActive &&
		!c.WaylandDriver &&
		!c.Gamescope.Enabled &&
		!c.MangoHud &&
		!c.GameMode &&
		!c.LSFGVK &&
		!c.NTSync &&
		!c.FSR4Upgrade &&
		!c.Mods.AnyEnabled() &&
		len(c.ExtraEnv) == 0 &&
		len(c.ExtraArgs) == 0
}

// Store manages per-game JSON config files under a Solas XDG config root.
type Store struct {
	BaseDir string
}

// DefaultBaseDir returns ~/.config/solas (respecting XDG_CONFIG_HOME).
func DefaultBaseDir() (string, error) {
	if xdg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); xdg != "" {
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
	id, err := validateAppID(appID)
	if err != nil {
		return "", err
	}
	return filepath.Join(s.GamesDir(), id+".json"), nil
}

// Load reads a game's configuration from disk.
// When no config file exists, it returns (DefaultGameConfig(appID), false, nil).
func (s *Store) Load(appID string) (GameConfig, bool, error) {
	path, err := s.GamePath(appID)
	if err != nil {
		return GameConfig{}, false, err
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return DefaultGameConfig(appID), false, nil
		}
		return GameConfig{}, false, fmt.Errorf("read game config %s: %w", path, err)
	}

	var cfg GameConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return GameConfig{}, false, fmt.Errorf("parse game config %s: %w", path, err)
	}
	if strings.TrimSpace(cfg.AppID) == "" {
		cfg.AppID = strings.TrimSpace(appID)
	}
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

	return writeFileAtomic(path, data, 0o644)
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

// ParseExtraEnv parses whitespace-separated KEY=VALUE tokens (supporting simple quotes).
func ParseExtraEnv(input string) map[string]string {
	tokens := SplitShellWords(input)
	if len(tokens) == 0 {
		return nil
	}
	out := make(map[string]string)
	for _, tok := range tokens {
		eq := strings.IndexByte(tok, '=')
		if eq <= 0 {
			continue
		}
		k := strings.TrimSpace(tok[:eq])
		if k == "" {
			continue
		}
		out[k] = tok[eq+1:]
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// FormatExtraEnv formats extra env vars deterministically as KEY=VALUE tokens.
func FormatExtraEnv(env map[string]string) string {
	if len(env) == 0 {
		return ""
	}
	keys := slices.Sorted(maps.Keys(env))

	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+"="+QuoteShellWord(env[k]))
	}
	return strings.Join(parts, " ")
}

// ParseExtraArgs splits a shell-like argument string into individual arguments.
func ParseExtraArgs(input string) []string {
	return SplitShellWords(input)
}

// FormatExtraArgs formats arguments into a space-separated shell-friendly string.
func FormatExtraArgs(args []string) string {
	if len(args) == 0 {
		return ""
	}
	parts := make([]string, len(args))
	for i, a := range args {
		parts[i] = QuoteShellWord(a)
	}
	return strings.Join(parts, " ")
}

// SplitShellWords splits a command-like string on whitespace while respecting single/double quotes and backslashes.
func SplitShellWords(s string) []string {
	var (
		words    []string
		cur      strings.Builder
		inToken  bool
		inSingle bool
		inDouble bool
		escaped  bool
	)

	for i := range len(s) {
		ch := s[i]
		if escaped {
			cur.WriteByte(ch)
			inToken = true
			escaped = false
			continue
		}
		if inSingle {
			if ch == '\'' {
				inSingle = false
			} else {
				cur.WriteByte(ch)
			}
			inToken = true
			continue
		}
		if inDouble {
			switch ch {
			case '"':
				inDouble = false
			case '\\':
				if i+1 < len(s) && (s[i+1] == '"' || s[i+1] == '\\' || s[i+1] == '$') {
					escaped = true
				} else {
					cur.WriteByte(ch)
				}
			default:
				cur.WriteByte(ch)
			}
			inToken = true
			continue
		}

		switch ch {
		case ' ', '\t', '\n', '\r':
			if inToken {
				words = append(words, cur.String())
				cur.Reset()
				inToken = false
			}
		case '\'':
			inSingle = true
			inToken = true
		case '"':
			inDouble = true
			inToken = true
		case '\\':
			escaped = true
			inToken = true
		default:
			cur.WriteByte(ch)
			inToken = true
		}
	}

	if inToken {
		words = append(words, cur.String())
	}
	return words
}

// QuoteShellWord wraps a token in quotes when it contains shell metacharacters or whitespace.
func QuoteShellWord(s string) string {
	if s == "" {
		return `""`
	}
	needsQuote := false
	for i := range len(s) {
		c := s[i]
		if c <= ' ' || strings.IndexByte(`"'\$&|<>()*?[]{}!;`, c) >= 0 {
			needsQuote = true
			break
		}
	}
	if !needsQuote {
		return s
	}
	escaped := strings.ReplaceAll(s, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, `"`, `\"`)
	return `"` + escaped + `"`
}

func validateAppID(appID string) (string, error) {
	id := strings.TrimSpace(appID)
	if id == "" {
		return "", errors.New("app ID must not be empty")
	}
	for i := range len(id) {
		c := id[i]
		isAlphaNum := (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
		if !isAlphaNum && c != '-' && c != '_' {
			return "", fmt.Errorf("invalid app ID %q", appID)
		}
	}
	return id, nil
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".solas-cfg-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp config file: %w", err)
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
		return fmt.Errorf("write temp config file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync temp config file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp config file: %w", err)
	}
	if err := os.Chmod(tmpName, perm); err != nil {
		return fmt.Errorf("chmod temp config file: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("rename config file into place: %w", err)
	}
	cleanup = false
	return nil
}
