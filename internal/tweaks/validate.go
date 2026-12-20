package tweaks

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

func (r *Registry) initAndValidate() error {
	if r.Version != 1 {
		return fmt.Errorf("unsupported tweaks schema version %d (want 1)", r.Version)
	}

	r.groupByID = make(map[string]*GroupDef, len(r.Groups))
	for i := range r.Groups {
		g := &r.Groups[i]
		g.ID = strings.TrimSpace(g.ID)
		g.Title = strings.TrimSpace(g.Title)
		if g.ID == "" {
			return fmt.Errorf("group at index %d has empty id", i)
		}
		if g.Title == "" {
			return fmt.Errorf("group %q has empty title", g.ID)
		}
		if _, dup := r.groupByID[g.ID]; dup {
			return fmt.Errorf("duplicate group id %q", g.ID)
		}
		r.groupByID[g.ID] = g
	}

	r.byID = make(map[string]*TweakDef, len(r.Tweaks)*2)
	r.parentOf = make(map[string]string)
	r.wrapperBinaries = make(map[string]bool)
	r.all = nil

	for i := range r.Tweaks {
		t := &r.Tweaks[i]
		if err := r.registerTweak(t, ""); err != nil {
			return err
		}
		if t.Kind == KindExpander {
			for j := range t.Children {
				child := &t.Children[j]
				if child.Kind == KindExpander {
					return fmt.Errorf("child tweak %q under %q cannot be kind expander", child.ID, t.ID)
				}
				child.Group = t.Group
				if err := r.registerTweak(child, t.ID); err != nil {
					return err
				}
			}
		} else if len(t.Children) > 0 {
			return fmt.Errorf("tweak %q has children but kind is %q (must be expander)", t.ID, t.Kind)
		}
	}

	// Second pass: validate implies and conflict references now that all IDs are registered.
	for _, def := range r.all {
		if err := r.validateImpliesMap(def.ID, def.Implies); err != nil {
			return err
		}
		for i := range def.Options {
			if err := r.validateImpliesMap(def.ID+"="+def.Options[i].Value, def.Options[i].Implies); err != nil {
				return err
			}
		}
		for _, c := range def.Conflicts {
			if _, ok := r.byID[c.With]; !ok {
				return fmt.Errorf("tweak %q conflict references unknown tweak %q", def.ID, c.With)
			}
			if c.Code == "" || c.Message == "" {
				return fmt.Errorf("tweak %q conflict with %q missing code or message", def.ID, c.With)
			}
			switch c.Severity {
			case "info", "warning", "danger":
			default:
				return fmt.Errorf("tweak %q conflict %q has invalid severity %q", def.ID, c.Code, c.Severity)
			}
		}
		if def.APIHint != nil {
			if len(def.APIHint.PreferredAPIs) == 0 || def.APIHint.Code == "" || def.APIHint.Message == "" {
				return fmt.Errorf("tweak %q has incomplete api_hint", def.ID)
			}
			switch def.APIHint.Severity {
			case "info", "warning", "danger":
			default:
				return fmt.Errorf("tweak %q api_hint has invalid severity %q", def.ID, def.APIHint.Severity)
			}
		}
	}

	if err := r.validateAcyclicImplies(); err != nil {
		return err
	}

	return nil
}

