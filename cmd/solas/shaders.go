package main

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/phergul/solas/internal/catalog"
	"github.com/phergul/solas/internal/fetch"
)

type shaderPackListItem struct {
	ID            string    `json:"id"`
	Name          string    `json:"name"`
	Description   string    `json:"description,omitempty"`
	RepositoryURL string    `json:"repository_url,omitempty"`
	Required      bool      `json:"required,omitempty"`
	Installed     bool      `json:"installed"`
	FileCount     int       `json:"file_count,omitempty"`
	InstalledAt   time.Time `json:"installed_at,omitzero"`
}

func newShadersCmd(opts *cliOptions) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "shaders",
		GroupID: groupResources,
		Short:   "Manage shared ReShade shader packs",
		Long:    "Manage shared ReShade shader packs stored in ~/.local/share/solas/shaders/.",
	}

	cmd.AddCommand(
		newShadersListCmd(opts),
		newShadersInstallCmd(opts),
		newShadersRemoveCmd(opts),
		newShadersUpdateCmd(opts),
	)
	return cmd
}

func newShadersListCmd(opts *cliOptions) *cobra.Command {
	var (
		asJSON        bool
		installedOnly bool
		refresh       bool
		shadersDir    string
	)

	cmd := &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List available and installed shader packs",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			out := cmd.OutOrStdout()
			defer initCLILogging()()

			ctx, stop := cliContext()
			defer stop()

			store, err := openShaderStore(shadersDir)
			if err != nil {
				return runtimeErr("%v", err)
			}
			installed, err := store.ListInstalled()
			if err != nil {
				return runtimeErr("%v", err)
			}
			installedByID := make(map[string]fetch.InstalledShaderPack, len(installed))
			for _, p := range installed {
				installedByID[strings.ToLower(p.ID)] = p
			}

			var catalogPacks []catalog.ShaderPack
			if installedOnly {
				if refresh {
					if idx, catErr := loadShaderCatalog(ctx, true); catErr == nil || idx.HasShaderPacksData() {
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
				idx, err := loadShaderCatalog(ctx, refresh)
				if err != nil && !idx.HasShaderPacksData() {
					return runtimeErr("load shader catalog: %v", err)
				}
				catalogPacks = idx.ShaderPacks
			}

			items := make([]shaderPackListItem, 0, len(catalogPacks))
			seen := make(map[string]bool)
			for _, cp := range catalogPacks {
				key := strings.ToLower(cp.ID)
				inst, ok := installedByID[key]
				if installedOnly && !ok {
					continue
				}
				seen[key] = true
				items = append(items, shaderPackListItem{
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
				items = append(items, shaderPackListItem{
					ID:          inst.ID,
					Name:        inst.Name,
					Installed:   true,
					FileCount:   len(inst.Files),
					InstalledAt: inst.InstalledAt,
				})
			}

			if asJSON {
				payload := struct {
					ShadersDir string               `json:"shaders_dir"`
					Packs      []shaderPackListItem `json:"packs"`
				}{
					ShadersDir: store.Dir,
					Packs:      items,
				}
				return emitJSON(out, payload)
			}

			if len(items) == 0 {
				if installedOnly {
					fmt.Fprintln(out, "No ReShade shader packs installed.")
				} else {
					fmt.Fprintln(out, "No ReShade shader packs available.")
				}
				return nil
			}

			st := opts.style(out)
			rows := make([][]tableCell, 0, len(items))
			for _, item := range items {
				statusCell := styledCell("available", st.dim)
				if item.Installed {
					statusCell = styledCell(fmt.Sprintf("installed (%d files)", item.FileCount), st.green)
				}
				name := item.Name
				if item.Required {
					name += " [required]"
				}
				rows = append(rows, []tableCell{
					styledCell(item.ID, st.accent),
					statusCell,
					plainCell(name),
				})
			}
			writeTable(out, []string{"ID", "STATUS", "NAME"}, rows, st)
			return nil
		},
	}

	addJSONFlag(cmd, &asJSON, "output shader packs as JSON")
	cmd.Flags().BoolVar(&installedOnly, "installed", false, "show only installed shader packs")
	cmd.Flags().BoolVar(&refresh, "refresh", false, "refresh EffectPackages.ini from upstream")
	addShadersDirFlag(cmd, &shadersDir)

	return cmd
}

func openShaderStore(shadersDir string) (*fetch.ShaderStore, error) {
	if d := strings.TrimSpace(shadersDir); d != "" {
		return fetch.NewShaderStore(d), nil
	}
	return fetch.DefaultShaderStore()
}

func loadShaderCatalog(ctx context.Context, forceRefresh bool) (catalog.Index, error) {
	c, err := catalog.DefaultClient()
	if err != nil {
		return catalog.Index{}, err
	}
	if forceRefresh {
		return c.Refresh(ctx)
	}
	return c.LoadOrRefreshShaderPacks(ctx)
}
