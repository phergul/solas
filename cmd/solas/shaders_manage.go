package main

import (
	"fmt"
	"log/slog"

	"github.com/spf13/cobra"

	"github.com/phergul/solas/internal/app"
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

			ctx, stop := cliContext()
			defer stop()

			allResults, err := app.InstallShaderPacks(ctx, shadersDir, args, refresh)
			if err != nil {
				return runtimeErr("%v", err)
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

			results, err := app.RemoveShaderPacks(shadersDir, args)
			if err != nil {
				return runtimeErr("%v", err)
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

			ctx, stop := cliContext()
			defer stop()

			summary, catErr, err := app.UpdateShaderPacks(ctx, shadersDir, refresh)
			if catErr != nil {
				slog.Warn("failed to refresh shader catalog during update", "err", catErr)
				if !asJSON {
					printWarning(errOut, cmd.CommandPath(), opts.style(errOut), "catalog refresh failed (%v); using installed metadata", catErr)
				}
			}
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
