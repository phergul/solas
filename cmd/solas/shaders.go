package main

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/phergul/solas/internal/app"
)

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

			dir, items, err := app.ListShaderPacks(ctx, shadersDir, installedOnly, refresh)
			if err != nil {
				return runtimeErr("%v", err)
			}

			if asJSON {
				payload := struct {
					ShadersDir string               `json:"shaders_dir"`
					Packs      []app.ShaderPackItem `json:"packs"`
				}{
					ShadersDir: dir,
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
