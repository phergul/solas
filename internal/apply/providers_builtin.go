package apply

import (
	"context"
	"fmt"
	"maps"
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
	RenoDXSpec           *fetch.ArtifactSpec
	LumaSpec             *fetch.ArtifactSpec
	D3DCompiler47X64Spec *fetch.ArtifactSpec
	D3DCompiler47X86Spec *fetch.ArtifactSpec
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
			Spec:    opts.RenoDXSpec,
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
			X86Spec: opts.D3DCompiler47X86Spec,
		},
	)
	reg.LocalOverrides = opts.LocalOverrides
	return reg
}

// ReShadeProvider resolves standard or Addon ReShade DLLs and surgical ReShade.ini patches.
type ReShadeProvider struct {
	Client  *fetch.Client
	Catalog *catalog.Client
	Version string
	Spec    *fetch.ArtifactSpec
	Addon   bool
}

func (p *ReShadeProvider) ID() string {
	if p.Addon {
		return planner.ProviderIDReShadeAddon
	}
	return planner.ProviderIDReShade
}

func (p *ReShadeProvider) DisplayName() string {
	if p.Addon {
		return planner.ProviderReShadeAddon
	}
	return planner.ProviderReShade
}

func (p *ReShadeProvider) VersionKey(_ ResolveContext) string {
	return strings.TrimSpace(p.Version)
}

