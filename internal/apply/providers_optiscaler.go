package apply

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/phergul/solas/internal/catalog"
	"github.com/phergul/solas/internal/fetch"
	"github.com/phergul/solas/internal/inspect"
	"github.com/phergul/solas/internal/planner"
)

// OptiScalerProvider resolves the OptiScaler main DLL, bundled companion backend DLLs,
// optional bundled fakenvapi, default OptiScaler.ini template patch, and fakenvapi.ini seed.
type OptiScalerProvider struct {
	Client  *fetch.Client
	Catalog *catalog.Client
	Version string
	Spec    *fetch.ArtifactSpec
}

func (p *OptiScalerProvider) ID() string          { return planner.ProviderIDOptiScaler }
func (p *OptiScalerProvider) DisplayName() string { return planner.ProviderOptiScaler }
func (p *OptiScalerProvider) VersionKey(_ ResolveContext) string {
	return strings.TrimSpace(p.Version)
}

func (p *OptiScalerProvider) Resolve(ctx context.Context, rctx ResolveContext, files []planner.PlannedFile) ([]ResolvedFile, error) {
	var (
		mainFiles  []planner.PlannedFile
		spoofFiles []planner.PlannedFile
	)
	for _, pf := range files {
		if pf.Role == planner.RoleSpoofing {
			spoofFiles = append(spoofFiles, pf)
		} else {
			mainFiles = append(mainFiles, pf)
		}
	}

	// If explicit local overrides cover every main OptiScaler file, skip archive bundle extraction.
	overridePaths := make(map[string]string, len(mainFiles))
	allMainOverridden := len(mainFiles) > 0
	for _, pf := range mainFiles {
		path, ok, err := lookupOverrideStrict(rctx.Overrides, pf, p.ID(), p.DisplayName())
		if err != nil {
			return nil, err
		}
		if !ok {
			allMainOverridden = false
			break
		}
		overridePaths[pf.Filename] = path
	}

	var (
		resolved []ResolvedFile
		bundle   *fetch.OptiScalerBundle
	)

	if allMainOverridden {
		for _, pf := range mainFiles {
			resolved = append(resolved, ResolvedFile{
				RelPath:  pf.Filename,
				SrcPath:  overridePaths[pf.Filename],
				Provider: p.ID(),
				Role:     pf.Role,
			})
		}
		for _, pf := range spoofFiles {
			path, ok, err := lookupOverrideStrict(rctx.Overrides, pf, p.ID(), p.DisplayName())
			if err != nil {
				return nil, err
			}
			if ok {
				resolved = append(resolved, ResolvedFile{
					RelPath:  pf.Filename,
					SrcPath:  path,
					Provider: p.ID(),
					Role:     pf.Role,
				})
			}
		}
	} else {
		b, err := p.resolveBundle(ctx, rctx.Arch, rctx.ExtractDir, rctx.Overrides)
		if err != nil {
			return nil, err
		}
		bundle = &b

		for _, pf := range mainFiles {
			resolved = append(resolved, ResolvedFile{
				RelPath:  pf.Filename,
				SrcPath:  bundle.MainDLL.Path,
				Provider: p.ID(),
				Role:     pf.Role,
			})
		}
		hasSpoofNVAPI := false
		for _, pf := range spoofFiles {
			if bundle.FakeNVAPIDLL != "" {
				resolved = append(resolved, ResolvedFile{
					RelPath:  pf.Filename,
					SrcPath:  bundle.FakeNVAPIDLL,
					Provider: p.ID(),
					Role:     pf.Role,
				})
				if strings.EqualFold(pf.Filename, "nvapi64.dll") {
					hasSpoofNVAPI = true
				}
			}
		}
		for _, compName := range slices.Sorted(maps.Keys(bundle.CompanionDLLs)) {
			resolved = append(resolved, ResolvedFile{
				RelPath:  compName,
				SrcPath:  bundle.CompanionDLLs[compName],
				Provider: p.ID(),
				Role:     "companion",
			})
		}
		if rctx.Plan.OptiScalerDLSSSpoof && bundle.FakeNVAPIDLL != "" && !hasSpoofNVAPI {
			resolved = append(resolved, ResolvedFile{
				RelPath:  "nvapi64.dll",
				SrcPath:  bundle.FakeNVAPIDLL,
				Provider: p.ID(),
				Role:     planner.RoleSpoofing,
			})
		}
	}

	if iniName, ok := findPlannedINI(rctx.Plan, "OptiScaler.ini"); ok {
		var templatePath string
		if bundle != nil {
			templatePath = bundle.DefaultINI
		}
		resolved = append(resolved, ResolvedFile{
			RelPath:  iniName,
			Provider: p.ID(),
			Role:     "ini",
			Mutable:  true,
			Config: &ConfigPatch{
				Format:       ConfigINI,
				TemplatePath: templatePath,
				Settings:     OptiScalerINISettings(rctx.Plan.OptiScalerLoadReShade),
			},
		})
	}

	if rctx.Plan.OptiScalerDLSSSpoof && bundle != nil && bundle.FakeNVAPIINI != "" {
		resolved = append(resolved, ResolvedFile{
			RelPath:  "fakenvapi.ini",
			Provider: p.ID(),
			Role:     "ini",
			Mutable:  true,
			Config: &ConfigPatch{
				Format:       ConfigTemplateOnly,
				TemplatePath: bundle.FakeNVAPIINI,
			},
		})
	}

	return resolved, nil
}

func (p *OptiScalerProvider) resolveBundle(ctx context.Context, arch inspect.Arch, extractDir string, overrides map[string]string) (fetch.OptiScalerBundle, error) {
	if path, ok, err := lookupOverrideStrict(overrides, planner.PlannedFile{Filename: "OptiScaler.dll", ProviderID: p.ID(), Provider: p.DisplayName()}, p.ID(), p.DisplayName()); err != nil {
		return fetch.OptiScalerBundle{}, err
	} else if ok {
		return fetch.OptiScalerBundle{MainDLL: fetch.Result{Path: path, FromCache: true}}, nil
	}
	if p.Client == nil {
		return fetch.OptiScalerBundle{}, fmt.Errorf("%w: fetch client is not configured", ErrArtifactUnavailable)
	}
	spec, err := p.resolveSpec(ctx)
	if err != nil {
		return fetch.OptiScalerBundle{}, wrapResolveErr(fmt.Sprintf("resolve OptiScaler (%s)", arch), err)
	}
	bundle, err := p.Client.EnsureOptiScalerBundle(ctx, spec, arch, extractDir)
	if err != nil {
		return fetch.OptiScalerBundle{}, wrapResolveErr(fmt.Sprintf("resolve OptiScaler (%s)", arch), err)
	}
	return bundle, nil
}

func (p *OptiScalerProvider) resolveSpec(ctx context.Context) (fetch.ArtifactSpec, error) {
	return resolveArchiveReleaseSpec(ctx, archiveReleaseSpecParams{
		label:          "OptiScaler",
		spec:           p.Spec,
		version:        p.Version,
		client:         p.Client,
		catalog:        p.Catalog,
		buildSpec:      fetch.OptiScalerSpec,
		cachedVersions: func(s fetch.CacheSummary) []string { return s.OptiScalerVersions },
		resolveRelease: func(ctx context.Context, preferred string, cached []string) (catalog.Release, error) {
			return p.Catalog.ResolveOptiScalerRelease(ctx, preferred, cached)
		},
		findCached: p.Client.FindCachedOptiScaler,
	})
}
