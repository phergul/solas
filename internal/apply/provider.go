package apply

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"strings"

	"github.com/phergul/solas/internal/catalog"
	"github.com/phergul/solas/internal/fetch"
	"github.com/phergul/solas/internal/inspect"
	"github.com/phergul/solas/internal/planner"
)

// FileRoot identifies the base directory anchoring a ResolvedFile's RelPath.
type FileRoot string

const (
	// RootTarget anchors RelPath to Request.TargetDir (the default).
	RootTarget FileRoot = ""
)

// ConfigFormat selects how a ResolvedFile's ConfigPatch is applied on disk.
type ConfigFormat string

const (
	// ConfigINI applies surgical section/key INI updates, optionally seeding from TemplatePath.
	ConfigINI ConfigFormat = "ini"
	// ConfigTemplateOnly seeds the file from TemplatePath when absent without mutating existing files.
	ConfigTemplateOnly ConfigFormat = "template"
)

// ConfigPatch describes a surgical configuration patch or template seed for a ResolvedFile.
type ConfigPatch struct {
	Format       ConfigFormat
	TemplatePath string
	Settings     []INISetting
}

// ResolvedFile is one concrete file produced by a ModProvider for atomic staging and deployment.
type ResolvedFile struct {
	Root     FileRoot
	RelPath  string
	SrcPath  string       // verified local artifact path; empty for config-only or inline content
	Content  []byte       // optional inline bytes when SrcPath == "" and Config == nil
	Provider string       // canonical lowercase provider ID
	Role     string       // e.g. primary-proxy, chained, companion, dependency, addon, spoofing, ini, asset
	Mutable  bool         // presence-only drift check when true (runtime-rewritten configs)
	Config   *ConfigPatch // non-nil when file is surgically patched or seeded from a template
}

// ResolveContext carries read-only planning and environment metadata into ModProvider.Resolve.
type ResolveContext struct {
	Arch        inspect.Arch
	Plan        planner.Plan
	ShadersDir  string
	RenoDXMatch *catalog.RenoDXMatch
	LumaMatch   *catalog.LumaMatch
	Overrides   map[string]string
}

// ModProvider resolves planned files for a single mod family into concrete ResolvedFile entries
// (binaries, companion files, assets, and surgical config patches).
type ModProvider interface {
	ID() string
	DisplayName() string
	Resolve(ctx context.Context, rctx ResolveContext, files []planner.PlannedFile) ([]ResolvedFile, error)
	VersionKey(rctx ResolveContext) string
}

// Registry maps canonical lowercase provider IDs to ModProvider implementations.
type Registry struct {
	providers      map[string]ModProvider
	LocalOverrides map[string]string
}

// NewRegistry creates a Registry populated with providers.
func NewRegistry(providers ...ModProvider) *Registry {
	r := &Registry{
		providers: make(map[string]ModProvider, len(providers)),
	}
	for _, p := range providers {
		r.Register(p)
	}
	return r
}

// Register adds or replaces p in r under its normalized lowercase ID.
func (r *Registry) Register(p ModProvider) {
	if r == nil || p == nil {
		return
	}
	id := strings.ToLower(strings.TrimSpace(p.ID()))
	if id == "" {
		return
	}
	if r.providers == nil {
		r.providers = make(map[string]ModProvider)
	}
	r.providers[id] = p
}

// Lookup returns the provider registered under id (case-insensitive).
func (r *Registry) Lookup(id string) (ModProvider, bool) {
	if r == nil || len(r.providers) == 0 {
		return nil, false
	}
	p, ok := r.providers[strings.ToLower(strings.TrimSpace(id))]
	return p, ok
}

