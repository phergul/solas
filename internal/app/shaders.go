package app

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/phergul/solas/internal/catalog"
	"github.com/phergul/solas/internal/fetch"
)

// ShaderPackItem merges shader catalog metadata with local installation state.
type ShaderPackItem struct {
	ID            string    `json:"id"`
	Name          string    `json:"name"`
	Description   string    `json:"description,omitempty"`
	RepositoryURL string    `json:"repository_url,omitempty"`
	Required      bool      `json:"required,omitempty"`
	Installed     bool      `json:"installed"`
	FileCount     int       `json:"file_count,omitempty"`
	InstalledAt   time.Time `json:"installed_at,omitzero"`
}

// ShaderRemoveResult reports the outcome of removing one installed shader pack.
type ShaderRemoveResult struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	RemovedFiles int    `json:"removed_files"`
}

// OpenShaderStore opens a fetch.ShaderStore rooted at shadersDir (or default XDG shaders dir when empty).
func OpenShaderStore(shadersDir string) (*fetch.ShaderStore, error) {
	if d := strings.TrimSpace(shadersDir); d != "" {
		return fetch.NewShaderStore(d), nil
	}
	return fetch.DefaultShaderStore()
}

// LoadShaderCatalog loads or refreshes EffectPackages.ini from the catalog client.
func LoadShaderCatalog(ctx context.Context, forceRefresh bool) (catalog.Index, error) {
	c, err := catalog.DefaultClient()
	if err != nil {
		return catalog.Index{}, err
	}
	if forceRefresh {
		return c.RefreshSources(ctx, catalog.SourceShaderPacks)
	}
	return c.LoadOrRefreshShaderPacks(ctx)
}

// ListShaderPacks returns the shader directory and merged catalog + installed shader pack list.
func ListShaderPacks(ctx context.Context, shadersDir string, installedOnly, refresh bool) (string, []ShaderPackItem, error) {
	store, err := OpenShaderStore(shadersDir)
	if err != nil {
		return "", nil, err
	}
	installed, err := store.ListInstalled()
	if err != nil {
		return "", nil, err
	}
	installedByID := make(map[string]fetch.InstalledShaderPack, len(installed))
	for _, p := range installed {
		installedByID[strings.ToLower(p.ID)] = p
	}

	var catalogPacks []catalog.ShaderPack
	if installedOnly {
		if refresh {
			if idx, catErr := LoadShaderCatalog(ctx, true); catErr == nil || idx.HasShaderPacksData() {
				catalogPacks = idx.ShaderPacks
			} else {
				slog.Warn("failed to refresh shader catalog for --installed", "err", catErr)
			}
		} else if catClient, catErr := catalog.DefaultClient(); catErr == nil {
			if idx, loadErr := catClient.Load(); loadErr == nil {
				catalogPacks = idx.ShaderPacks
			}
		}
	} else {
		idx, err := LoadShaderCatalog(ctx, refresh)
		if err != nil && !idx.HasShaderPacksData() {
			return "", nil, fmt.Errorf("load shader catalog: %w", err)
		}
		catalogPacks = idx.ShaderPacks
	}

	items := make([]ShaderPackItem, 0, len(catalogPacks))
	seen := make(map[string]bool)
	for _, cp := range catalogPacks {
		key := strings.ToLower(cp.ID)
		inst, ok := installedByID[key]
		if installedOnly && !ok {
			continue
		}
		seen[key] = true
		items = append(items, ShaderPackItem{
			ID:            cp.ID,
			Name:          cp.Name,
			Description:   cp.Description,
			RepositoryURL: cp.RepositoryURL,
			Required:      cp.Required,
			Installed:     ok,
			FileCount:     len(inst.Files),
			InstalledAt:   inst.InstalledAt,
		})
	}
	for _, inst := range installed {
		key := strings.ToLower(inst.ID)
		if seen[key] {
			continue
		}
		items = append(items, ShaderPackItem{
			ID:          inst.ID,
			Name:        inst.Name,
			Installed:   true,
			FileCount:   len(inst.Files),
			InstalledAt: inst.InstalledAt,
		})
	}
	return store.Dir, items, nil
}

