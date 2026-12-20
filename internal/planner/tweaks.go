package planner

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/phergul/solas/internal/config"
	"github.com/phergul/solas/internal/host"
	"github.com/phergul/solas/internal/inspect"
	"github.com/phergul/solas/internal/tweaks"
)

// TweakState holds the pure evaluated runtime and presentation state for a single tweak ID.
type TweakState struct {
	ID                string
	UserValue         any
	EffectiveValue    any
	Implied           bool
	ImpliedBy         []string
	Available         bool
	UnavailableReason string
	Subtitle          string
}

// EvaluateTweaks computes the effective values, implication locks, host availability,
// and resolved subtitles for every tweak in reg. It is pure and side-effect free.
func EvaluateTweaks(reg *tweaks.Registry, cfg config.GameConfig, hostInfo host.Info, analysis inspect.Analysis) map[string]TweakState {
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
				states[targetID] = target
			}
		}
		if !changed {
			break
		}
	}

	// Resolve host availability, GPU hints, and display subtitles.
	for _, def := range all {
		st := states[def.ID]
		subtitle := def.Subtitle

		if def.Kind == tweaks.KindEnum {
			val, _ := st.EffectiveValue.(string)
			if opt, ok := def.OptionByValue(val); ok {
				if opt.Requires != nil {
					avail, reason := hostInfo.CheckRequirement(opt.Requires)
					if !avail {
						st.Available = false
						st.UnavailableReason = reason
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
					st.UnavailableReason = reason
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

// BuildWithRegistry computes a Plan using a specific tweak registry.
func BuildWithRegistry(reg *tweaks.Registry, cfg config.GameConfig, analysis inspect.Analysis) Plan {
	if reg == nil {
		reg = tweaks.Default()
	}
	cfg.Normalize()

	targetFound := true
	if cfg.TargetExe != "" {
		analysis, targetFound = analysis.ResolveTarget(cfg.TargetExe)
	}

	plan := Plan{
		AppID: cfg.AppID,
		Arch:  analysis.Arch,
		Env:   make(map[string]string),
	}

	buildModChain(&plan, cfg, analysis)
	applyTweaksToPlan(&plan, reg, cfg, analysis, true)
	buildExtraEnvAndArgs(&plan, cfg)
	buildWarnings(&plan, cfg, analysis, targetFound)

	if len(plan.Env) == 0 {
		plan.Env = nil
	}

	return plan
}

// BuildForRun computes only the launch-time fields of Plan (Env, WineDLLOverrides, DLLOverrides,
// Wrappers, ExtraArgs) for `solas run`, skipping UI subtitles, INI edits, chained file lists,
// and warnings. cfg must already be normalized (as returned by config.Store.Load); it is not
// normalized again. When cfg.Tweaks is empty, tweaks.Default() is not loaded.
func BuildForRun(cfg config.GameConfig) Plan {
	return BuildForRunWithRegistry(nil, cfg)
}

// BuildForRunWithRegistry is BuildForRun using a specific tweak registry. A nil reg selects
// tweaks.Default() only when cfg.Tweaks is non-empty.
func BuildForRunWithRegistry(reg *tweaks.Registry, cfg config.GameConfig) Plan {
	plan := Plan{
		AppID: cfg.AppID,
		Env:   make(map[string]string),
	}

	buildModLaunchOverrides(&plan, cfg)
	if reg == nil && len(cfg.Tweaks) > 0 {
		reg = tweaks.Default()
	}
	if reg != nil {
		applyTweaksToPlan(&plan, reg, cfg, inspect.Analysis{}, false)
	}
	buildExtraEnvAndArgs(&plan, cfg)

	if len(plan.Env) == 0 {
		plan.Env = nil
	}

	return plan
}

// evaluateEffectiveValues resolves each tweak's effective value (user value or default, then
// implications). It mirrors the value logic of EvaluateTweaks without presentation metadata.
func evaluateEffectiveValues(reg *tweaks.Registry, tweakInput map[string]any) map[string]any {
	all := reg.All()
	values := make(map[string]any, len(all))
	for _, def := range all {
		val := def.Default
		if raw, ok := tweakInput[def.ID]; ok {
			if norm, valid := reg.NormalizeValue(def.ID, raw); valid {
				val = norm
			}
		}
		values[def.ID] = val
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

func applyTweaksToPlan(plan *Plan, reg *tweaks.Registry, cfg config.GameConfig, analysis inspect.Analysis, includeWarnings bool) {
	values := evaluateEffectiveValues(reg, cfg.Tweaks)

	type wrapperCandidate struct {
		def   *tweaks.TweakDef
		order int
	}
	var wrappers []wrapperCandidate

	for i := range reg.Tweaks {
		def := &reg.Tweaks[i]
		val := values[def.ID]
		emitTweakEnvAndArgs(plan, def, val)

		if def.Kind == tweaks.KindExpander && isEffectivelyActiveValue(def, val) {
			for j := range def.Children {
				child := &def.Children[j]
				emitTweakEnvAndArgs(plan, child, values[child.ID])
			}
		}

		if def.Wrapper != nil && isEffectivelyActiveValue(def, val) {
			wrappers = append(wrappers, wrapperCandidate{def: def, order: i})
		}
	}

	slices.SortFunc(wrappers, func(a, b wrapperCandidate) int {
		if c := cmp.Compare(a.def.Wrapper.Priority, b.def.Wrapper.Priority); c != 0 {
			return c
		}
		return cmp.Compare(a.order, b.order)
	})

	for _, w := range wrappers {
		def := w.def
		plan.Wrappers = append(plan.Wrappers, def.Wrapper.Binary)
		plan.Wrappers = append(plan.Wrappers, def.Wrapper.FixedArgs...)

		if def.Kind == tweaks.KindExpander {
			for j := range def.Children {
				child := &def.Children[j]
				if len(child.Arg) == 0 {
					continue
				}
				plan.Wrappers = append(plan.Wrappers, expandChildArgs(child, values[child.ID])...)
			}
		}

		if def.Wrapper.Separator != "" {
			plan.Wrappers = append(plan.Wrappers, def.Wrapper.Separator)
		}
	}

	if !includeWarnings {
		return
	}

	// Declarative conflict and API hint warnings evaluated against effective tweak states.
	emittedWarn := make(map[string]bool)
	for _, def := range reg.All() {
		if !parentExpanderActiveValues(reg, def.ID, values) || !isEffectivelyActiveValue(def, values[def.ID]) {
			continue
		}

		for _, rule := range def.Conflicts {
			if emittedWarn[rule.Code] {
				continue
			}
			otherDef, ok := reg.Lookup(rule.With)
			if !ok {
				continue
			}
			if parentExpanderActiveValues(reg, otherDef.ID, values) && isEffectivelyActiveValue(otherDef, values[otherDef.ID]) {
				plan.Warnings = append(plan.Warnings, Warning{
					Code:     rule.Code,
					Severity: WarningSeverity(rule.Severity),
					Message:  rule.Message,
				})
				emittedWarn[rule.Code] = true
			}
		}

		if def.APIHint != nil && len(analysis.GraphicsAPIs) > 0 && !emittedWarn[def.APIHint.Code] {
			matched := false
			for _, api := range analysis.GraphicsAPIs {
				if slices.ContainsFunc(def.APIHint.PreferredAPIs, func(pref string) bool {
					return strings.EqualFold(string(api), pref)
				}) {
					matched = true
					break
				}
			}
			if !matched {
				plan.Warnings = append(plan.Warnings, Warning{
					Code:     def.APIHint.Code,
					Severity: WarningSeverity(def.APIHint.Severity),
					Message:  def.APIHint.Message,
				})
				emittedWarn[def.APIHint.Code] = true
			}
		}
	}
}

func emitTweakEnvAndArgs(plan *Plan, def *tweaks.TweakDef, effectiveVal any) {
	switch def.Kind {
	case tweaks.KindBool, tweaks.KindExpander:
		if b, _ := effectiveVal.(bool); b {
			mergeEnvMap(plan.Env, def.Env, def.EnvMerge, "")
			plan.ExtraArgs = append(plan.ExtraArgs, def.GameArgs...)
		}
	case tweaks.KindEnum:
		val, _ := effectiveVal.(string)
		if opt, ok := def.OptionByValue(val); ok {
			mergeEnvMap(plan.Env, opt.Env, opt.EnvMerge, val)
			plan.ExtraArgs = append(plan.ExtraArgs, opt.GameArgs...)
		}
	case tweaks.KindInt:
		n, _ := effectiveVal.(int)
		if !(def.OmitIfZero && n == 0) {
			str := strconv.Itoa(n)
			mergeEnvMap(plan.Env, def.Env, def.EnvMerge, str)
			plan.ExtraArgs = append(plan.ExtraArgs, expandArgTemplate(def.GameArgs, str)...)
		}
	case tweaks.KindString:
		s, _ := effectiveVal.(string)
		if s != "" {
			mergeEnvMap(plan.Env, def.Env, def.EnvMerge, s)
			plan.ExtraArgs = append(plan.ExtraArgs, expandArgTemplate(def.GameArgs, s)...)
		}
	}
}

func expandChildArgs(child *tweaks.TweakDef, effectiveVal any) []string {
	switch child.Kind {
	case tweaks.KindBool:
		if b, _ := effectiveVal.(bool); b {
			return child.Arg
		}
	case tweaks.KindInt:
		n, _ := effectiveVal.(int)
		if !(child.OmitIfZero && n == 0) {
			return expandArgTemplate(child.Arg, strconv.Itoa(n))
		}
	case tweaks.KindString:
		if s, _ := effectiveVal.(string); s != "" {
			return expandArgTemplate(child.Arg, s)
		}
	case tweaks.KindEnum:
		if s, _ := effectiveVal.(string); s != "" && s != child.Default {
			return expandArgTemplate(child.Arg, s)
		}
	}
	return nil
}

func expandArgTemplate(tmpl []string, val string) []string {
	if len(tmpl) == 0 {
		return nil
	}
	out := make([]string, len(tmpl))
	for i, part := range tmpl {
		out[i] = strings.ReplaceAll(part, "{value}", val)
	}
	return out
}

func mergeEnvMap(dst map[string]string, env map[string]string, merges map[string]tweaks.EnvMerge, valSub string) {
	for _, k := range slices.Sorted(maps.Keys(env)) {
		v := env[k]
		if valSub != "" {
			v = strings.ReplaceAll(v, "{value}", valSub)
		}
		mode := merges[k]
		switch mode {
		case tweaks.EnvMergeComma:
			dst[k] = mergeDelimitedList(dst[k], v, ",")
		case tweaks.EnvMergeSemi:
			dst[k] = mergeDelimitedList(dst[k], v, ";")
		default:
			dst[k] = v
		}
	}
}

func mergeDelimitedList(existing, addition, sep string) string {
	var items []string
	seen := make(map[string]bool)
	addTokens := func(raw string) {
		for tok := range strings.SplitSeq(raw, sep) {
			t := strings.TrimSpace(tok)
			if t == "" || seen[t] {
				continue
			}
			seen[t] = true
			items = append(items, t)
		}
	}
	addTokens(existing)
	addTokens(addition)
	return strings.Join(items, sep)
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
