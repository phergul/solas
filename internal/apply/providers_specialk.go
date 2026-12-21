package apply

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/phergul/solas/internal/catalog"
	"github.com/phergul/solas/internal/fetch"
	"github.com/phergul/solas/internal/planner"
)

// SpecialKProvider resolves SpecialK64.dll / SpecialK32.dll to the planned primary proxy
// and patches the dynamic <primary_stem>.ini (including ReShade plugin imports when chained).
type SpecialKProvider struct {
	Client  *fetch.Client
	Catalog *catalog.Client
	Version string
	Spec    *fetch.ArtifactSpec
}

func (p *SpecialKProvider) ID() string          { return planner.ProviderIDSpecialK }
func (p *SpecialKProvider) DisplayName() string { return planner.ProviderSpecialK }
func (p *SpecialKProvider) VersionKey(_ ResolveContext) string {
	return strings.TrimSpace(p.Version)
}

func (p *SpecialKProvider) Resolve(ctx context.Context, rctx ResolveContext, files []planner.PlannedFile) ([]ResolvedFile, error) {
	var (
		resolved   = make([]ResolvedFile, 0, len(files)+1)
		fetchedDLL string
		proxyFile  string
	)

	for _, pf := range files {
		if proxyFile == "" {
			proxyFile = pf.Filename
		}
		if path, ok, err := lookupOverrideStrict(rctx.Overrides, pf, p.ID(), p.DisplayName()); err != nil {
			return nil, err
		} else if ok {
			resolved = append(resolved, ResolvedFile{
				RelPath:  pf.Filename,
				SrcPath:  path,
				Provider: p.ID(),
				Role:     pf.Role,
			})
			continue
		}

		if fetchedDLL == "" {
			if p.Client == nil {
				return nil, fmt.Errorf("%w: fetch client is not configured", ErrArtifactUnavailable)
			}
			spec, err := p.resolveSpec(ctx)
			if err != nil {
				return nil, wrapResolveErr(fmt.Sprintf("resolve Special K (%s)", rctx.Arch), err)
			}
			res, err := p.Client.EnsureSpecialK(ctx, spec, rctx.Arch, rctx.ExtractDir)
			if err != nil {
				return nil, wrapResolveErr(fmt.Sprintf("resolve Special K (%s)", rctx.Arch), err)
			}
			fetchedDLL = res.Path
		}
		resolved = append(resolved, ResolvedFile{
			RelPath:  pf.Filename,
			SrcPath:  fetchedDLL,
			Provider: p.ID(),
			Role:     pf.Role,
		})
	}

	if proxyFile != "" {
		wantINI := planner.SpecialKINIFile(proxyFile)
		iniName, ok := findPlannedINI(rctx.Plan, wantINI)
		if !ok {
			iniName = wantINI
		}
		loadReShade := rctx.Plan.SpecialKLoadReShade || planHasSpecialKReShadePlugin(rctx.Plan)
		resolved = append(resolved, ResolvedFile{
			RelPath:  iniName,
			Provider: p.ID(),
			Role:     "ini",
			Mutable:  true,
			Config: &ConfigPatch{
				Format:   ConfigINI,
				Settings: SpecialKINISettings(loadReShade, rctx.Arch),
			},
		})
	}

	return resolved, nil
}

func (p *SpecialKProvider) resolveSpec(ctx context.Context) (fetch.ArtifactSpec, error) {
	return resolveArchiveReleaseSpec(ctx, archiveReleaseSpecParams{
		label:          "Special K",
		spec:           p.Spec,
		version:        p.Version,
		client:         p.Client,
		catalog:        p.Catalog,
		buildSpec:      fetch.SpecialKSpec,
		cachedVersions: func(s fetch.CacheSummary) []string { return s.SpecialKVersions },
		resolveRelease: func(ctx context.Context, preferred string, cached []string) (catalog.Release, error) {
			return p.Catalog.ResolveSpecialKRelease(ctx, preferred, cached)
		},
		findCached: p.Client.FindCachedSpecialK,
	})
}

func planHasSpecialKReShadePlugin(plan planner.Plan) bool {
	return slices.ContainsFunc(plan.ChainedFiles, func(f planner.PlannedFile) bool {
		return strings.HasPrefix(strings.ToLower(f.Filename), "plugins/thirdparty/reshade/")
	})
}
