package apply

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/phergul/solas/internal/catalog"
	"github.com/phergul/solas/internal/fetch"
	"github.com/phergul/solas/internal/planner"
)

// LumaProvider resolves per-game Luma Framework .zip archives into validated Luma addons
// (.addon/.addon64/.addon32) and shader/asset subpaths, stripping any bundled ReShade files.
type LumaProvider struct {
	Client  *fetch.Client
	Catalog *catalog.Client
	Spec    *fetch.ArtifactSpec
}

func (p *LumaProvider) ID() string                       { return planner.ProviderIDLuma }
func (p *LumaProvider) DisplayName() string              { return planner.ProviderLuma }
func (p *LumaProvider) VersionKey(_ ResolveContext) string { return "" }

func (p *LumaProvider) Resolve(ctx context.Context, rctx ResolveContext, files []planner.PlannedFile) ([]ResolvedFile, error) {
	var resolved []ResolvedFile

	for _, pf := range files {
		if path, ok, err := lookupOverrideStrict(rctx.Overrides, pf, p.ID(), p.DisplayName()); err != nil {
			return nil, err
		} else if ok {
			lower := strings.ToLower(path)
			if strings.HasSuffix(lower, ".addon") || strings.HasSuffix(lower, ".addon64") || strings.HasSuffix(lower, ".addon32") {
				resolved = append(resolved, ResolvedFile{
					RelPath:  filepath.Base(path),
					SrcPath:  path,
					Provider: p.ID(),
					Role:     planner.RoleAddon,
				})
				continue
			}
			if p.Client == nil {
				return nil, fmt.Errorf("%w: fetch client is not configured for Luma archive %q", ErrArtifactUnavailable, path)
			}
			bundle, err := p.Client.EnsureLumaBundle(ctx, fetch.ArtifactSpec{
				Name:      pf.Filename,
				LocalPath: path,
			}, rctx.Arch)
			if err != nil {
				return nil, wrapResolveErr(fmt.Sprintf("resolve Luma (%s)", pf.Filename), err)
			}
			resolved = appendLumaBundleFiles(resolved, p.ID(), bundle)
			continue
		}

		if p.Client == nil {
			return nil, fmt.Errorf("%w: fetch client is not configured", ErrArtifactUnavailable)
		}
		spec, err := p.resolveSpec(ctx, rctx.LumaMatch, pf)
		if err != nil {
			return nil, wrapResolveErr(fmt.Sprintf("resolve Luma (%s)", pf.Filename), err)
		}
		bundle, err := p.Client.EnsureLumaBundle(ctx, spec, rctx.Arch)
		if err != nil {
			return nil, wrapResolveErr(fmt.Sprintf("resolve Luma (%s)", pf.Filename), err)
		}
		resolved = appendLumaBundleFiles(resolved, p.ID(), bundle)
	}

	return resolved, nil
}

func appendLumaBundleFiles(dst []ResolvedFile, providerID string, bundle fetch.LumaBundle) []ResolvedFile {
	for _, f := range bundle.Files {
		role := f.Role
		if role == "" {
			role = "asset"
		}
		dst = append(dst, ResolvedFile{
			RelPath:  f.RelPath,
			SrcPath:  f.Path,
			Provider: providerID,
			Role:     role,
		})
	}
	return dst
}

func (p *LumaProvider) resolveSpec(ctx context.Context, match *catalog.LumaMatch, file planner.PlannedFile) (fetch.ArtifactSpec, error) {
	if strings.ContainsAny(file.Filename, "*?") {
		return fetch.ArtifactSpec{}, fmt.Errorf("%w: no matched Luma release archive configured", ErrArtifactUnavailable)
	}

	if p.Spec != nil {
		spec := *p.Spec
		if strings.TrimSpace(spec.Name) == "" {
			spec.Name = file.Filename
		}
		return spec, nil
	}

	var downloadURL, sha256Hex string
	if match != nil && strings.EqualFold(match.AssetName, file.Filename) {
		downloadURL = match.DownloadURL
		sha256Hex = match.SHA256
	}

	if downloadURL == "" && p.Catalog != nil {
		idx, loadErr := p.Catalog.Load()
		if loadErr == nil {
			if asset, ok := idx.ResolveLumaAsset(file.Filename); ok {
				downloadURL = asset.DownloadURL
				sha256Hex = asset.SHA256
			}
		}
		if downloadURL == "" {
			now := time.Now().UTC()
			ttl := catalogFreshnessTTL(p.Catalog)
			fresh := loadErr == nil &&
				idx.HasLumaData() &&
				idx.IsSourceFresh("luma", now, ttl)
			if !fresh {
				if refreshed, _ := p.Catalog.RefreshSources(ctx, catalog.SourceLuma); refreshed.HasLumaData() {
					if asset, ok := refreshed.ResolveLumaAsset(file.Filename); ok {
						downloadURL = asset.DownloadURL
						sha256Hex = asset.SHA256
					}
				}
			}
		}
	}

	return fetch.LumaSpec(file.Filename, downloadURL, sha256Hex)
}
