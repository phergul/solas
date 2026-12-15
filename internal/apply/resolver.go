package apply

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/phergul/solas/internal/catalog"
	"github.com/phergul/solas/internal/fetch"
	"github.com/phergul/solas/internal/inspect"
	"github.com/phergul/solas/internal/planner"
)

// ArtifactResolver resolves a planned file into a verified local file path ready to copy.
type ArtifactResolver interface {
	Resolve(ctx context.Context, file planner.PlannedFile, arch inspect.Arch) (string, error)
}

// OptiScalerBundleResolver resolves the full extracted OptiScaler release bundle
// (main DLL, bundled companion backend DLLs, default INI template, and optional fakenvapi).
type OptiScalerBundleResolver interface {
	ResolveOptiScalerBundle(ctx context.Context, arch inspect.Arch) (fetch.OptiScalerBundle, error)
}

type renoDXScopedResolver interface {
	WithRenoDXMatch(match *catalog.RenoDXMatch) ArtifactResolver
}

// FetchResolver resolves ReShade, RenoDX, OptiScaler, and d3dcompiler_47.dll artifacts through
// internal/fetch, using catalog release discovery and global version preferences when no explicit spec is set.
type FetchResolver struct {
	Client               *fetch.Client
	Catalog              *catalog.Client
	ReShadeVersion       string
	OptiScalerVersion    string
	ReShadeSpec          *fetch.ArtifactSpec
	ReShadeAddonSpec     *fetch.ArtifactSpec
	OptiScalerSpec       *fetch.ArtifactSpec
	RenoDXSpec           *fetch.ArtifactSpec
	RenoDXMatch          *catalog.RenoDXMatch
	D3DCompiler47X64Spec *fetch.ArtifactSpec
	D3DCompiler47X86Spec *fetch.ArtifactSpec
	LocalOverrides       map[string]string
}

// NewFetchResolver constructs a FetchResolver backed by client.
func NewFetchResolver(client *fetch.Client) *FetchResolver {
	return &FetchResolver{Client: client}
}

// WithRenoDXMatch returns a shallow copy of r configured with match.
func (r *FetchResolver) WithRenoDXMatch(match *catalog.RenoDXMatch) ArtifactResolver {
	if r == nil || match == nil {
		return r
	}
	cp := *r
	cp.RenoDXMatch = match
	return &cp
}

// Resolve fetches/extracts/verifies the artifact required for file and arch.
func (r *FetchResolver) Resolve(ctx context.Context, file planner.PlannedFile, arch inspect.Arch) (string, error) {
	if arch == "" || arch == inspect.ArchUnknown {
		arch = inspect.ArchX64
	}

	if path, ok, err := r.lookupOverrideStrict(file); err != nil {
		return "", err
	} else if ok {
		return path, nil
	}

	if r.Client == nil {
		return "", fmt.Errorf("%w: fetch client is not configured", ErrArtifactUnavailable)
	}

	if strings.EqualFold(file.Filename, "d3dcompiler_47.dll") {
		spec := r.d3dCompilerSpec(arch)
		res, err := r.Client.EnsureD3DCompiler47(ctx, spec, arch)
		if err != nil {
			return "", wrapResolveErr(fmt.Sprintf("resolve d3dcompiler_47.dll (%s)", arch), err)
		}
		return res.Path, nil
	}

	switch strings.ToLower(strings.TrimSpace(file.Provider)) {
	case strings.ToLower(planner.ProviderReShade):
		spec, err := r.resolveReShadeSpec(ctx, false)
		if err != nil {
			return "", wrapResolveErr(fmt.Sprintf("resolve ReShade (%s)", arch), err)
		}
		res, err := r.Client.EnsureReShade(ctx, spec, arch)
		if err != nil {
			return "", wrapResolveErr(fmt.Sprintf("resolve ReShade (%s)", arch), err)
		}
		return res.Path, nil

	case strings.ToLower(planner.ProviderReShadeAddon):
		spec, err := r.resolveReShadeSpec(ctx, true)
		if err != nil {
			return "", wrapResolveErr(fmt.Sprintf("resolve ReShade Addon (%s)", arch), err)
		}
		res, err := r.Client.EnsureReShade(ctx, spec, arch)
		if err != nil {
			return "", wrapResolveErr(fmt.Sprintf("resolve ReShade Addon (%s)", arch), err)
		}
		return res.Path, nil

	case strings.ToLower(planner.ProviderRenoDX):
		spec, err := r.resolveRenoDXSpec(ctx, file)
		if err != nil {
			return "", wrapResolveErr(fmt.Sprintf("resolve RenoDX (%s)", file.Filename), err)
		}
		res, err := r.Client.EnsureRenoDX(ctx, spec, arch)
		if err != nil {
			return "", wrapResolveErr(fmt.Sprintf("resolve RenoDX (%s)", file.Filename), err)
		}
		return res.Path, nil

	case strings.ToLower(planner.ProviderOptiScaler):
		bundle, err := r.ResolveOptiScalerBundle(ctx, arch)
		if err != nil {
			return "", err
		}
		return bundle.MainDLL.Path, nil

	default:
		return "", fmt.Errorf("%w: %s (%s) has no configured artifact source yet", ErrArtifactUnavailable, file.Filename, file.Provider)
	}
}

