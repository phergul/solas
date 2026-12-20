package planner

import (
	"cmp"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/phergul/solas/internal/config"
	"github.com/phergul/solas/internal/inspect"
	"github.com/phergul/solas/internal/tweaks"
)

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
