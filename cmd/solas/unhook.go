package main

import (
	"log/slog"

	"github.com/spf13/cobra"

	"github.com/phergul/solas/internal/app"
)

const unhookLong = `Back up localconfig.vdf and remove the Solas LaunchOptions wrapper for a game,
restoring any previously saved custom LaunchOptions unless --clear is passed.

Steam must not be running while localconfig.vdf is modified.`

const unhookExample = `solas unhook 1091500
solas unhook 1091500 --clear`

func newUnhookCmd(opts *cliOptions) *cobra.Command {
	var (
		asJSON     bool
		steamRoot  string
		configDir  string
		clearSaved bool
	)

	cmd := &cobra.Command{
		Use:               "unhook <appid>",
		GroupID:           groupSteam,
		Short:             "Remove Solas from Steam LaunchOptions and restore previous options",
		Long:              unhookLong,
		Example:           unhookExample,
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

			res, err := app.UnhookLocalConfigForGame(store, game, clearSaved)
			if err != nil {
				slog.Error("CLI unhook failed", "app_id", appID, "game", game.Name, "err", err)
				return runtimeErr("%v", err)
			}

			if asJSON {
				return emitJSON(out, res)
			}

			printHookResult(out, game.Name, appID, res, true, opts.style(out))
			return nil
		},
	}

	addJSONFlag(cmd, &asJSON, "output unhook result as JSON")
	cmd.Flags().BoolVar(&clearSaved, "clear", false, "clear LaunchOptions instead of restoring previously saved custom options")
	addSteamRootFlag(cmd, &steamRoot)
	addConfigDirFlag(cmd, &configDir)

	return cmd
}