// ResolveOptiScalerBundle fetches/extracts/verifies OptiScaler and its bundled companion files.
func (r *FetchResolver) ResolveOptiScalerBundle(ctx context.Context, arch inspect.Arch) (fetch.OptiScalerBundle, error) {
	if arch == "" || arch == inspect.ArchUnknown {
		arch = inspect.ArchX64
	}
	if path, ok, err := r.lookupOverrideStrict(planner.PlannedFile{Filename: "OptiScaler.dll", Provider: planner.ProviderOptiScaler}); err != nil {
		return fetch.OptiScalerBundle{}, err
	} else if ok {
		return fetch.OptiScalerBundle{MainDLL: fetch.Result{Path: path, FromCache: true}}, nil
	}
	if r.Client == nil {
		return fetch.OptiScalerBundle{}, fmt.Errorf("%w: fetch client is not configured", ErrArtifactUnavailable)
	}
	spec, err := r.resolveOptiScalerSpec(ctx)
	if err != nil {
		return fetch.OptiScalerBundle{}, wrapResolveErr(fmt.Sprintf("resolve OptiScaler (%s)", arch), err)
	}
	bundle, err := r.Client.EnsureOptiScalerBundle(ctx, spec, arch)
	if err != nil {
		return fetch.OptiScalerBundle{}, wrapResolveErr(fmt.Sprintf("resolve OptiScaler (%s)", arch), err)
	}
	return bundle, nil
}

func (r *FetchResolver) resolveReShadeSpec(ctx context.Context, addon bool) (fetch.ArtifactSpec, error) {
	if addon && r.ReShadeAddonSpec != nil {
		return *r.ReShadeAddonSpec, nil
	}
	if !addon && r.ReShadeSpec != nil {
		return *r.ReShadeSpec, nil
	}

	ver := strings.TrimSpace(r.ReShadeVersion)
	if ver == "" {
		var cachedVersions []string
		if summary, err := r.Client.InspectCache(); err == nil {
			cachedVersions = summary.ReShadeVersions
		}
		if r.Catalog != nil {
			resolved, err := r.Catalog.ResolveReShadeVersion(ctx, "", cachedVersions)
			if err == nil {
				ver = resolved
			} else {
				// Still allow SOLAS_RESHADE[_ADDON]_PATH or _URL env overrides to work without catalog.
				if spec, specErr := fetch.ReShadeSpec("", addon); specErr == nil {
					return spec, nil
				}
				return fetch.ArtifactSpec{}, err
			}
		} else if len(cachedVersions) > 0 {
			ver = cachedVersions[0]
		}
	}

	return fetch.ReShadeSpec(ver, addon)
}

func (r *FetchResolver) resolveOptiScalerSpec(ctx context.Context) (fetch.ArtifactSpec, error) {
	if r.OptiScalerSpec != nil {
		return *r.OptiScalerSpec, nil
	}

	// Honor explicit environment overrides even when catalog is unavailable.
	if envSpec, err := fetch.OptiScalerSpec(r.OptiScalerVersion, "", ""); err == nil &&
		(envSpec.LocalPath != "" || envSpec.URL != "") {
		return envSpec, nil
	}

	var cachedVersions []string
	if summary, err := r.Client.InspectCache(); err == nil {
		cachedVersions = summary.OptiScalerVersions
	}

	preferred := strings.TrimSpace(r.OptiScalerVersion)
	var rel catalog.Release
	if r.Catalog != nil {
		resolved, err := r.Catalog.ResolveOptiScalerRelease(ctx, preferred, cachedVersions)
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
		if cachedPath, ok := r.Client.FindCachedOptiScaler(rel.Version); ok {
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

func (r *FetchResolver) resolveRenoDXSpec(ctx context.Context, file planner.PlannedFile) (fetch.ArtifactSpec, error) {
	if strings.ContainsAny(file.Filename, "*?") {
		return fetch.ArtifactSpec{}, fmt.Errorf("%w: no matched RenoDX addon filename configured", ErrArtifactUnavailable)
	}

	if r.RenoDXSpec != nil {
		spec := *r.RenoDXSpec
		if strings.TrimSpace(spec.Name) == "" {
			spec.Name = file.Filename
		}
		return spec, nil
	}

	var downloadURL, sha256Hex string
	if r.RenoDXMatch != nil && strings.EqualFold(r.RenoDXMatch.AddonName, file.Filename) {
		downloadURL = r.RenoDXMatch.DownloadURL
		sha256Hex = r.RenoDXMatch.SHA256
	}

	if downloadURL == "" && r.Catalog != nil {
		if idx, err := r.Catalog.Load(); err == nil {
			if asset, ok := idx.ResolveRenoDXAddon(file.Filename); ok {
				downloadURL = asset.DownloadURL
				sha256Hex = asset.SHA256
			}
		}
		if downloadURL == "" {
			if idx, err := r.Catalog.LoadOrRefreshRenoDX(ctx); err == nil {
				if asset, ok := idx.ResolveRenoDXAddon(file.Filename); ok {
					downloadURL = asset.DownloadURL
					sha256Hex = asset.SHA256
				}
			}
		}
	}

	return fetch.RenoDXSpec(file.Filename, downloadURL, sha256Hex)
}

func (r *FetchResolver) d3dCompilerSpec(arch inspect.Arch) fetch.ArtifactSpec {
	if arch == inspect.ArchX86 {
		if r.D3DCompiler47X86Spec != nil {
			return *r.D3DCompiler47X86Spec
		}
		return fetch.DefaultD3DCompiler47Spec(inspect.ArchX86)
	}
	if r.D3DCompiler47X64Spec != nil {
		return *r.D3DCompiler47X64Spec
	}
	return fetch.DefaultD3DCompiler47Spec(inspect.ArchX64)
}

func (r *FetchResolver) lookupOverrideStrict(file planner.PlannedFile) (string, bool, error) {
	if len(r.LocalOverrides) == 0 {
		return "", false, nil
	}
	candidates := []string{
		file.Filename,
		strings.ToLower(file.Filename),
		file.Provider,
		strings.ToLower(file.Provider),
	}
	for _, key := range candidates {
		if key == "" {
			continue
		}
		if p := strings.TrimSpace(r.LocalOverrides[key]); p != "" {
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
