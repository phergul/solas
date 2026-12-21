package planner

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/phergul/solas/internal/safeio"
	"github.com/phergul/solas/internal/tweaks"
)

// MergeWineDLLOverrides merges two semicolon-separated WINEDLLOVERRIDES strings by
// deduplicating by DLL name so additions replace conflicting earlier overrides for the
// same DLL while preserving unrelated entries in order.
func MergeWineDLLOverrides(existing, additions string) string {
	var (
		out      []string
		idxByKey = make(map[string]int)
	)

	addParts := func(raw string) {
		for part := range strings.SplitSeq(raw, ";") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			lhs, rhs, hasEq := strings.Cut(part, "=")
			if !hasEq {
				key := strings.ToLower(part)
				if idx, exists := idxByKey[key]; exists {
					out[idx] = part
				} else {
					idxByKey[key] = len(out)
					out = append(out, part)
				}
				continue
			}
			mode := strings.TrimSpace(rhs)
			for dll := range strings.SplitSeq(lhs, ",") {
				dll = strings.TrimSpace(dll)
				if dll == "" {
					continue
				}
				key := dllOverrideName(dll)
				entry := dll + "=" + mode
				if idx, exists := idxByKey[key]; exists {
					out[idx] = entry
				} else {
					idxByKey[key] = len(out)
					out = append(out, entry)
				}
			}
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
		parts = append(parts, k+"="+safeio.QuoteShellWord(p.Env[k]))
	}
	for _, tok := range p.EffectiveCommand(nil) {
		if tok == "%command%" {
			parts = append(parts, tok)
		} else {
			parts = append(parts, safeio.QuoteShellWord(tok))
		}
	}
	return strings.Join(parts, " ")
}

// AllFiles returns all planned files in deterministic order (primary proxy followed by chained files).
func (p Plan) AllFiles() []PlannedFile {
	n := len(p.ChainedFiles)
	if p.PrimaryProxy.Filename != "" {
		n++
	}
	if n == 0 {
		return nil
	}
	out := make([]PlannedFile, 0, n)
	if p.PrimaryProxy.Filename != "" {
		out = append(out, p.PrimaryProxy)
	}
	out = append(out, p.ChainedFiles...)
	return out
}

// HasFileMods reports whether the plan deploys any files into the game directory.
func (p Plan) HasFileMods() bool {
	return p.PrimaryProxy.Filename != "" || len(p.ChainedFiles) > 0
}

