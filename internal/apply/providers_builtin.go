package apply

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/phergul/solas/internal/catalog"
	"github.com/phergul/solas/internal/fetch"
	"github.com/phergul/solas/internal/inspect"
	"github.com/phergul/solas/internal/planner"
)

// RegistryOptions configures NewDefaultRegistry with fetch/catalog clients, pinned versions,
// and optional explicit ArtifactSpecs or local file overrides.
type RegistryOptions struct {
	Client               *fetch.Client
	Catalog              *catalog.Client
	ReShadeVersion       string
	OptiScalerVersion    string
	SpecialKVersion      string
	ReShadeSpec          *fetch.ArtifactSpec
	ReShadeAddonSpec     *fetch.ArtifactSpec
	OptiScalerSpec       *fetch.ArtifactSpec
	SpecialKSpec         *fetch.ArtifactSpec
	LumaSpec             *fetch.ArtifactSpec
	D3DCompiler47X64Spec *fetch.ArtifactSpec
	LocalOverrides       map[string]string
}

// NewDefaultRegistry builds a Registry wired with all built-in Solas mod providers.
func NewDefaultRegistry(opts RegistryOptions) *Registry {
	reg := NewRegistry(
		&ReShadeProvider{
			Client:  opts.Client,
			Catalog: opts.Catalog,
			Version: strings.TrimSpace(opts.ReShadeVersion),
			Spec:    opts.ReShadeSpec,
			Addon:   false,
		},
		&ReShadeProvider{
			Client:  opts.Client,
			Catalog: opts.Catalog,
			Version: strings.TrimSpace(opts.ReShadeVersion),
			Spec:    opts.ReShadeAddonSpec,
			Addon:   true,
		},
		&OptiScalerProvider{
			Client:  opts.Client,
			Catalog: opts.Catalog,
			Version: strings.TrimSpace(opts.OptiScalerVersion),
			Spec:    opts.OptiScalerSpec,
		},
		&RenoDXProvider{
			Client:  opts.Client,
			Catalog: opts.Catalog,
		},
		&LumaProvider{
			Client:  opts.Client,
			Catalog: opts.Catalog,
			Spec:    opts.LumaSpec,
		},
		&SpecialKProvider{
			Client:  opts.Client,
			Catalog: opts.Catalog,
			Version: strings.TrimSpace(opts.SpecialKVersion),
			Spec:    opts.SpecialKSpec,
		},
		&D3DCompilerProvider{
			Client:  opts.Client,
			X64Spec: opts.D3DCompiler47X64Spec,
		},
	)
	reg.LocalOverrides = opts.LocalOverrides
	return reg
}

// D3DCompilerProvider resolves architecture-matched d3dcompiler_47.dll dependencies.
type D3DCompilerProvider struct {
	Client  *fetch.Client
	X64Spec *fetch.ArtifactSpec
	X86Spec *fetch.ArtifactSpec
}

func (p *D3DCompilerProvider) ID() string                         { return planner.ProviderIDD3DCompiler }
func (p *D3DCompilerProvider) DisplayName() string                { return planner.ProviderD3DCompiler }
func (p *D3DCompilerProvider) VersionKey(_ ResolveContext) string { return "" }

