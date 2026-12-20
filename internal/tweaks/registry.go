package tweaks

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"math"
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
