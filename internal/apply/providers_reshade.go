package apply

import (
	"context"
	"fmt"
	"strings"

	"github.com/phergul/solas/internal/catalog"
	"github.com/phergul/solas/internal/fetch"
	"github.com/phergul/solas/internal/planner"
)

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
			res, err := p.Client.EnsureReShade(ctx, spec, rctx.Arch, rctx.ExtractDir)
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
