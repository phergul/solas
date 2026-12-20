package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/phergul/solas/internal/app"
	"github.com/phergul/solas/internal/config"
)

const (
	groupGame      = "game"
	groupSteam     = "steam"
	groupResources = "resources"
	groupOther     = "other"
)

const rootLong = `Linux-native graphics mod and Steam Proton launch manager.
Run without arguments to launch the GTK4 / Libadwaita GUI.`

type cliOptions struct {
	colorMode string
}

func (o *cliOptions) style(w io.Writer) cliStyle {
	return newStyle(o.colorMode, w)
}

type cliError struct {
	code     int
	msg      string
	showHint bool
}

func (e *cliError) Error() string { return e.msg }

func usageErr(format string, args ...any) error {
	return &cliError{code: 2, msg: fmt.Sprintf(format, args...), showHint: true}
}

func runtimeErr(format string, args ...any) error {
	return &cliError{code: 1, msg: fmt.Sprintf(format, args...)}
}

func newRootCmd(opts *cliOptions, stdout, stderr io.Writer) *cobra.Command {
	cobra.EnableCommandSorting = false
	var showVersion bool

	root := &cobra.Command{
		Use:           "solas",
		Short:         "Linux-native graphics mod and Steam Proton launch manager",
		Long:          rootLong,
		SilenceUsage:  true,
		SilenceErrors: true,
		PersistentPreRunE: func(_ *cobra.Command, _ []string) error {
			normalized, err := validateColorMode(opts.colorMode)
			if err != nil {
				return usageErr("%v", err)
			}
			opts.colorMode = normalized
			return nil
		},
		RunE: func(cmd *cobra.Command, _ []string) error {
			if showVersion {
				fmt.Fprintf(cmd.OutOrStdout(), "solas %s\n", app.ResolvedVersion())
				return nil
			}
			renderHelp(cmd, cmd.OutOrStdout(), opts.style(cmd.OutOrStdout()))
			return nil
		},
	}

	root.SetOut(stdout)
	root.SetErr(stderr)
	root.Flags().SortFlags = true
	root.PersistentFlags().SortFlags = true

	root.PersistentFlags().StringVar(&opts.colorMode, "color", "auto", "set color output to auto, always, or never")
	setFlagPlaceholder(root.PersistentFlags(), "color", "WHEN")
	_ = root.RegisterFlagCompletionFunc("color", completeColorMode)

	root.Flags().BoolVarP(&showVersion, "version", "v", false, "print version information")

	root.AddGroup(
		&cobra.Group{ID: groupGame, Title: "Game management"},
		&cobra.Group{ID: groupSteam, Title: "Steam integration"},
		&cobra.Group{ID: groupResources, Title: "Resources"},
		&cobra.Group{ID: groupOther, Title: "Other"},
	)

	root.SetHelpCommandGroupID(groupOther)
	root.SetCompletionCommandGroupID(groupOther)
	root.SetHelpFunc(func(cmd *cobra.Command, _ []string) {
		renderHelp(cmd, cmd.OutOrStdout(), opts.style(cmd.OutOrStdout()))
	})
	root.SetUsageFunc(func(cmd *cobra.Command) error {
		renderHelp(cmd, cmd.OutOrStdout(), opts.style(cmd.OutOrStdout()))
		return nil
	})

	root.AddCommand(
		newScanCmd(opts),
		newPreviewCmd(opts),
		newApplyCmd(opts),
		newRestoreCmd(opts),
		newRunCmd(opts),
		newHookCmd(opts),
		newUnhookCmd(opts),
		newShadersCmd(opts),
	)

	root.InitDefaultCompletionCmd()
	root.InitDefaultHelpCmd()
	root.AddCommand(newVersionCmd())
	for _, sub := range root.Commands() {
		switch sub.Name() {
		case "help":
			sub.Short = "Help about any command"
			sub.Long = "Display help text and options for any Solas command or subcommand."
		case "completion":
			sub.Short = "Generate shell completion scripts"
		}
	}

	return root
}

func parseAppIDArg(raw string) (string, error) {
	appID, err := config.ValidateAppID(raw)
	if err != nil {
		return "", usageErr("%v", err)
	}
	return appID, nil
}

func openConfigStore(configDir string) (*config.Store, error) {
	if strings.TrimSpace(configDir) != "" {
		return config.NewStore(configDir), nil
	}
	return config.DefaultStore()
}

func emitJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return runtimeErr("encode json: %v", err)
	}
	return nil
}

func cliContext() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
}

func initCLILogging() func() {
	_, cleanup, _ := config.InitLogging(config.LogOptions{MirrorStderr: false})
	return cleanup
}

func printWarning(w io.Writer, cmdPath string, st cliStyle, format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	fmt.Fprintf(w, "%s %s %s\n", st.yellow(cmdPath+":"), st.yellow("warning:"), msg)
}

func joinStringTypes[T ~string](items []T, sep, empty string) string {
	if len(items) == 0 {
		return empty
	}
	parts := make([]string, len(items))
	for i, item := range items {
		parts[i] = string(item)
	}
	return strings.Join(parts, sep)
}
