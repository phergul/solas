package planner

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/phergul/solas/internal/config"
	"github.com/phergul/solas/internal/host"
	"github.com/phergul/solas/internal/tweaks"
)

// TweakState holds the pure evaluated runtime and presentation state for a single tweak ID.
type TweakState struct {
	ID             string
	UserValue      any
	EffectiveValue any
	Implied        bool
	ImpliedBy      []string
	ImpliedPill    string
	Available      bool
	Subtitle       string
}

// EvaluateTweaks computes the effective values, implication locks, host availability,
// and resolved subtitles for every tweak in reg. It is pure and side-effect free.
func EvaluateTweaks(reg *tweaks.Registry, cfg config.GameConfig, hostInfo host.Info) map[string]TweakState {
	if reg == nil {
		reg = tweaks.Default()
	}

	all := reg.All()
	states := make(map[string]TweakState, len(all))
	for _, def := range all {
		userVal := def.Default
		if raw, ok := cfg.Tweaks[def.ID]; ok {
			if norm, valid := reg.NormalizeValue(def.ID, raw); valid {
				userVal = norm
			}
		}
		states[def.ID] = TweakState{
			ID:             def.ID,
			UserValue:      userVal,
			EffectiveValue: userVal,
			Available:      true,
			Subtitle:       def.Subtitle,
		}
	}

	impliedByMod := make(map[string]bool)
	impliedByPreset := make(map[string]bool)
	impliedByTweak := make(map[string]bool)

	for _, mi := range modImpliedTweaks(cfg.Mods) {
		for _, targetID := range slices.Sorted(maps.Keys(mi.implies)) {
			target, ok := states[targetID]
			if !ok {
				continue
			}
			impliedVal, valid := reg.NormalizeValue(targetID, mi.implies[targetID])
			if !valid {
				continue
			}
			target.EffectiveValue = impliedVal
			target.Implied = true
			if !slices.Contains(target.ImpliedBy, mi.sourceLabel) {
				target.ImpliedBy = append(target.ImpliedBy, mi.sourceLabel)
			}
			impliedByMod[targetID] = true
			states[targetID] = target
		}
	}

	// Fixed-point implication pass (bounded by registry size; registry is validated acyclic).
	maxPasses := len(all) + 1
	for range maxPasses {
		changed := false
		for _, def := range all {
			if !parentExpanderActive(reg, def.ID, states) {
				continue
			}
			st := states[def.ID]

			var (
				implies     map[string]any
				sourceLabel string
			)
			switch def.Kind {
			case tweaks.KindBool, tweaks.KindExpander:
				if b, _ := st.EffectiveValue.(bool); b && len(def.Implies) > 0 {
					implies = def.Implies
					sourceLabel = def.EffectiveImplyLabel()
				}
			case tweaks.KindEnum:
				if val, _ := st.EffectiveValue.(string); val != "" {
					if opt, ok := def.OptionByValue(val); ok && len(opt.Implies) > 0 {
						implies = opt.Implies
						sourceLabel = opt.EffectiveImplyLabel()
					}
				}
			}

			isPresetSource := reg.IsPresetGroup(def.Group)
			for _, targetID := range slices.Sorted(maps.Keys(implies)) {
				impliedVal := implies[targetID]
				target, ok := states[targetID]
				if !ok {
					continue
				}
				if target.EffectiveValue != impliedVal {
					target.EffectiveValue = impliedVal
					changed = true
				}
				if !target.Implied {
					target.Implied = true
					changed = true
				}
				if !slices.Contains(target.ImpliedBy, sourceLabel) {
					target.ImpliedBy = append(target.ImpliedBy, sourceLabel)
					changed = true
				}
				if isPresetSource {
					impliedByPreset[targetID] = true
				} else {
					impliedByTweak[targetID] = true
				}
				states[targetID] = target
			}
		}
		if !changed {
			break
		}
	}

	// Resolve host availability, GPU hints, implied pills, and display subtitles.
	for _, def := range all {
		st := states[def.ID]
		subtitle := def.Subtitle
		if st.Implied {
			switch {
			case impliedByPreset[def.ID] && !impliedByMod[def.ID] && !impliedByTweak[def.ID]:
				st.ImpliedPill = "Preset"
			case impliedByMod[def.ID] && !impliedByPreset[def.ID] && !impliedByTweak[def.ID]:
				st.ImpliedPill = "Mod"
			default:
				st.ImpliedPill = "Auto"
			}
		}

		if def.Kind == tweaks.KindEnum {
			val, _ := st.EffectiveValue.(string)
			if opt, ok := def.OptionByValue(val); ok {
				if opt.Requires != nil {
					avail, reason := hostInfo.CheckRequirement(opt.Requires)
					if !avail {
						st.Available = false
						if opt.Requires.Session != "" && !strings.EqualFold(string(hostInfo.Session), opt.Requires.Session) {
							subtitle = fmt.Sprintf("Warning: %s, not %s", reason, opt.Requires.Session)
						} else {
							subtitle = "Warning: " + reason
						}
					} else if opt.Subtitle != "" {
						subtitle = opt.Subtitle
					}
				} else if opt.Subtitle != "" {
					subtitle = opt.Subtitle
				}
			}
		} else {
			if def.Requires != nil {
				avail, reason := hostInfo.CheckRequirement(def.Requires)
				if !avail {
					st.Available = false
					subtitle = "Unavailable: " + reason
				}
			}
			if st.Available {
				switch {
				case st.Implied:
					subtitle = "Enabled automatically by " + strings.Join(st.ImpliedBy, ", ")
				case def.PreferredGPU != "" && hostInfo.IsProbed() &&
					hostInfo.GPUVendor != host.GPUUnknown &&
					!strings.EqualFold(string(hostInfo.GPUVendor), def.PreferredGPU):
					base := def.PreferredGPUSubtitle
					if base == "" {
						base = def.Subtitle
					}
					subtitle = fmt.Sprintf("%s (detected %s GPU; intended for %s)", base, hostInfo.GPUVendor, def.PreferredGPU)
				}
			}
		}

		st.Subtitle = subtitle
		states[def.ID] = st
	}

	return states
}