func (p *ReShadeProvider) Resolve(ctx context.Context, rctx ResolveContext, files []planner.PlannedFile) ([]ResolvedFile, error) {
	var (
		resolved   = make([]ResolvedFile, 0, len(files)+1)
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
			spec, err := p.resolveSpec(ctx)
			if err != nil {
				return nil, wrapResolveErr(fmt.Sprintf("resolve %s (%s)", p.DisplayName(), rctx.Arch), err)
			}
			res, err := p.Client.EnsureReShade(ctx, spec, rctx.Arch)
			if err != nil {
				return nil, wrapResolveErr(fmt.Sprintf("resolve %s (%s)", p.DisplayName(), rctx.Arch), err)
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

	if iniName, ok := findPlannedINI(rctx.Plan, "ReShade.ini"); ok {
		var shaders fetch.ShadersPaths
		if strings.TrimSpace(rctx.ShadersDir) != "" {
			var err error
			shaders, err = fetch.EnsureShadersLayout(rctx.ShadersDir)
			if err != nil {
				return nil, err
			}
		}
		addonsEnabled := p.Addon || planHasAddonFiles(rctx.Plan)
		resolved = append(resolved, ResolvedFile{
			RelPath:  iniName,
			Provider: p.ID(),
			Role:     "ini",
			Mutable:  true,
			Config: &ConfigPatch{
				Format:   ConfigINI,
				Settings: ReShadeINISettings(shaders, addonsEnabled),
			},
		})
	}

	return resolved, nil
}

func (p *ReShadeProvider) resolveSpec(ctx context.Context) (fetch.ArtifactSpec, error) {
	if p.Spec != nil {
		return *p.Spec, nil
	}

	ver := strings.TrimSpace(p.Version)
	if ver == "" {
		var cachedVersions []string
		if summary, err := p.Client.InspectCache(); err == nil {
			cachedVersions = summary.ReShadeVersions
		}
		if p.Catalog != nil {
			resolved, err := p.Catalog.ResolveReShadeVersion(ctx, "", cachedVersions)
			if err == nil {
				ver = resolved
			} else {
				// Still allow SOLAS_RESHADE[_ADDON]_PATH or _URL env overrides without catalog.
				if spec, specErr := fetch.ReShadeSpec("", p.Addon); specErr == nil {
					return spec, nil
				}
				return fetch.ArtifactSpec{}, err
			}
		} else if len(cachedVersions) > 0 {
			ver = cachedVersions[0]
		}
	}

	return fetch.ReShadeSpec(ver, p.Addon)
}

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
		b, err := p.resolveBundle(ctx, rctx.Arch, rctx.Overrides)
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

func (p *OptiScalerProvider) resolveBundle(ctx context.Context, arch inspect.Arch, overrides map[string]string) (fetch.OptiScalerBundle, error) {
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
	bundle, err := p.Client.EnsureOptiScalerBundle(ctx, spec, arch)
	if err != nil {
		return fetch.OptiScalerBundle{}, wrapResolveErr(fmt.Sprintf("resolve OptiScaler (%s)", arch), err)
	}
	return bundle, nil
}

func (p *OptiScalerProvider) resolveSpec(ctx context.Context) (fetch.ArtifactSpec, error) {
	if p.Spec != nil {
		return *p.Spec, nil
	}

	// Honor explicit environment overrides even when catalog is unavailable.
	if envSpec, err := fetch.OptiScalerSpec(p.Version, "", ""); err == nil &&
		(envSpec.LocalPath != "" || envSpec.URL != "") {
		return envSpec, nil
	}

	var cachedVersions []string
	if summary, err := p.Client.InspectCache(); err == nil {
		cachedVersions = summary.OptiScalerVersions
	}

	preferred := strings.TrimSpace(p.Version)
	var rel catalog.Release
	if p.Catalog != nil {
		resolved, err := p.Catalog.ResolveOptiScalerRelease(ctx, preferred, cachedVersions)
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
			return fetch.ArtifactSpec{}, fmt.Errorf("%w: no OptiScaler release catalog or cached archive available", ErrArtifactUnavailable)
		}
		rel = catalog.Release{Version: ver}
	}

	if rel.AssetURL == "" {
		if cachedPath, ok := p.Client.FindCachedOptiScaler(rel.Version); ok {
			return fetch.ArtifactSpec{
				Name:      rel.Version,
				LocalPath: cachedPath,
			}, nil
		}
		return fetch.ArtifactSpec{}, fmt.Errorf("%w: OptiScaler release %s has no download URL and is not cached", ErrArtifactUnavailable, rel.Version)
	}

	spec, err := fetch.OptiScalerSpec(rel.Version, rel.AssetURL, rel.SHA256)
	if err != nil {
		return fetch.ArtifactSpec{}, fmt.Errorf("%w: %w", ErrArtifactUnavailable, err)
	}
	return spec, nil
}

// RenoDXProvider resolves matched RenoDX .addon64 / .addon32 binaries.
type RenoDXProvider struct {
	Client  *fetch.Client
	Catalog *catalog.Client
	Spec    *fetch.ArtifactSpec
}

func (p *RenoDXProvider) ID() string                     { return planner.ProviderIDRenoDX }
func (p *RenoDXProvider) DisplayName() string            { return planner.ProviderRenoDX }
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
	if strings.ContainsAny(file.Filename, "*?") {
		return fetch.ArtifactSpec{}, fmt.Errorf("%w: no matched RenoDX addon filename configured", ErrArtifactUnavailable)
	}

	if p.Spec != nil {
		spec := *p.Spec
		if strings.TrimSpace(spec.Name) == "" {
			spec.Name = file.Filename
		}
		return spec, nil
	}

	var downloadURL, sha256Hex string
	if match != nil && strings.EqualFold(match.AddonName, file.Filename) {
		downloadURL = match.DownloadURL
		sha256Hex = match.SHA256
	}

	if downloadURL == "" && p.Catalog != nil {
		idx, loadErr := p.Catalog.Load()
		if loadErr == nil {
			if asset, ok := idx.ResolveRenoDXAddon(file.Filename); ok {
				downloadURL = asset.DownloadURL
				sha256Hex = asset.SHA256
			}
		}
		if downloadURL == "" {
			now := time.Now().UTC()
			ttl := catalogFreshnessTTL(p.Catalog)
			fresh := loadErr == nil &&
				idx.HasRenoDXData() &&
				idx.IsSourceFresh("renodx_mods", now, ttl) &&
				idx.IsSourceFresh("renodx_assets", now, ttl)
			if !fresh {
				if refreshed, _ := p.Catalog.RefreshSources(ctx, catalog.SourceRenoDX); refreshed.HasRenoDXData() {
					if asset, ok := refreshed.ResolveRenoDXAddon(file.Filename); ok {
						downloadURL = asset.DownloadURL
						sha256Hex = asset.SHA256
					}
				}
			}
		}
	}

	return fetch.RenoDXSpec(file.Filename, downloadURL, sha256Hex)
}

// D3DCompilerProvider resolves architecture-matched d3dcompiler_47.dll dependencies.
type D3DCompilerProvider struct {
	Client  *fetch.Client
	X64Spec *fetch.ArtifactSpec
	X86Spec *fetch.ArtifactSpec
}

func (p *D3DCompilerProvider) ID() string                     { return planner.ProviderIDD3DCompiler }
func (p *D3DCompilerProvider) DisplayName() string            { return planner.ProviderD3DCompiler }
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
			res, err := p.Client.EnsureD3DCompiler47(ctx, spec, rctx.Arch)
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
	for _, f := range plan.AllFiles() {
		if f.Role == planner.RoleAddon || f.EffectiveProviderID() == planner.ProviderIDReShadeAddon {
			return true
		}
	}
	return false
}
