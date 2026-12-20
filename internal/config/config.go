package config

import (
	"encoding/json"
	"errors"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/phergul/solas/internal/tweaks"
)

// ErrInvalidAppID indicates a malformed or empty Steam AppID.
var ErrInvalidAppID = errors.New("invalid app ID")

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
	Luma             bool        `json:"luma,omitempty"`
	OptiScaler       bool        `json:"optiscaler,omitempty"`
	SpecialK         bool        `json:"specialk,omitempty"`
	AltProxyFallback bool        `json:"alt_proxy_fallback,omitempty"`
	DLSSSpoofing     bool        `json:"dlss_spoofing,omitempty"`
	ProxyDLL         string      `json:"proxy_dll,omitempty"`
	ProxyDLLAuto     bool        `json:"proxy_dll_auto,omitempty"`
	RenoDXAddon      string      `json:"renodx_addon,omitempty"`
	LumaMod          string      `json:"luma_mod,omitempty"`
}

// ReShadeEnabled reports whether ReShade (standard or addon) is explicitly enabled.
func (m ModsConfig) ReShadeEnabled() bool {
	return m.ReShade == ReShadeStandard || m.ReShade == ReShadeAddon
}

// AnyEnabled reports whether any DLL-injecting graphics mod is enabled.
func (m ModsConfig) AnyEnabled() bool {
	return m.ReShadeEnabled() || m.RenoDX || m.Luma || m.OptiScaler || m.SpecialK
}

// GameConfig is the persisted per-game desired state in ~/.config/solas/games/<appid>.json.
type GameConfig struct {
	AppID     string            `json:"app_id"`
	TargetExe string            `json:"target_exe,omitempty"`
	Tweaks    map[string]any    `json:"tweaks,omitempty"`
	Mods      ModsConfig        `json:"mods,omitzero"`
	ExtraEnv  map[string]string `json:"extra_env,omitempty"`
	ExtraArgs []string          `json:"extra_args,omitempty"`
}

type legacyGamescopeConfig struct {
	Enabled     bool `json:"enabled,omitempty"`
	Width       int  `json:"width,omitempty"`
	Height      int  `json:"height,omitempty"`
	RefreshRate int  `json:"refresh_rate,omitempty"`
	VRR         bool `json:"vrr,omitempty"`
}

type gameConfigWire struct {
	AppID     string            `json:"app_id"`
	TargetExe string            `json:"target_exe,omitempty"`
	Tweaks    map[string]any    `json:"tweaks,omitempty"`
	Mods      ModsConfig        `json:"mods,omitzero"`
	ExtraEnv  map[string]string `json:"extra_env,omitempty"`
	ExtraArgs []string          `json:"extra_args,omitempty"`

	// Legacy v0.1/v0.2 top-level fields migrated into Tweaks on UnmarshalJSON.
	HDRMode       string                `json:"hdr_mode,omitempty"`
	WaylandDriver bool                  `json:"wayland_driver,omitempty"`
	Gamescope     legacyGamescopeConfig `json:"gamescope,omitzero"`
	MangoHud      bool                  `json:"mangohud,omitempty"`
	GameMode      bool                  `json:"gamemode,omitempty"`
	LSFGVK        bool                  `json:"lsfg_vk,omitempty"`
	NTSync        bool                  `json:"ntsync,omitempty"`
	FSR4Upgrade   bool                  `json:"fsr4_upgrade,omitempty"`
}

// UnmarshalJSON decodes both the current Tweaks format and legacy v0.1/v0.2 top-level fields.
func (c *GameConfig) UnmarshalJSON(data []byte) error {
	var wire gameConfigWire
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}

	c.AppID = wire.AppID
	c.TargetExe = wire.TargetExe
	c.Tweaks = wire.Tweaks
	c.Mods = wire.Mods
	c.ExtraEnv = wire.ExtraEnv
	c.ExtraArgs = wire.ExtraArgs

	setIfMissing := func(id string, val any) {
		if c.Tweaks == nil {
			c.Tweaks = make(map[string]any)
		}
		if _, exists := c.Tweaks[id]; !exists {
			c.Tweaks[id] = val
		}
	}

	if wire.HDRMode == "wayland" || wire.HDRMode == "gamescope" {
		setIfMissing("hdr_mode", wire.HDRMode)
	}
	if wire.WaylandDriver {
		setIfMissing("wayland_driver", true)
	}
	if wire.Gamescope.Enabled {
		setIfMissing("gamescope", true)
	}
	if wire.Gamescope.Width > 0 {
		setIfMissing("gamescope.width", wire.Gamescope.Width)
	}
	if wire.Gamescope.Height > 0 {
		setIfMissing("gamescope.height", wire.Gamescope.Height)
	}
	if wire.Gamescope.RefreshRate > 0 {
		setIfMissing("gamescope.refresh_rate", wire.Gamescope.RefreshRate)
	}
	if wire.Gamescope.VRR {
		setIfMissing("gamescope.vrr", true)
	}
	if wire.MangoHud {
		setIfMissing("mangohud", true)
	}
	if wire.GameMode {
		setIfMissing("gamemode", true)
	}
	if wire.LSFGVK {
		setIfMissing("lsfg_vk", true)
	}
	if wire.NTSync {
		setIfMissing("ntsync", true)
	}
	if wire.FSR4Upgrade {
		setIfMissing("fsr4_upgrade", true)
	}

	return nil
}

// DefaultGameConfig returns a clean default configuration for appID.
func DefaultGameConfig(appID string) GameConfig {
	return GameConfig{
		AppID: strings.TrimSpace(appID),
	}
}