// Summary returns a concise human-readable overview of active env vars, wrappers, mods, and args.
func (p Plan) Summary() string {
	var parts []string

	envCount := len(p.Env)
	if p.HasFileMods() && p.WineDLLOverrides != "" {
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

	reg := tweaks.Default()
	for _, tok := range p.Wrappers {
		if reg.IsKnownWrapper(tok) {
			parts = append(parts, tok)
		}
	}

	if p.PrimaryProxy.Filename != "" {
		providers := []string{p.PrimaryProxy.Provider}
		var altProxies []string
		for _, f := range p.ChainedFiles {
			if f.Role == RoleAltProxy {
				if f.Provider != "" {
					altProxies = append(altProxies, fmt.Sprintf("%s (%s)", f.Filename, f.Provider))
				} else {
					altProxies = append(altProxies, f.Filename)
				}
				continue
			}
			if f.Role != RoleDependency && f.Role != RoleSpoofing && f.Provider != "" {
				providers = append(providers, f.Provider)
			}
		}
		parts = append(parts, fmt.Sprintf("%s (%s)", p.PrimaryProxy.Filename, strings.Join(providers, " + ")))
		parts = append(parts, altProxies...)
	} else if len(p.ChainedFiles) > 0 {
		var providers []string
		for _, f := range p.ChainedFiles {
			if f.Provider != "" && !slices.Contains(providers, f.Provider) {
				providers = append(providers, f.Provider)
			}
		}
		if len(providers) > 0 {
			parts = append(parts, strings.Join(providers, " + "))
		}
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
	if !p.HasFileMods() {
		return "None"
	}
	if p.PrimaryProxy.Filename == "" {
		items := make([]string, len(p.ChainedFiles))
		for i, f := range p.ChainedFiles {
			if f.Provider != "" {
				items[i] = fmt.Sprintf("%s (%s)", f.Filename, f.Provider)
			} else {
				items[i] = f.Filename
			}
		}
		return strings.Join(items, " + ")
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

// ApplySignature returns a deterministic structured machine fingerprint of deployed files,
// target architecture, and INI parameters so status checks detect pending changes reliably.
func (p Plan) ApplySignature() string {
	return p.ApplySignatureWithVersions(nil)
}

// ApplySignatureWithVersions returns a deterministic structured machine fingerprint including
// pinned provider versions for providers active in this plan.
func (p Plan) ApplySignatureWithVersions(versions map[string]string) string {
	if !p.HasFileMods() {
		return ""
	}
	parts := []string{
		"v3",
		"arch=" + string(p.Arch),
	}
	activeProviders := make(map[string]bool)
	if p.PrimaryProxy.Filename != "" {
		pid := p.PrimaryProxy.EffectiveProviderID()
		if pid != "" {
			activeProviders[pid] = true
		}
		parts = append(parts, fmt.Sprintf("primary=%s:%s:%s", strings.ToLower(p.PrimaryProxy.Filename), pid, p.PrimaryProxy.Role))
	}
	if len(p.ChainedFiles) > 0 {
		chained := make([]string, len(p.ChainedFiles))
		for i, f := range p.ChainedFiles {
			pid := f.EffectiveProviderID()
			if pid != "" {
				activeProviders[pid] = true
			}
			chained[i] = fmt.Sprintf("%s:%s:%s", strings.ToLower(f.Filename), pid, f.Role)
		}
		parts = append(parts, "chained="+strings.Join(chained, ","))
	}
	if p.OptiScalerLoadReShade {
		parts = append(parts, "load_reshade=true")
	}
	if p.OptiScalerDLSSSpoof {
		parts = append(parts, "dlss_spoof=true")
	}
	if p.SpecialKLoadReShade {
		parts = append(parts, "specialk_load_reshade=true")
	}
	if len(versions) > 0 {
		var verParts []string
		for _, pid := range slices.Sorted(maps.Keys(activeProviders)) {
			if v := strings.TrimSpace(versions[pid]); v != "" {
				verParts = append(verParts, pid+"="+v)
			}
		}
		if len(verParts) > 0 {
			parts = append(parts, "ver="+strings.Join(verParts, ","))
		}
	}
	return strings.Join(parts, "|")
}

// HasPendingChanges reports whether the planned mod deployment differs from the currently applied state.
func (p Plan) HasPendingChanges(applied bool, appliedSignature, appliedSummary string, versions map[string]string) bool {
	planned := p.HasFileMods()
	if !applied {
		return planned
	}
	if !planned {
		return true
	}
	if appliedSignature != "" {
		plannedSig := p.ApplySignatureWithVersions(versions)
		return plannedSig != "" && appliedSignature != plannedSig
	}
	plannedSummary := p.DLLChainSummary()
	return appliedSummary != "" && plannedSummary != "" && appliedSummary != plannedSummary
}

// HasTargetDirChanged reports whether an applied deployment targets a different directory
// than the currently planned target directory (for example after switching TargetExe).
func (p Plan) HasTargetDirChanged(applied bool, appliedTargetDir, plannedTargetDir string) bool {
	if !applied || !p.HasFileMods() {
		return false
	}
	appliedDir := strings.TrimSpace(appliedTargetDir)
	plannedDir := strings.TrimSpace(plannedTargetDir)
	if appliedDir == "" || plannedDir == "" {
		return false
	}
	return filepath.Clean(appliedDir) != filepath.Clean(plannedDir)
}

func dllOverrideName(filename string) string {
	lower := strings.ToLower(strings.TrimSpace(filename))
	return strings.TrimSuffix(lower, ".dll")
}
