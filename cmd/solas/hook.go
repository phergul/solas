package main

import (
	"io"
	"log/slog"

	"github.com/spf13/cobra"

	"github.com/phergul/solas/internal/app"
	"github.com/phergul/solas/internal/steam"
)

const hookLong = `Back up localconfig.vdf, save the game's previous LaunchOptions for symmetric
unhooking, and patch Steam LaunchOptions to invoke 'solas run -- %command%'.

Steam must not be running while localconfig.vdf is modified.`

func newHookCmd(opts *cliOptions) *cobra.Command {
	var (
		asJSON    bool
		steamRoot string
		configDir string
		solasBin  string
	)

	cmd := &cobra.Command{
		Use:               "hook <appid>",
		GroupID:           groupSteam,
		Short:             "Set Steam LaunchOptions to 'solas run -- %command%'",
		Long:              hookLong,
		Example:           `solas hook 1091500`,
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: completeAppID,
		RunE: func(cmd *cobra.Command, args []string) error {
			appID, err := parseAppIDArg(args[0])
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()

			defer initCLILogging()()

			store, err := openConfigStore(configDir)
			if err != nil {
				return runtimeErr("%v", err)
			}

			game, err := app.FindGameByAppID(steamRoot, appID)
			if err != nil {
				return runtimeErr("%v", err)
			}

			res, err := app.HookLocalConfigForGame(store, game, solasBin)
			if err != nil {
				slog.Error("CLI hook failed", "app_id", appID, "game", game.Name, "err", err)
				return runtimeErr("%v", err)
			}

			if asJSON {
				return emitJSON(out, res)
			}

			printHookResult(out, game.Name, appID, res, false, opts.style(out))
			return nil
		},
	}

	addJSONFlag(cmd, &asJSON, "output hook result as JSON")
	addSteamRootFlag(cmd, &steamRoot)
	addConfigDirFlag(cmd, &configDir)
	addFileFlag(cmd, &solasBin, "solas-bin", "explicit solas binary path to use in LaunchOptions")

	return cmd
}

func printHookResult(w io.Writer, gameName, appID string, res steam.HookResult, unhook bool, st cliStyle) {
	pairs := []kvPair{
		{"Game", formatGameLabel(gameName, appID, st)},
		{"VDF", res.VDFPath},
	}

	var status string
	switch {
	case !res.Changed && unhook:
		status = st.dim("Not hooked by Solas (no changes)")
	case !res.Changed:
		status = st.dim("Already hooked (no changes)")
	case unhook && res.NewOptions != "":
		status = st.green("Unhooked (restored previous launch options)")
	case unhook:
		status = st.green("Unhooked (cleared launch options)")
	default:
		status = st.green("Hooked")
	}
	pairs = append(pairs, kvPair{"Status", status})

	if res.PreviousOptions != "" {
		pairs = append(pairs, kvPair{"Previous", res.PreviousOptions})
	}
	if res.NewOptions != "" {
		pairs = append(pairs, kvPair{"Current", res.NewOptions})
	} else {
		pairs = append(pairs, kvPair{"Current", st.dim("(empty)")})
	}
	if res.BackupPath != "" {
		pairs = append(pairs, kvPair{"Backup", res.BackupPath})
	}
	writeKV(w, pairs, st)
}