// InstallShaderPacks validates all requested pack queries up front, deduplicates them, and installs
// each pack along with any required packs, returning deduplicated results.
func InstallShaderPacks(ctx context.Context, shadersDir string, queries []string, refresh bool) ([]fetch.ShaderInstallResult, error) {
	store, err := OpenShaderStore(shadersDir)
	if err != nil {
		return nil, err
	}
	idx, err := LoadShaderCatalog(ctx, refresh)
	if err != nil && !idx.HasShaderPacksData() {
		return nil, fmt.Errorf("load shader catalog: %w", err)
	}

	packs := make([]catalog.ShaderPack, 0, len(queries))
	seenPacks := make(map[string]bool, len(queries))
	for _, query := range queries {
		pack, ok := idx.FindShaderPack(query)
		if !ok {
			return nil, fmt.Errorf("unknown shader pack %q (run 'solas shaders list' to see available packs)", query)
		}
		packKey := strings.ToLower(pack.ID)
		if seenPacks[packKey] {
			continue
		}
		seenPacks[packKey] = true
		packs = append(packs, pack)
	}

	allResults := make([]fetch.ShaderInstallResult, 0, len(packs))
	resIdxByID := make(map[string]int, len(packs))
	for _, pack := range packs {
		results, err := store.InstallWithRequired(ctx, pack, idx.ShaderPacks)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", pack.Name, err)
		}
		for _, r := range results {
			rk := strings.ToLower(r.Pack.ID)
			if existingIdx, dup := resIdxByID[rk]; dup {
				if r.Changed {
					allResults[existingIdx] = r
				}
				continue
			}
			resIdxByID[rk] = len(allResults)
			allResults = append(allResults, r)
		}
	}
	return allResults, nil
}

// RemoveShaderPacks validates all requested pack queries against installed packs up front,
// deduplicates them, and removes each pack.
func RemoveShaderPacks(shadersDir string, queries []string) ([]ShaderRemoveResult, error) {
	store, err := OpenShaderStore(shadersDir)
	if err != nil {
		return nil, err
	}
	installed, err := store.ListInstalled()
	if err != nil {
		return nil, err
	}

	type removeTarget struct {
		id   string
		name string
	}
	targets := make([]removeTarget, 0, len(queries))
	seenIDs := make(map[string]bool, len(queries))
	for _, query := range queries {
		trimmed := strings.TrimSpace(query)
		if trimmed == "" {
			return nil, fmt.Errorf("%w: empty pack ID", fetch.ErrShaderPackNotInstalled)
		}
		var matched *fetch.InstalledShaderPack
		for i := range installed {
			if strings.EqualFold(installed[i].ID, trimmed) || strings.EqualFold(installed[i].Name, trimmed) {
				matched = &installed[i]
				break
			}
		}
		if matched == nil {
			return nil, fmt.Errorf("%w: %s", fetch.ErrShaderPackNotInstalled, trimmed)
		}
		key := strings.ToLower(matched.ID)
		if seenIDs[key] {
			continue
		}
		seenIDs[key] = true
		targets = append(targets, removeTarget{id: matched.ID, name: matched.Name})
	}

	results := make([]ShaderRemoveResult, 0, len(targets))
	for _, target := range targets {
		removed, err := store.Remove(target.id)
		if err != nil {
			return nil, err
		}
		results = append(results, ShaderRemoveResult{
			ID:           target.id,
			Name:         target.name,
			RemovedFiles: removed,
		})
	}
	return results, nil
}

// UpdateShaderPacks refreshes the shader catalog (best-effort) and updates all installed shader packs.
// If catalog refresh fails, catalogErr is non-nil while UpdateAll still runs with installed metadata.
func UpdateShaderPacks(ctx context.Context, shadersDir string, refresh bool) (fetch.ShaderUpdateSummary, error, error) {
	store, err := OpenShaderStore(shadersDir)
	if err != nil {
		return fetch.ShaderUpdateSummary{}, nil, err
	}
	idx, catErr := LoadShaderCatalog(ctx, refresh)
	summary, err := store.UpdateAll(ctx, idx.ShaderPacks)
	if err != nil {
		return fetch.ShaderUpdateSummary{}, catErr, err
	}
	return summary, catErr, nil
}