// evaluateEffectiveValues resolves each tweak's effective value (user value or default, then
// mod and tweak implications). It mirrors the value logic of EvaluateTweaks without presentation metadata.
func evaluateEffectiveValues(reg *tweaks.Registry, cfg config.GameConfig) map[string]any {
	all := reg.All()
	values := make(map[string]any, len(all))
	for _, def := range all {
		val := def.Default
		if raw, ok := cfg.Tweaks[def.ID]; ok {
			if norm, valid := reg.NormalizeValue(def.ID, raw); valid {
				val = norm
			}
		}
		values[def.ID] = val
	}

	for _, mi := range modImpliedTweaks(cfg.Mods) {
		for targetID, rawVal := range mi.implies {
			if _, ok := values[targetID]; !ok {
				continue
			}
			if impliedVal, valid := reg.NormalizeValue(targetID, rawVal); valid {
				values[targetID] = impliedVal
			}
		}
	}

	// Fixed-point implication pass (bounded by registry size; registry is validated acyclic).
	maxPasses := len(all) + 1
	for range maxPasses {
		changed := false
		for _, def := range all {
			if !parentExpanderActiveValues(reg, def.ID, values) {
				continue
			}
			val := values[def.ID]

			var implies map[string]any
			switch def.Kind {
			case tweaks.KindBool, tweaks.KindExpander:
				if b, _ := val.(bool); b && len(def.Implies) > 0 {
					implies = def.Implies
				}
			case tweaks.KindEnum:
				if s, _ := val.(string); s != "" {
					if opt, ok := def.OptionByValue(s); ok && len(opt.Implies) > 0 {
						implies = opt.Implies
					}
				}
			}

			for targetID, impliedVal := range implies {
				cur, ok := values[targetID]
				if !ok {
					continue
				}
				if cur != impliedVal {
					values[targetID] = impliedVal
					changed = true
				}
			}
		}
		if !changed {
			break
		}
	}

	return values
}

func parentExpanderActive(reg *tweaks.Registry, id string, states map[string]TweakState) bool {
	parentID := reg.ParentID(id)
	if parentID == "" {
		return true
	}
	b, _ := states[parentID].EffectiveValue.(bool)
	return b
}

func parentExpanderActiveValues(reg *tweaks.Registry, id string, values map[string]any) bool {
	parentID := reg.ParentID(id)
	if parentID == "" {
		return true
	}
	b, _ := values[parentID].(bool)
	return b
}

func isEffectivelyActiveValue(def *tweaks.TweakDef, effectiveVal any) bool {
	switch def.Kind {
	case tweaks.KindBool, tweaks.KindExpander:
		b, _ := effectiveVal.(bool)
		return b
	case tweaks.KindEnum:
		s, _ := effectiveVal.(string)
		return s != "" && s != def.Default
	case tweaks.KindInt:
		n, _ := effectiveVal.(int)
		return !(def.OmitIfZero && n == 0)
	case tweaks.KindString:
		s, _ := effectiveVal.(string)
		return s != ""
	default:
		return false
	}
}
