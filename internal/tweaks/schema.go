package tweaks

// Kind identifies the value domain and GTK/Libadwaita widget for a tweak.
type Kind string

const (
	KindBool     Kind = "bool"
	KindEnum     Kind = "enum"
	KindInt      Kind = "int"
	KindString   Kind = "string"
	KindExpander Kind = "expander"
)

// EnvMerge specifies how multiple tweaks writing the same environment variable combine values.
type EnvMerge string

const (
	EnvMergeReplace EnvMerge = ""
	EnvMergeComma   EnvMerge = "comma"
	EnvMergeSemi    EnvMerge = "semi"
)

// GroupDef defines a tweak category or preset section in the game detail view.
type GroupDef struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Preset bool   `json:"preset,omitempty"`
}

// HostRequirement declares a host session or tool prerequisite for a tweak or enum option.
type HostRequirement struct {
	Session      string   `json:"session,omitempty"`
	Binary       string   `json:"binary,omitempty"`
	AnyBinary    []string `json:"any_binary,omitempty"`
	VulkanLayers []string `json:"vulkan_layers,omitempty"`
	Library      string   `json:"library,omitempty"`
	Label        string   `json:"label,omitempty"`
}

// HasToolProbe reports whether req checks for a binary, Vulkan layer, or shared library.
func (r *HostRequirement) HasToolProbe() bool {
	if r == nil {
		return false
	}
	return r.Binary != "" || len(r.AnyBinary) > 0 || len(r.VulkanLayers) > 0 || r.Library != ""
}

// ToolLabel returns a human-readable label for a missing host tool.
func (r *HostRequirement) ToolLabel() string {
	if r == nil {
		return ""
	}
	if r.Label != "" {
		return r.Label
	}
	if r.Binary != "" {
		return r.Binary
	}
	if len(r.AnyBinary) > 0 {
		return r.AnyBinary[0]
	}
	if r.Library != "" {
		return r.Library
	}
	if len(r.VulkanLayers) > 0 {
		return r.VulkanLayers[0]
	}
	return "required tool"
}

// WrapperDef describes a launch wrapper command (e.g. gamescope, gamemoderun, mangohud).
type WrapperDef struct {
	Binary    string   `json:"binary"`
	Priority  int      `json:"priority"`
	FixedArgs []string `json:"fixed_args,omitempty"`
	Separator string   `json:"separator,omitempty"`
}

// EnumOption defines one selectable value on a KindEnum tweak.
type EnumOption struct {
	Value      string              `json:"value"`
	Label      string              `json:"label"`
	ImplyLabel string              `json:"imply_label,omitempty"`
	Subtitle   string              `json:"subtitle,omitempty"`
	Requires   *HostRequirement    `json:"requires,omitempty"`
	Env        map[string]string   `json:"env,omitempty"`
	EnvMerge   map[string]EnvMerge `json:"env_merge,omitempty"`
	GameArgs   []string            `json:"game_args,omitempty"`
	Implies    map[string]any      `json:"implies,omitempty"`
}

// EffectiveImplyLabel returns the display label used when this option implies another tweak.
func (o EnumOption) EffectiveImplyLabel() string {
	if o.ImplyLabel != "" {
		return o.ImplyLabel
	}
	return o.Label
}

// ConflictRule declares a plan warning emitted when two tweaks are both effectively active.
type ConflictRule struct {
	With     string `json:"with"`
	Code     string `json:"code"`
	Severity string `json:"severity"`
	Message  string `json:"message"`
}

// APIHint declares an informational or warning notice when a tweak targets specific graphics APIs.
type APIHint struct {
	PreferredAPIs []string `json:"preferred_apis"`
	Code          string   `json:"code"`
	Severity      string   `json:"severity"`
	Message       string   `json:"message"`
}

// TweakDef describes a single schema-driven runtime option (or expander container).
type TweakDef struct {
	ID                   string              `json:"id"`
	Group                string              `json:"group,omitempty"`
	Title                string              `json:"title"`
	ImplyLabel           string              `json:"imply_label,omitempty"`
	Subtitle             string              `json:"subtitle,omitempty"`
	PreferredGPUSubtitle string              `json:"preferred_gpu_subtitle,omitempty"`
	Kind                 Kind                `json:"kind"`
	Default              any                 `json:"default,omitempty"`
	Min                  int                 `json:"min,omitempty"`
	Max                  int                 `json:"max,omitempty"`
	Step                 int                 `json:"step,omitempty"`
	PageStep             int                 `json:"page_step,omitempty"`
	Options              []EnumOption        `json:"options,omitempty"`
	Requires             *HostRequirement    `json:"requires,omitempty"`
	PreferredGPU         string              `json:"preferred_gpu,omitempty"`
	APIHint              *APIHint            `json:"api_hint,omitempty"`
	AppliesToNative      *bool               `json:"applies_to_native,omitempty"`
	Env                  map[string]string   `json:"env,omitempty"`
	EnvMerge             map[string]EnvMerge `json:"env_merge,omitempty"`
	Wrapper              *WrapperDef         `json:"wrapper,omitempty"`
	Arg                  []string            `json:"arg,omitempty"`
	OmitIfZero           bool                `json:"omit_if_zero,omitempty"`
	GameArgs             []string            `json:"game_args,omitempty"`
	Implies              map[string]any      `json:"implies,omitempty"`
	Conflicts            []ConflictRule      `json:"conflicts,omitempty"`
	Children             []TweakDef          `json:"children,omitempty"`
}

// EffectiveImplyLabel returns the display label used when this tweak implies another tweak.
func (t *TweakDef) EffectiveImplyLabel() string {
	if t.ImplyLabel != "" {
		return t.ImplyLabel
	}
	return t.Title
}

// OptionByValue looks up an EnumOption on a KindEnum tweak.
func (t *TweakDef) OptionByValue(val string) (EnumOption, bool) {
	for _, opt := range t.Options {
		if opt.Value == val {
			return opt, true
		}
	}
	return EnumOption{}, false
}

// OptionIndex returns the 0-based index of val in Options, or 0 if not found.
func (t *TweakDef) OptionIndex(val string) uint32 {
	for i, opt := range t.Options {
		if opt.Value == val {
			return uint32(i)
		}
	}
	return 0
}
