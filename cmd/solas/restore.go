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

const restoreLong = `Remove Solas-applied mod files from the game directory, restore backed-up
original files, and revert Wine DLL overrides in user.reg.`

func newRestoreCmd(opts *cliOptions) *cobra.Command {
	var (
		asJSON    bool
		backupDir string
	)

	cmd := &cobra.Command{
		Use:               "restore <appid>",
		GroupID:           groupGame,
		Short:             "Remove applied mods and restore backups",
		Long:              restoreLong,
		Example:           `solas restore 1091500`,
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: completeAppID,
		RunE: func(cmd *cobra.Command, args []string) error {
			appID, err := parseAppIDArg(args[0])
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()

			defer initCLILogging()()

			mgr, err := app.OpenBackupManager(backupDir)
			if err != nil {
				slog.Error("CLI restore failed", "app_id", appID, "err", err)
				return runtimeErr("%v", err)
			}

			res, err := mgr.Restore(appID)
			if err != nil {
				if errors.Is(err, apply.ErrNotApplied) {
					if asJSON {
						return emitJSON(out, apply.RestoreResult{AppID: appID, Restored: false})
					}
					fmt.Fprintf(out, "No applied Solas mods found for AppID %s.\n", appID)
					return nil
				}
				slog.Error("CLI restore failed", "app_id", appID, "err", err)
				return runtimeErr("%v", err)
			}

			if asJSON {
				return emitJSON(out, res)
			}

			printRestoreResult(out, res, opts.style(out))
			return nil
		},
	}

	addJSONFlag(cmd, &asJSON, "output restore result as JSON")
	addBackupDirFlag(cmd, &backupDir)

	return cmd
}

func printRestoreResult(w io.Writer, res apply.RestoreResult, st cliStyle) {
	fmt.Fprintf(w, "%s %s\n", st.green("Restored AppID "+res.AppID), st.dim("("+res.TargetDir+")"))
	var pairs []kvPair
	if len(res.RemovedFiles) > 0 {
		pairs = append(pairs, kvPair{"Removed Files", strings.Join(res.RemovedFiles, ", ")})
	}
	if len(res.RestoredFiles) > 0 {
		pairs = append(pairs, kvPair{"Restored Files", strings.Join(res.RestoredFiles, ", ")})
	}
	if res.UserRegReverted {
		pairs = append(pairs, kvPair{"Prefix Reg", fmt.Sprintf("%s %s", st.green("Reverted"), st.dim("("+res.UserRegPath+")"))})
	}
	if len(pairs) > 0 {
		writeKV(w, pairs, st)
	}
}
