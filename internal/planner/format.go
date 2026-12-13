package planner

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/phergul/solas/internal/config"
)

// MergeWineDLLOverrides merges two semicolon-separated WINEDLLOVERRIDES strings by
// appending additions after existing entries without clobbering existing entries or
// repeating identical segments.
func MergeWineDLLOverrides(existing, additions string) string {
	var (
		out  []string
		seen = make(map[string]struct{})
	)

	addParts := func(raw string) {
		for part := range strings.SplitSeq(raw, ";") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			key := strings.ToLower(part)
			if _, exists := seen[key]; exists {
				continue
			}
			seen[key] = struct{}{}
			out = append(out, part)
		}
	}

	addParts(existing)
	addParts(additions)
	return strings.Join(out, ";")
}

// EnvKeys returns the sorted keys of Plan.Env.
func (p Plan) EnvKeys() []string {
	if len(p.Env) == 0 {
		return nil
	}
	return slices.Sorted(maps.Keys(p.Env))
}

// EffectiveCommand builds the full wrapped argv around baseCmd (defaulting to ["%command%"]).
func (p Plan) EffectiveCommand(baseCmd []string) []string {
	if len(baseCmd) == 0 {
		baseCmd = []string{"%command%"}
	}
	out := make([]string, 0, len(p.Wrappers)+len(baseCmd)+len(p.ExtraArgs))
	out = append(out, p.Wrappers...)
	out = append(out, baseCmd...)
	out = append(out, p.ExtraArgs...)
	return out
}

// CommandPreview renders a deterministic single-line launch preview string.
func (p Plan) CommandPreview() string {
	var parts []string
	for _, k := range p.EnvKeys() {
		parts = append(parts, k+"="+config.QuoteShellWord(p.Env[k]))
	}
	for _, tok := range p.EffectiveCommand(nil) {
		if tok == "%command%" {
			parts = append(parts, tok)
		} else {
			parts = append(parts, config.QuoteShellWord(tok))
		}
	}
	return strings.Join(parts, " ")
}

// Summary returns a concise human-readable overview of active env vars, wrappers, mods, and args.
func (p Plan) Summary() string {
	var parts []string

	envCount := len(p.Env)
	if p.PrimaryProxy.Filename != "" && p.WineDLLOverrides != "" {
		if _, ok := p.Env["WINEDLLOVERRIDES"]; ok {
			envCount--
		}
	}
	switch envCount {
	case 0:
	case 1:
		parts = append(parts, "1 env var")
	default:
		parts = append(parts, fmt.Sprintf("%d env vars", envCount))
	}

	for _, tok := range p.Wrappers {
		switch tok {
		case "gamescope", "gamemoderun", "mangohud":
			parts = append(parts, tok)
		}
	}

	if p.PrimaryProxy.Filename != "" {
		providers := []string{p.PrimaryProxy.Provider}
		for _, f := range p.ChainedFiles {
			if f.Role != RoleDependency && f.Provider != "" {
				providers = append(providers, f.Provider)
			}
		}
		parts = append(parts, fmt.Sprintf("%s (%s)", p.PrimaryProxy.Filename, strings.Join(providers, " + ")))
	}

	switch len(p.ExtraArgs) {
	case 0:
	case 1:
		parts = append(parts, "1 game arg")
	default:
		parts = append(parts, fmt.Sprintf("%d game args", len(p.ExtraArgs)))
	}

	if len(parts) == 0 {
		return "No launch overrides configured"
	}
	return strings.Join(parts, ", ")
}

// DLLChainSummary returns a concise human-readable summary of the planned DLL chain.
func (p Plan) DLLChainSummary() string {
	if p.PrimaryProxy.Filename == "" {
		return "None"
	}
	primary := fmt.Sprintf("%s (%s)", p.PrimaryProxy.Filename, p.PrimaryProxy.Provider)
	if len(p.ChainedFiles) == 0 {
		return primary
	}
	chained := make([]string, len(p.ChainedFiles))
	for i, f := range p.ChainedFiles {
		if f.Role == RoleChained || f.Role == RoleAltProxy {
			chained[i] = fmt.Sprintf("%s (%s)", f.Filename, f.Provider)
		} else {
			chained[i] = f.Filename
		}
	}
	return primary + " → " + strings.Join(chained, " + ")
}

// ApplySignature returns a deterministic fingerprint of deployed files and INI parameters
// so status checks detect pending changes when chaining or spoofing options change.
func (p Plan) ApplySignature() string {
	if p.PrimaryProxy.Filename == "" {
		return ""
	}
	parts := []string{p.DLLChainSummary()}
	if p.OptiScalerLoadReShade {
		parts = append(parts, "load_reshade=true")
	}
	if p.OptiScalerDLSSSpoof {
		parts = append(parts, "dlss_spoof=true")
	}
	return strings.Join(parts, ";")
}

// HasPendingChanges reports whether the planned mod deployment differs from the currently applied state.
func (p Plan) HasPendingChanges(applied bool, appliedSignature, appliedSummary string) bool {
	planned := p.PrimaryProxy.Filename != ""
	if !applied {
		return planned
	}
	if !planned {
		return true
	}
	if appliedSignature != "" {
		plannedSig := p.ApplySignature()
		return plannedSig != "" && appliedSignature != plannedSig
	}
	plannedSummary := p.DLLChainSummary()
	return appliedSummary != "" && plannedSummary != "" && appliedSummary != plannedSummary
}

func dllOverrideName(filename string) string {
	lower := strings.ToLower(strings.TrimSpace(filename))
	return strings.TrimSuffix(lower, ".dll")
}