func (p *D3DCompilerProvider) Resolve(ctx context.Context, rctx ResolveContext, files []planner.PlannedFile) ([]ResolvedFile, error) {
	var (
		resolved   = make([]ResolvedFile, 0, len(files))
		fetchedDLL string
	)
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

		if fetchedDLL == "" {
			if p.Client == nil {
				return nil, fmt.Errorf("%w: fetch client is not configured", ErrArtifactUnavailable)
			}
			spec := p.specForArch(rctx.Arch)
			res, err := p.Client.EnsureD3DCompiler47(ctx, spec, rctx.Arch, rctx.ExtractDir)
			if err != nil {
				return nil, wrapResolveErr(fmt.Sprintf("resolve d3dcompiler_47.dll (%s)", rctx.Arch), err)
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
	return resolved, nil
}

func (p *D3DCompilerProvider) specForArch(arch inspect.Arch) fetch.ArtifactSpec {
	if arch == inspect.ArchX86 {
		if p.X86Spec != nil {
			return *p.X86Spec
		}
		return fetch.DefaultD3DCompiler47Spec(inspect.ArchX86)
	}
	if p.X64Spec != nil {
		return *p.X64Spec
	}
	return fetch.DefaultD3DCompiler47Spec(inspect.ArchX64)
}

type archiveReleaseSpecParams struct {
	label          string
	spec           *fetch.ArtifactSpec
	version        string
	client         *fetch.Client
	catalog        *catalog.Client
	buildSpec      func(version, assetURL, sha256 string) (fetch.ArtifactSpec, error)
	cachedVersions func(fetch.CacheSummary) []string
	resolveRelease func(ctx context.Context, preferred string, cached []string) (catalog.Release, error)
	findCached     func(version string) (string, bool)
}

func resolveArchiveReleaseSpec(ctx context.Context, params archiveReleaseSpecParams) (fetch.ArtifactSpec, error) {
	if params.spec != nil {
		return *params.spec, nil
	}

	// Honor explicit environment overrides even when catalog is unavailable.
	if envSpec, err := params.buildSpec(params.version, "", ""); err == nil &&
		(envSpec.LocalPath != "" || envSpec.URL != "") {
		return envSpec, nil
	}

	var cached []string
	if summary, err := params.client.InspectCache(); err == nil {
		cached = params.cachedVersions(summary)
	}

	preferred := strings.TrimSpace(params.version)
	var rel catalog.Release
	if params.catalog != nil {
		resolved, err := params.resolveRelease(ctx, preferred, cached)
		if err != nil {
			return fetch.ArtifactSpec{}, fmt.Errorf("%w: %w", ErrArtifactUnavailable, err)
		}
		rel = resolved
	} else {
		ver := preferred
		if ver == "" && len(cached) > 0 {
			ver = cached[0]
		}
		if ver == "" {
			return fetch.ArtifactSpec{}, fmt.Errorf("%w: no %s release catalog or cached archive available", ErrArtifactUnavailable, params.label)
		}
		rel = catalog.Release{Version: ver}
	}

	if rel.AssetURL == "" {
		if cachedPath, ok := params.findCached(rel.Version); ok {
			return fetch.ArtifactSpec{
				Name:      rel.Version,
				LocalPath: cachedPath,
			}, nil
		}
		return fetch.ArtifactSpec{}, fmt.Errorf("%w: %s release %s has no download URL and is not cached", ErrArtifactUnavailable, params.label, rel.Version)
	}

	spec, err := params.buildSpec(rel.Version, rel.AssetURL, rel.SHA256)
	if err != nil {
		return fetch.ArtifactSpec{}, fmt.Errorf("%w: %w", ErrArtifactUnavailable, err)
	}
	return spec, nil
}

type catalogAssetSpecParams struct {
	wildcardErrMsg string
	spec           *fetch.ArtifactSpec
	catalog        *catalog.Client
	filename       string
	matchName      string
	matchURL       string
	matchSHA       string
	refreshMask    catalog.SourceMask
	hasData        func(catalog.Index) bool
	isFresh        func(catalog.Index, time.Time, time.Duration) bool
	resolveAsset   func(catalog.Index, string) (downloadURL, sha256Hex string, ok bool)
	buildSpec      func(name, downloadURL, sha256Hex string) (fetch.ArtifactSpec, error)
}

func resolveCatalogAssetSpec(ctx context.Context, params catalogAssetSpecParams) (fetch.ArtifactSpec, error) {
	if strings.ContainsAny(params.filename, "*?") {
		return fetch.ArtifactSpec{}, fmt.Errorf("%w: %s", ErrArtifactUnavailable, params.wildcardErrMsg)
	}

	if params.spec != nil {
		spec := *params.spec
		if strings.TrimSpace(spec.Name) == "" {
			spec.Name = params.filename
		}
		return spec, nil
	}

	var downloadURL, sha256Hex string
	if params.matchName != "" && strings.EqualFold(params.matchName, params.filename) {
		downloadURL = params.matchURL
		sha256Hex = params.matchSHA
	}

	if downloadURL == "" && params.catalog != nil {
		idx, loadErr := params.catalog.Load()
		if loadErr == nil {
			if u, s, ok := params.resolveAsset(idx, params.filename); ok {
				downloadURL = u
				sha256Hex = s
			}
		}
		if downloadURL == "" {
			now := time.Now().UTC()
			ttl := catalogFreshnessTTL(params.catalog)
			fresh := loadErr == nil && params.hasData(idx) && params.isFresh(idx, now, ttl)
			if !fresh {
				if refreshed, _ := params.catalog.RefreshSources(ctx, params.refreshMask); params.hasData(refreshed) {
					if u, s, ok := params.resolveAsset(refreshed, params.filename); ok {
						downloadURL = u
						sha256Hex = s
					}
				}
			}
		}
	}

	return params.buildSpec(params.filename, downloadURL, sha256Hex)
}

func catalogFreshnessTTL(c *catalog.Client) time.Duration {
	if c != nil && c.FreshnessTTL > 0 {
		return c.FreshnessTTL
	}
	return 24 * time.Hour
}

func findPlannedINI(plan planner.Plan, targetFile string) (string, bool) {
	for _, edit := range plan.INIEdits {
		if strings.EqualFold(strings.TrimSpace(edit.File), targetFile) {
			return strings.TrimSpace(edit.File), true
		}
	}
	return "", false
}

func planHasAddonFiles(plan planner.Plan) bool {
	isAddon := func(f planner.PlannedFile) bool {
		return f.Role == planner.RoleAddon || f.EffectiveProviderID() == planner.ProviderIDReShadeAddon
	}
	if plan.PrimaryProxy.Filename != "" && isAddon(plan.PrimaryProxy) {
		return true
	}
	return slices.ContainsFunc(plan.ChainedFiles, isAddon)
}
