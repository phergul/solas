package apply

import (
	"context"
	"fmt"
	"time"

	"github.com/phergul/solas/internal/catalog"
	"github.com/phergul/solas/internal/fetch"
	"github.com/phergul/solas/internal/planner"
)

// RenoDXProvider resolves matched RenoDX .addon64 / .addon32 binaries.
type RenoDXProvider struct {
	Client  *fetch.Client
	Catalog *catalog.Client
	Spec    *fetch.ArtifactSpec
}

func (p *RenoDXProvider) ID() string                         { return planner.ProviderIDRenoDX }
func (p *RenoDXProvider) DisplayName() string                { return planner.ProviderRenoDX }
func (p *RenoDXProvider) VersionKey(_ ResolveContext) string { return "" }

func (p *RenoDXProvider) Resolve(ctx context.Context, rctx ResolveContext, files []planner.PlannedFile) ([]ResolvedFile, error) {
	resolved := make([]ResolvedFile, 0, len(files))
	for _, pf := range files {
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

		if p.Client == nil {
			return nil, fmt.Errorf("%w: fetch client is not configured", ErrArtifactUnavailable)
		}
		spec, err := p.resolveSpec(ctx, rctx.RenoDXMatch, pf)
		if err != nil {
			return nil, wrapResolveErr(fmt.Sprintf("resolve RenoDX (%s)", pf.Filename), err)
		}
		res, err := p.Client.EnsureRenoDX(ctx, spec, rctx.Arch)
		if err != nil {
			return nil, wrapResolveErr(fmt.Sprintf("resolve RenoDX (%s)", pf.Filename), err)
		}
		resolved = append(resolved, ResolvedFile{
			RelPath:  pf.Filename,
			SrcPath:  res.Path,
			Provider: p.ID(),
			Role:     pf.Role,
		})
	}
	return resolved, nil
}

func (p *RenoDXProvider) resolveSpec(ctx context.Context, match *catalog.RenoDXMatch, file planner.PlannedFile) (fetch.ArtifactSpec, error) {
	var matchName, matchURL, matchSHA string
	if match != nil {
		matchName = match.AddonName
		matchURL = match.DownloadURL
		matchSHA = match.SHA256
	}
	return resolveCatalogAssetSpec(ctx, catalogAssetSpecParams{
		wildcardErrMsg: "no matched RenoDX addon filename configured",
		spec:           p.Spec,
		catalog:        p.Catalog,
		filename:       file.Filename,
		matchName:      matchName,
		matchURL:       matchURL,
		matchSHA:       matchSHA,
		refreshMask:    catalog.SourceRenoDX,
		hasData:        func(idx catalog.Index) bool { return idx.HasRenoDXData() },
		isFresh: func(idx catalog.Index, now time.Time, ttl time.Duration) bool {
			return idx.IsSourceFresh("renodx_mods", now, ttl) && idx.IsSourceFresh("renodx_assets", now, ttl)
		},
		resolveAsset: func(idx catalog.Index, name string) (string, string, bool) {
			asset, ok := idx.ResolveRenoDXAddon(name)
			return asset.DownloadURL, asset.SHA256, ok
		},
		buildSpec: fetch.RenoDXSpec,
	})
}