// ResolvePlan groups rctx.Plan.AllFiles() by canonical provider ID in deterministic order,
// resolves every group via its registered ModProvider, validates all returned relative paths,
// and returns the deduplicated list of ResolvedFiles alongside active provider versions.
func (r *Registry) ResolvePlan(ctx context.Context, rctx ResolveContext) ([]ResolvedFile, map[string]string, error) {
	if r == nil {
		return nil, nil, fmt.Errorf("%w: no mod provider registry configured", ErrArtifactUnavailable)
	}
	if rctx.Arch == "" || rctx.Arch == inspect.ArchUnknown {
		rctx.Arch = inspect.ArchX64
	}
	rctx.Overrides = mergeOverrides(r.LocalOverrides, rctx.Overrides)

	planned := rctx.Plan.AllFiles()
	if len(planned) == 0 {
		return nil, nil, nil
	}

	var providerOrder []string
	grouped := make(map[string][]planner.PlannedFile)
	for _, pf := range planned {
		if strings.ContainsAny(pf.Filename, "*?") {
			return nil, nil, fmt.Errorf("%w: unresolved wildcard filename %q (%s)", ErrArtifactUnavailable, pf.Filename, pf.Provider)
		}
		normRel, err := validateRelPath(pf.Filename)
		if err != nil {
			return nil, nil, err
		}
		pf.Filename = normRel
		pid := pf.EffectiveProviderID()
		if pid == "" {
			return nil, nil, fmt.Errorf("%w: %s has no provider ID", ErrArtifactUnavailable, normRel)
		}
		if _, seen := grouped[pid]; !seen {
			providerOrder = append(providerOrder, pid)
		}
		grouped[pid] = append(grouped[pid], pf)
	}

	var (
		resolvedFiles   []ResolvedFile
		resolvedConfigs []ResolvedFile
		seenRel         = make(map[string]bool)
		versions        = make(map[string]string)
	)

	for _, pid := range providerOrder {
		prov, ok := r.Lookup(pid)
		if !ok {
			return nil, nil, fmt.Errorf("%w: no mod provider registered for %q", ErrArtifactUnavailable, pid)
		}
		label := prov.DisplayName()
		if label == "" {
			label = prov.ID()
		}
		fetch.ReportProgress(ctx, fetch.Progress{Stage: "Resolving " + label, Indeterminate: true})

		items, err := prov.Resolve(ctx, rctx, grouped[pid])
		if err != nil {
			return nil, nil, err
		}
		if ver := strings.TrimSpace(prov.VersionKey(rctx)); ver != "" {
			versions[prov.ID()] = ver
		}

		for _, rf := range items {
			if rf.Root != RootTarget {
				return nil, nil, fmt.Errorf("unsupported file root %q for %s", rf.Root, rf.RelPath)
			}
			normRel, err := validateRelPath(rf.RelPath)
			if err != nil {
				return nil, nil, fmt.Errorf("provider %s emitted invalid path: %w", prov.ID(), err)
			}
			rf.RelPath = normRel
			if strings.TrimSpace(rf.Provider) == "" {
				rf.Provider = prov.ID()
			}
			key := strings.ToLower(normRel)
			if seenRel[key] {
				continue
			}
			seenRel[key] = true
			if rf.Config != nil {
				resolvedConfigs = append(resolvedConfigs, rf)
			} else {
				resolvedFiles = append(resolvedFiles, rf)
			}
		}
	}

	resolved := append(resolvedFiles, resolvedConfigs...)
	return resolved, versions, nil
}

func mergeOverrides(base, extra map[string]string) map[string]string {
	if len(base) == 0 && len(extra) == 0 {
		return nil
	}
	out := make(map[string]string, len(base)+len(extra))
	maps.Copy(out, base)
	maps.Copy(out, extra)
	return out
}

func lookupOverrideStrict(overrides map[string]string, file planner.PlannedFile, providerID, displayName string) (string, bool, error) {
	if len(overrides) == 0 {
		return "", false, nil
	}
	candidates := []string{
		file.Filename,
		strings.ToLower(file.Filename),
		providerID,
		file.Provider,
		strings.ToLower(file.Provider),
		displayName,
		strings.ToLower(displayName),
	}
	for _, key := range candidates {
		if key == "" {
			continue
		}
		if p := strings.TrimSpace(overrides[key]); p != "" {
			fi, err := os.Stat(p)
			if err != nil || fi.IsDir() {
				return "", true, fmt.Errorf("%w: local override %q for %s is missing or not a file", ErrArtifactUnavailable, p, key)
			}
			return p, true, nil
		}
	}
	return "", false, nil
}

func wrapResolveErr(label string, err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, ErrArtifactUnavailable) {
		return fmt.Errorf("%s: %w", label, err)
	}
	if errors.Is(err, fetch.ErrMissingSource) || errors.Is(err, catalog.ErrNoVersionAvailable) {
		return fmt.Errorf("%w: %s: %w", ErrArtifactUnavailable, label, err)
	}
	return fmt.Errorf("%s: %w", label, err)
}
