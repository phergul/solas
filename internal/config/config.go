package config

import (
	"errors"
	"maps"
	"slices"
	"strings"
)

// ErrInvalidAppID indicates a malformed or empty Steam AppID.
var ErrInvalidAppID = errors.New("invalid app ID")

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
	ProxyDLLAuto     bool        `json:"proxy_dll_auto,omitempty"`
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
	if c.Mods.ProxyDLL != "" && !IsValidFilename(c.Mods.ProxyDLL) {
		c.Mods.ProxyDLL = ""
		c.Mods.ProxyDLLAuto = false
	}
	if c.Mods.ProxyDLL == "" {
		c.Mods.ProxyDLLAuto = false
	}
	c.Mods.RenoDXAddon = strings.TrimSpace(c.Mods.RenoDXAddon)
	if c.Mods.RenoDXAddon != "" && !IsValidFilename(c.Mods.RenoDXAddon) {
		c.Mods.RenoDXAddon = ""
	}

	if len(c.ExtraEnv) > 0 {
		needsClean := false
		for k := range c.ExtraEnv {
			if strings.TrimSpace(k) != k || !isValidEnvKey(k) {
				needsClean = true
				break
			}
		}
		if needsClean {
			clean := make(map[string]string, len(c.ExtraEnv))
			for _, rawKey := range slices.Sorted(maps.Keys(c.ExtraEnv)) {
				k := strings.TrimSpace(rawKey)
				if !isValidEnvKey(k) {
					continue
				}
				if _, exists := clean[k]; !exists || rawKey == k {
					clean[k] = c.ExtraEnv[rawKey]
				}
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
			clean := slices.DeleteFunc(slices.Clone(c.ExtraArgs), func(a string) bool { return a == "" })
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

// UsesGamescope reports whether the configuration launches through Gamescope.
func (c GameConfig) UsesGamescope() bool {
	return c.HDRMode == HDRGamescope || c.Gamescope.Enabled
}

// WithRenoDXFallback returns a copy of c with Mods.RenoDXAddon populated from fallbackAddon
// when RenoDX is enabled and no explicit addon override is configured.
func (c GameConfig) WithRenoDXFallback(fallbackAddon string) GameConfig {
	fallbackAddon = strings.TrimSpace(fallbackAddon)
	if c.Mods.RenoDX && strings.TrimSpace(c.Mods.RenoDXAddon) == "" && IsValidFilename(fallbackAddon) {
		c.Mods.RenoDXAddon = fallbackAddon
	}
	return c
}

// IsValidFilename reports whether name is a safe single base filename with no path
// separators, traversal segments, or control characters.
func IsValidFilename(name string) bool {
	if name == "" || name == "." || name == ".." {
		return false
	}
	for i := range len(name) {
		c := name[i]
		if c == '/' || c == '\\' || c < 0x20 || c == 0x7f {
			return false
		}
	}
	return true
}

func isValidEnvKey(k string) bool {
	return k != "" && !strings.ContainsAny(k, "=\x00\r\n")
}

// IsDefault reports whether no options, mods, env vars, or args are active.
func (c GameConfig) IsDefault() bool {
	hdrActive := c.HDRMode == HDRWayland || c.HDRMode == HDRGamescope
	return !hdrActive &&
		!c.WaylandDriver &&
		c.Gamescope == (GamescopeConfig{}) &&
		!c.MangoHud &&
		!c.GameMode &&
		!c.LSFGVK &&
		!c.NTSync &&
		!c.FSR4Upgrade &&
		c.Mods == (ModsConfig{}) &&
		len(c.ExtraEnv) == 0 &&
		len(c.ExtraArgs) == 0
}
