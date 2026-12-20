package apply

import (
	"context"
	"fmt"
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
			res, err := p.Client.EnsureSpecialK(ctx, spec, rctx.Arch)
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
	if p.Spec != nil {
		return *p.Spec, nil
	}

	// Honor explicit environment overrides even when catalog is unavailable.
	if envSpec, err := fetch.SpecialKSpec(p.Version, "", ""); err == nil &&
		(envSpec.LocalPath != "" || envSpec.URL != "") {
		return envSpec, nil
	}

	var cachedVersions []string
	if summary, err := p.Client.InspectCache(); err == nil {
		cachedVersions = summary.SpecialKVersions
	}

	preferred := strings.TrimSpace(p.Version)
	var rel catalog.Release
	if p.Catalog != nil {
		resolved, err := p.Catalog.ResolveSpecialKRelease(ctx, preferred, cachedVersions)
		if err != nil {
			return fetch.ArtifactSpec{}, fmt.Errorf("%w: %w", ErrArtifactUnavailable, err)
		}
		rel = resolved
	} else {
		ver := preferred
		if ver == "" && len(cachedVersions) > 0 {
			ver = cachedVersions[0]
		}
		if ver == "" {
			return fetch.ArtifactSpec{}, fmt.Errorf("%w: no Special K release catalog or cached archive available", ErrArtifactUnavailable)
		}
		rel = catalog.Release{Version: ver}
	}

	if rel.AssetURL == "" {
		if cachedPath, ok := p.Client.FindCachedSpecialK(rel.Version); ok {
			return fetch.ArtifactSpec{
				Name:      rel.Version,
				LocalPath: cachedPath,
			}, nil
		}
		return fetch.ArtifactSpec{}, fmt.Errorf("%w: Special K release %s has no download URL and is not cached", ErrArtifactUnavailable, rel.Version)
	}

	spec, err := fetch.SpecialKSpec(rel.Version, rel.AssetURL, rel.SHA256)
	if err != nil {
		return fetch.ArtifactSpec{}, fmt.Errorf("%w: %w", ErrArtifactUnavailable, err)
	}
	return spec, nil
}

func planHasSpecialKReShadePlugin(plan planner.Plan) bool {
	for _, f := range plan.ChainedFiles {
		lower := strings.ToLower(f.Filename)
		if strings.HasPrefix(lower, "plugins/thirdparty/reshade/") {
			return true
		}
	}
	return false
}
