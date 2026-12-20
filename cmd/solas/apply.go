package main

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"

	"github.com/spf13/cobra"

	"github.com/phergul/solas/internal/app"
	"github.com/phergul/solas/internal/apply"
)

const applyLong = `Download required mod artifacts, record an atomic backup manifest, apply
planned proxy DLLs and INI patches into the game directory, and update
Wine DLL overrides in the game prefix.`

const applyExample = `solas apply 1091500
solas apply 1091500 --force`

func newApplyCmd(opts *cliOptions) *cobra.Command {
	var (
		asJSON     bool
		steamRoot  string
		configDir  string
		backupDir  string
		cacheDir   string
		shadersDir string
		force      bool
	)

	cmd := &cobra.Command{
		Use:               "apply <appid>",
		GroupID:           groupGame,
		Short:             "Apply planned mod DLLs, INIs, and Wine overrides",
		Long:              applyLong,
		Example:           applyExample,
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: completeAppID,
		RunE: func(cmd *cobra.Command, args []string) error {
			appID, err := parseAppIDArg(args[0])
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			errOut := cmd.ErrOrStderr()
			errStyle := opts.style(errOut)

			defer initCLILogging()()

			store, err := openConfigStore(configDir)
			if err != nil {
				return runtimeErr("%v", err)
			}

			cfg, _, err := store.Load(appID)
			if err != nil {
				return runtimeErr("%v", err)
			}

			game, analysis, err := app.FindInstalledGame(steamRoot, appID)
			if err != nil {
				return runtimeErr("%v", err)
			}

			ctx, stop := cliContext()
			defer stop()

			prepared := app.PrepareGamePlan(ctx, cfg, game, analysis, nil, nil, false)
			if !asJSON {
				for _, w := range prepared.Plan.Warnings {
					fmt.Fprintf(errOut, "%s %s\n", formatSeverityTag(string(w.Severity), errStyle), w.Message)
				}
			}

			applyOut, err := app.ApplyGameMods(ctx, app.ApplyModsOptions{
				Game:           game,
				Analysis:       analysis,
				Config:         cfg,
				Prepared:       &prepared,
				AllowAntiCheat: force,
				ManagerOpts: apply.ManagerOptions{
					BackupsDir: backupDir,
					CacheDir:   cacheDir,
					ShadersDir: shadersDir,
					Store:      store,
				},
				PersistProxy: true,
			})
			if err != nil {
				slog.Error("CLI apply failed", "app_id", appID, "game", game.Name, "err", err)
				if errors.Is(err, apply.ErrAntiCheatBlocked) {
					return runtimeErr("%v (pass --force to proceed)", err)
				}
				return runtimeErr("%v", err)
			}

			if applyOut.ProxySaveErr != nil {
				slog.Warn("failed to persist detected proxy DLL", "app_id", appID, "proxy_dll", applyOut.PersistedProxy, "err", applyOut.ProxySaveErr)
				if !asJSON {
					printWarning(errOut, cmd.CommandPath(), errStyle, "failed to persist detected proxy DLL %q: %v", applyOut.PersistedProxy, applyOut.ProxySaveErr)
				}
			}

			if asJSON {
				return emitJSON(out, applyOut.Result)
			}

			printApplyResult(out, game.Name, applyOut.Result, opts.style(out))
			return nil
		},
	}

	addJSONFlag(cmd, &asJSON, "output apply result as JSON")
	cmd.Flags().BoolVarP(&force, "force", "f", false, "allow DLL injection even when anti-cheat is detected")
	addSteamRootFlag(cmd, &steamRoot)
	addConfigDirFlag(cmd, &configDir)
	addBackupDirFlag(cmd, &backupDir)
	addCacheDirFlag(cmd, &cacheDir)
	addShadersDirFlag(cmd, &shadersDir)

	return cmd
}

func printApplyResult(w io.Writer, gameName string, res apply.ApplyResult, st cliStyle) {
	pairs := []kvPair{
		{"Game", formatGameLabel(gameName, res.AppID, st)},
		{"Target Dir", res.TargetDir},
		{"Summary", st.green(res.Summary)},
	}
	if len(res.DeployedFiles) > 0 {
		pairs = append(pairs, kvPair{"Applied DLLs", strings.Join(res.DeployedFiles, ", ")})
	}
	if len(res.PatchedINIs) > 0 {
		pairs = append(pairs, kvPair{"Patched INIs", strings.Join(res.PatchedINIs, ", ")})
	}
	if len(res.RemovedFiles) > 0 {
		pairs = append(pairs, kvPair{"Cleaned Files", strings.Join(res.RemovedFiles, ", ")})
	}
	if res.UserRegPath != "" {
		status := st.dim("Up to date")
		if res.UserRegUpdated {
			status = st.green("Updated")
		}
		pairs = append(pairs, kvPair{"Prefix Reg", fmt.Sprintf("%s %s", status, st.dim("("+res.UserRegPath+")"))})
	}
	if res.ManifestPath != "" {
		pairs = append(pairs, kvPair{"Backup", res.ManifestPath})
	}
	writeKV(w, pairs, st)
}
