package tweaks

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"
)

//go:embed tweaks.json
var embeddedTweaksJSON []byte

var (
	defaultOnce     sync.Once
	defaultRegistry *Registry
)

// Registry holds the parsed and validated tweak definitions.
type Registry struct {
	Version int        `json:"version"`
	Groups  []GroupDef `json:"groups"`
	Tweaks  []TweakDef `json:"tweaks"`

	byID            map[string]*TweakDef
	parentOf        map[string]string
	all             []*TweakDef
	groupByID       map[string]*GroupDef
	wrapperBinaries map[string]bool
}

// Default returns the compiled-in tweak registry, parsed once and cached.
func Default() *Registry {
	defaultOnce.Do(func() {
		reg, err := Parse(embeddedTweaksJSON)
		if err != nil {
			panic(fmt.Sprintf("invalid embedded tweaks.json: %v", err))
		}
		defaultRegistry = reg
	})
	return defaultRegistry
}

// Parse decodes and validates a tweak registry JSON document.
func Parse(data []byte) (*Registry, error) {
	var reg Registry
	if err := json.Unmarshal(data, &reg); err != nil {
		return nil, fmt.Errorf("parse tweaks registry: %w", err)
	}
	if err := reg.initAndValidate(); err != nil {
		return nil, err
	}
	return &reg, nil
}

// Lookup returns the tweak definition for id.
func (r *Registry) Lookup(id string) (*TweakDef, bool) {
	if r == nil {
		return nil, false
	}
	def, ok := r.byID[id]
	return def, ok
}

// ParentID returns the parent expander ID for a child tweak, or "" for top-level tweaks.
func (r *Registry) ParentID(id string) string {
	if r == nil {
		return ""
	}
	return r.parentOf[id]
}

// All returns every tweak definition (top-level and children) in declaration order.
func (r *Registry) All() []*TweakDef {
	if r == nil {
		return nil
	}
	return r.all
}

// Group returns the GroupDef for groupID.
func (r *Registry) Group(groupID string) (*GroupDef, bool) {
	if r == nil {
		return nil, false
	}
	g, ok := r.groupByID[groupID]
	return g, ok
}

// IsPresetGroup reports whether groupID is marked as a preset group.
func (r *Registry) IsPresetGroup(groupID string) bool {
	g, ok := r.Group(groupID)
	return ok && g.Preset
}

// DefaultValue returns the canonical default value for id, or nil if unknown.
func (r *Registry) DefaultValue(id string) any {
	def, ok := r.Lookup(id)
	if !ok {
		return nil
	}
	return def.Default
}

// NormalizeValue validates and coerces raw to the canonical Go type for id.
// For unknown tweak IDs, it returns (raw, false).
func (r *Registry) NormalizeValue(id string, raw any) (any, bool) {
	def, ok := r.Lookup(id)
	if !ok {
		return raw, false
	}
	return normalizeForDef(def, raw)
}

// IsDefaultValue reports whether val equals the schema default for id.
// Unknown IDs return false when val is non-nil.
func (r *Registry) IsDefaultValue(id string, val any) bool {
	def, ok := r.Lookup(id)
	if !ok {
		return val == nil
	}
	norm, valid := normalizeForDef(def, val)
	if !valid {
		return true
	}
	return norm == def.Default
}

// IsKnownWrapper reports whether binary matches a WrapperDef registered in the schema.
func (r *Registry) IsKnownWrapper(binary string) bool {
	if r == nil {
		return false
	}
	return r.wrapperBinaries[binary]
}

// HostRequirements collects all HostRequirement declarations referenced by tweaks and enum options.
func (r *Registry) HostRequirements() []*HostRequirement {
	if r == nil {
		return nil
	}
	var out []*HostRequirement
	for _, def := range r.all {
		if def.Requires != nil {
			out = append(out, def.Requires)
		}
		for i := range def.Options {
			if def.Options[i].Requires != nil {
				out = append(out, def.Options[i].Requires)
			}
		}
	}
	return out
}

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

func normalizeForDef(def *TweakDef, raw any) (any, bool) {
	if raw == nil {
		return def.Default, true
	}
	switch def.Kind {
	case KindBool, KindExpander:
		b, ok := raw.(bool)
		if !ok {
			return nil, false
		}
		return b, true

	case KindInt:
		iv, ok := coerceInt(raw)
		if !ok {
			return nil, false
		}
		iv = max(iv, def.Min)
		iv = min(iv, def.Max)
		return iv, true

	case KindString:
		s, ok := raw.(string)
		if !ok {
			return nil, false
		}
		return s, true

	case KindEnum:
		s, ok := raw.(string)
		if !ok {
			return nil, false
		}
		if _, found := def.OptionByValue(s); !found {
			return nil, false
		}
		return s, true

	default:
		return nil, false
	}
}

func coerceInt(v any) (int, bool) {
	switch n := v.(type) {
	case int:
		return n, true
	case int64:
		return int(n), true
	case int32:
		return int(n), true
	case float64:
		if math.IsNaN(n) || math.IsInf(n, 0) || math.Trunc(n) != n {
			return 0, false
		}
		return int(n), true
	case json.Number:
		i, err := n.Int64()
		if err != nil {
			return 0, false
		}
		return int(i), true
	default:
		return 0, false
	}
}