func (r *Registry) registerTweak(t *TweakDef, parentID string) error {
	t.ID = strings.TrimSpace(t.ID)
	t.Title = strings.TrimSpace(t.Title)
	if t.ID == "" {
		return errors.New("tweak has empty id")
	}
	if t.Title == "" {
		return fmt.Errorf("tweak %q has empty title", t.ID)
	}
	if _, dup := r.byID[t.ID]; dup {
		return fmt.Errorf("duplicate tweak id %q", t.ID)
	}

	if parentID == "" {
		if _, ok := r.groupByID[t.Group]; !ok {
			return fmt.Errorf("tweak %q references unknown group %q", t.ID, t.Group)
		}
	}

	if err := validateEnvMerge(t.ID, t.EnvMerge); err != nil {
		return err
	}

	switch t.Kind {
	case KindBool, KindExpander:
		if t.Default == nil {
			t.Default = false
		}
		b, ok := t.Default.(bool)
		if !ok {
			return fmt.Errorf("tweak %q default must be bool", t.ID)
		}
		t.Default = b

	case KindInt:
		if t.Min > t.Max {
			return fmt.Errorf("tweak %q has min %d > max %d", t.ID, t.Min, t.Max)
		}
		if t.Step <= 0 {
			t.Step = 1
		}
		if t.PageStep <= 0 {
			t.PageStep = max(t.Step, 10)
		}
		if t.Default == nil {
			t.Default = t.Min
		}
		iv, ok := coerceInt(t.Default)
		if !ok {
			return fmt.Errorf("tweak %q default must be integer", t.ID)
		}
		if iv < t.Min || iv > t.Max {
			return fmt.Errorf("tweak %q default %d outside [%d, %d]", t.ID, iv, t.Min, t.Max)
		}
		t.Default = iv

	case KindString:
		if t.Default == nil {
			t.Default = ""
		}
		sv, ok := t.Default.(string)
		if !ok {
			return fmt.Errorf("tweak %q default must be string", t.ID)
		}
		t.Default = sv

	case KindEnum:
		if len(t.Options) == 0 {
			return fmt.Errorf("enum tweak %q must define at least one option", t.ID)
		}
		seenOpt := make(map[string]bool, len(t.Options))
		for i := range t.Options {
			opt := &t.Options[i]
			if opt.Value == "" || opt.Label == "" {
				return fmt.Errorf("enum tweak %q option %d missing value or label", t.ID, i)
			}
			if seenOpt[opt.Value] {
				return fmt.Errorf("enum tweak %q has duplicate option value %q", t.ID, opt.Value)
			}
			seenOpt[opt.Value] = true
			if err := validateEnvMerge(t.ID+"="+opt.Value, opt.EnvMerge); err != nil {
				return err
			}
		}
		if t.Default == nil {
			t.Default = t.Options[0].Value
		}
		sv, ok := t.Default.(string)
		if !ok || !seenOpt[sv] {
			return fmt.Errorf("enum tweak %q default %v not in options", t.ID, t.Default)
		}
		t.Default = sv

	default:
		return fmt.Errorf("tweak %q has invalid kind %q", t.ID, t.Kind)
	}

	r.byID[t.ID] = t
	if parentID != "" {
		r.parentOf[t.ID] = parentID
	}
	if t.Wrapper != nil && strings.TrimSpace(t.Wrapper.Binary) != "" {
		r.wrapperBinaries[strings.TrimSpace(t.Wrapper.Binary)] = true
	}
	r.all = append(r.all, t)
	return nil
}

func validateEnvMerge(owner string, merges map[string]EnvMerge) error {
	for k, m := range merges {
		switch m {
		case EnvMergeReplace, EnvMergeComma, EnvMergeSemi:
		default:
			return fmt.Errorf("%s has invalid env_merge %q for %q", owner, m, k)
		}
	}
	return nil
}

func (r *Registry) validateImpliesMap(owner string, implies map[string]any) error {
	for targetID, rawVal := range implies {
		target, ok := r.byID[targetID]
		if !ok {
			return fmt.Errorf("%s implies unknown tweak %q", owner, targetID)
		}
		norm, valid := normalizeForDef(target, rawVal)
		if !valid {
			return fmt.Errorf("%s implies invalid value %v for %q (%s)", owner, rawVal, targetID, target.Kind)
		}
		implies[targetID] = norm
	}
	return nil
}

func (r *Registry) validateAcyclicImplies() error {
	adj := make(map[string][]string, len(r.all))
	for _, def := range r.all {
		for target := range def.Implies {
			adj[def.ID] = append(adj[def.ID], target)
		}
		for _, opt := range def.Options {
			for target := range opt.Implies {
				adj[def.ID] = append(adj[def.ID], target)
			}
		}
		slices.Sort(adj[def.ID])
		adj[def.ID] = slices.Compact(adj[def.ID])
	}

	const (
		unvisited = 0
		visiting  = 1
		visited   = 2
	)
	state := make(map[string]int, len(r.all))
	var dfs func(id string) error
	dfs = func(id string) error {
		state[id] = visiting
		for _, next := range adj[id] {
			if state[next] == visiting {
				return fmt.Errorf("cyclic implies detected involving %q -> %q", id, next)
			}
			if state[next] == unvisited {
				if err := dfs(next); err != nil {
					return err
				}
			}
		}
		state[id] = visited
		return nil
	}

	for _, def := range r.all {
		if state[def.ID] == unvisited {
			if err := dfs(def.ID); err != nil {
				return err
			}
		}
	}
	return nil
}