// SetTweak sets a tweak value in c.Tweaks, initializing the map if needed.
func (c *GameConfig) SetTweak(id string, val any) {
	id = strings.TrimSpace(id)
	if id == "" {
		return
	}
	if c.Tweaks == nil {
		c.Tweaks = make(map[string]any)
	}
	c.Tweaks[id] = val
}

// TweakBool returns the configured boolean value for id, falling back to its schema default.
func (c GameConfig) TweakBool(id string) bool {
	reg := tweaks.Default()
	if raw, ok := c.Tweaks[id]; ok {
		if norm, valid := reg.NormalizeValue(id, raw); valid {
			if b, ok := norm.(bool); ok {
				return b
			}
		}
	}
	if b, ok := reg.DefaultValue(id).(bool); ok {
		return b
	}
	return false
}

// TweakInt returns the configured integer value for id, falling back to its schema default.
func (c GameConfig) TweakInt(id string) int {
	reg := tweaks.Default()
	if raw, ok := c.Tweaks[id]; ok {
		if norm, valid := reg.NormalizeValue(id, raw); valid {
			if n, ok := norm.(int); ok {
				return n
			}
		}
	}
	if n, ok := reg.DefaultValue(id).(int); ok {
		return n
	}
	return 0
}

// TweakString returns the configured string/enum value for id, falling back to its schema default.
func (c GameConfig) TweakString(id string) string {
	reg := tweaks.Default()
	if raw, ok := c.Tweaks[id]; ok {
		if norm, valid := reg.NormalizeValue(id, raw); valid {
			if s, ok := norm.(string); ok {
				return s
			}
		}
	}
	if s, ok := reg.DefaultValue(id).(string); ok {
		return s
	}
	return ""
}

// Normalize canonicalizes field values in-place.
func (c *GameConfig) Normalize() {
	c.AppID = strings.TrimSpace(c.AppID)
	c.TargetExe = NormalizeRelPath(c.TargetExe)

	if len(c.Tweaks) > 0 {
		reg := tweaks.Default()
		needsClean := false
		for rawKey, rawVal := range c.Tweaks {
			if rawKey == "" || strings.TrimSpace(rawKey) != rawKey {
				needsClean = true
				break
			}
			if def, known := reg.Lookup(rawKey); known {
				// Tweak values are canonical scalars (bool/int/string), so == is safe.
				norm, valid := reg.NormalizeValue(rawKey, rawVal)
				if !valid || norm == def.Default || norm != rawVal {
					needsClean = true
					break
				}
				continue
			}
			if rawVal == nil {
				needsClean = true
				break
			}
		}
		if needsClean {
			clean := make(map[string]any, len(c.Tweaks))
			for _, rawKey := range slices.Sorted(maps.Keys(c.Tweaks)) {
				k := strings.TrimSpace(rawKey)
				if k == "" {
					continue
				}
				rawVal := c.Tweaks[rawKey]
				if _, known := reg.Lookup(k); known {
					norm, valid := reg.NormalizeValue(k, rawVal)
					if !valid || reg.IsDefaultValue(k, norm) {
						continue
					}
					clean[k] = norm
					continue
				}
				// Preserve unknown tweak keys safely (e.g. from future schemas).
				if rawVal != nil {
					clean[k] = rawVal
				}
			}
			if len(clean) == 0 {
				c.Tweaks = nil
			} else {
				c.Tweaks = clean
			}
		}
	} else {
		c.Tweaks = nil
	}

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
	c.Mods.LumaMod = strings.TrimSpace(c.Mods.LumaMod)
	if c.Mods.LumaMod != "" && !IsValidFilename(c.Mods.LumaMod) {
		c.Mods.LumaMod = ""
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

// WithRenoDXFallback returns a copy of c with Mods.RenoDXAddon populated from fallbackAddon
// when RenoDX is enabled and no explicit addon override is configured.
func (c GameConfig) WithRenoDXFallback(fallbackAddon string) GameConfig {
	fallbackAddon = strings.TrimSpace(fallbackAddon)
	if c.Mods.RenoDX && strings.TrimSpace(c.Mods.RenoDXAddon) == "" && IsValidFilename(fallbackAddon) {
		c.Mods.RenoDXAddon = fallbackAddon
	}
	return c
}

// WithLumaFallback returns a copy of c with Mods.LumaMod populated from fallbackMod
// when Luma is enabled and no explicit mod archive override is configured.
func (c GameConfig) WithLumaFallback(fallbackMod string) GameConfig {
	fallbackMod = strings.TrimSpace(fallbackMod)
	if c.Mods.Luma && strings.TrimSpace(c.Mods.LumaMod) == "" && IsValidFilename(fallbackMod) {
		c.Mods.LumaMod = fallbackMod
	}
	return c
}

// NormalizeRelPath validates and canonicalizes a slash-separated relative path
// (such as a target executable override), returning "" if invalid or unsafe.
func NormalizeRelPath(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	for i := range len(s) {
		c := s[i]
		if c == '\\' || c < 0x20 || c == 0x7f {
			return ""
		}
	}
	if strings.HasPrefix(s, "/") {
		return ""
	}
	for seg := range strings.SplitSeq(s, "/") {
		if seg == ".." {
			return ""
		}
	}
	cleaned := path.Clean(s)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") {
		return ""
	}
	return cleaned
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

// IsDefault reports whether no tweaks, mods, env vars, or args are active.
func (c GameConfig) IsDefault() bool {
	if len(c.Tweaks) > 0 {
		reg := tweaks.Default()
		for k, v := range c.Tweaks {
			if !reg.IsDefaultValue(strings.TrimSpace(k), v) {
				return false
			}
		}
	}
	return c.TargetExe == "" &&
		c.Mods == (ModsConfig{}) &&
		len(c.ExtraEnv) == 0 &&
		len(c.ExtraArgs) == 0
}
