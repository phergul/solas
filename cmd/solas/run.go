package main

import (
	"errors"
	"strings"

	"github.com/spf13/cobra"

	"github.com/phergul/solas/internal/runner"
)

const runLong = `Resolve the Steam game's Solas config, merge environment variables and launch
wrappers, and replace the current process via syscall.Exec.

Intended for Steam LaunchOptions: 'solas run -- %command%'.`

const runExample = `solas run -- %command%
solas run --app-id 1091500 -- env`

func newRunCmd() *cobra.Command {
	var appID string

	cmd := &cobra.Command{
		Use:                "run [--app-id APPID] -- <command> [args...]",
		GroupID:            groupSteam,
		Short:              "Steam launch wrapper (syscall.Exec)",
		Long:               runLong,
		Example:            runExample,
		DisableFlagParsing: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if wantsRunHelp(args) {
				return cmd.Help()
			}
			if err := runner.Run(args); err != nil {
				if errors.Is(err, runner.ErrUsage) {
					return usageErr("%v", err)
				}
				return runtimeErr("%v", err)
			}
			return nil
		},
	}

	cmd.Flags().StringVar(&appID, "app-id", "", "explicit Steam App ID override")
	setFlagPlaceholder(cmd.Flags(), "app-id", "APPID")
	_ = cmd.RegisterFlagCompletionFunc("app-id", completeAppID)
	return cmd
}

// wantsRunHelp reports whether arguments to `solas run` request help before the target command or `--`.
func wantsRunHelp(args []string) bool {
	for i := 0; i < len(args); i++ {
		tok := args[i]
		switch {
		case tok == "--":
			return false
		case tok == "-h" || tok == "--help":
			return true
		case tok == "--app-id":
			i++
		case strings.HasPrefix(tok, "--app-id="):
			continue
		case strings.HasPrefix(tok, "-") && tok != "-":
			continue
		default:
			// First positional token starts the wrapped command; any flags after belong to it.
			return false
		}
	}
	return false
}
