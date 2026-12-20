package main

import (
	"fmt"
	"log/slog"
	"strings"

	"github.com/spf13/cobra"

	"github.com/phergul/solas/internal/catalog"
	"github.com/phergul/solas/internal/fetch"
)

const shadersInstallExample = `solas shaders install SweetFX
solas shaders install SweetFX qUINT`

func newShadersInstallCmd(opts *cliOptions) *cobra.Command {
	var (
		asJSON     bool
		refresh    bool
		shadersDir string
	)

	cmd := &cobra.Command{
		Use:               "install <pack>...",
		Aliases:           []string{"add"},
		Short:             "Install one or more shader packs",
		Example:           shadersInstallExample,
		Args:              cobra.MinimumNArgs(1),
		ValidArgsFunction: completeAvailableShaderPack,
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmd.OutOrStdout()
			defer initCLILogging()()

			store, err := openShaderStore(shadersDir)
			if err != nil {
				return runtimeErr("%v", err)
			}

			ctx, stop := cliContext()
			defer stop()
			idx, err := loadShaderCatalog(ctx, refresh)
			if err != nil && !idx.HasShaderPacksData() {
				return runtimeErr("load shader catalog: %v", err)
			}

			packs := make([]catalog.ShaderPack, 0, len(args))
			seenPacks := make(map[string]bool, len(args))
			for _, query := range args {
				pack, ok := idx.FindShaderPack(query)
				if !ok {
					return runtimeErr("unknown shader pack %q (run 'solas shaders list' to see available packs)", query)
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
					return runtimeErr("%s: %v", pack.Name, err)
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

			if asJSON {
				return emitJSON(out, allResults)
			}

			st := opts.style(out)
			for _, res := range allResults {
				if res.Changed {
					fmt.Fprintf(out, "%s %s %s\n", st.green("Installed"), res.Pack.Name, st.dim(fmt.Sprintf("(%d files)", len(res.Pack.Files))))
				} else {
					fmt.Fprintf(out, "%s %s %s\n", st.dim("Already up to date:"), res.Pack.Name, st.dim(fmt.Sprintf("(%d files)", len(res.Pack.Files))))
				}
			}
			return nil
		},
	}

	addJSONFlag(cmd, &asJSON, "output install results as JSON")
	cmd.Flags().BoolVar(&refresh, "refresh", false, "refresh EffectPackages.ini before resolving packs")
	addShadersDirFlag(cmd, &shadersDir)

	return cmd
}

func newShadersRemoveCmd(opts *cliOptions) *cobra.Command {
	var (
		asJSON     bool
		shadersDir string
	)

	cmd := &cobra.Command{
		Use:               "remove <pack>...",
		Aliases:           []string{"rm", "uninstall"},
		Short:             "Remove one or more installed shader packs",
		Example:           `solas shaders remove SweetFX`,
		Args:              cobra.MinimumNArgs(1),
		ValidArgsFunction: completeInstalledShaderPack,
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmd.OutOrStdout()
			defer initCLILogging()()

			store, err := openShaderStore(shadersDir)
			if err != nil {
				return runtimeErr("%v", err)
			}

			installed, err := store.ListInstalled()
			if err != nil {
				return runtimeErr("%v", err)
			}

			type removeTarget struct {
				id   string
				name string
			}
			targets := make([]removeTarget, 0, len(args))
			seenIDs := make(map[string]bool, len(args))
			for _, query := range args {
				trimmed := strings.TrimSpace(query)
				if trimmed == "" {
					return runtimeErr("%v: empty pack ID", fetch.ErrShaderPackNotInstalled)
				}
				var matched *fetch.InstalledShaderPack
				for i := range installed {
					if strings.EqualFold(installed[i].ID, trimmed) || strings.EqualFold(installed[i].Name, trimmed) {
						matched = &installed[i]
						break
					}
				}
				if matched == nil {
					return runtimeErr("%v: %s", fetch.ErrShaderPackNotInstalled, trimmed)
				}
				key := strings.ToLower(matched.ID)
				if seenIDs[key] {
					continue
				}
				seenIDs[key] = true
				targets = append(targets, removeTarget{id: matched.ID, name: matched.Name})
			}

			type removeResult struct {
				ID           string `json:"id"`
				Name         string `json:"name"`
				RemovedFiles int    `json:"removed_files"`
			}
			results := make([]removeResult, 0, len(targets))
			for _, target := range targets {
				removed, err := store.Remove(target.id)
				if err != nil {
					return runtimeErr("%v", err)
				}
				results = append(results, removeResult{
					ID:           target.id,
					Name:         target.name,
					RemovedFiles: removed,
				})
			}

			if asJSON {
				return emitJSON(out, results)
			}

			st := opts.style(out)
			for _, r := range results {
				fmt.Fprintf(out, "%s %s %s\n", st.green("Removed"), r.Name, st.dim(fmt.Sprintf("(%d files)", r.RemovedFiles)))
			}
			return nil
		},
	}

	addJSONFlag(cmd, &asJSON, "output removal results as JSON")
	addShadersDirFlag(cmd, &shadersDir)

	return cmd
}

func newShadersUpdateCmd(opts *cliOptions) *cobra.Command {
	var (
		asJSON     bool
		refresh    bool
		shadersDir string
	)

	cmd := &cobra.Command{
		Use:     "update",
		Aliases: []string{"upgrade"},
		Short:   "Update all installed shader packs",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			out := cmd.OutOrStdout()
			errOut := cmd.ErrOrStderr()
			defer initCLILogging()()

			store, err := openShaderStore(shadersDir)
			if err != nil {
				return runtimeErr("%v", err)
			}

			ctx, stop := cliContext()
			defer stop()
			idx, catErr := loadShaderCatalog(ctx, refresh)
			if catErr != nil {
				slog.Warn("failed to refresh shader catalog during update", "err", catErr)
				if !asJSON {
					printWarning(errOut, cmd.CommandPath(), opts.style(errOut), "catalog refresh failed (%v); using installed metadata", catErr)
				}
			}
			summary, err := store.UpdateAll(ctx, idx.ShaderPacks)
			if err != nil {
				return runtimeErr("%v", err)
			}

			if asJSON {
				return emitJSON(out, summary)
			}

			if len(summary.Updated) == 0 && len(summary.Unchanged) == 0 {
				fmt.Fprintln(out, "No ReShade shader packs installed.")
				return nil
			}
			st := opts.style(out)
			for _, p := range summary.Updated {
				fmt.Fprintf(out, "%s %s %s\n", st.green("Updated"), p.Name, st.dim(fmt.Sprintf("(%d files)", len(p.Files))))
			}
			if len(summary.Updated) == 0 {
				fmt.Fprintf(out, "All %d installed shader packs are already up to date.\n", len(summary.Unchanged))
			}
			return nil
		},
	}

	addJSONFlag(cmd, &asJSON, "output update summary as JSON")
	cmd.Flags().BoolVar(&refresh, "refresh", true, "refresh EffectPackages.ini before updating")
	addShadersDirFlag(cmd, &shadersDir)

	return cmd
}
