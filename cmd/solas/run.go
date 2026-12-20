package main

import (
	"errors"
	"strings"

	"github.com/spf13/cobra"

	"github.com/phergul/solas/internal/config"
	"github.com/phergul/solas/internal/runner"
)

const runLong = `Resolve the Steam game's Solas config, merge environment variables and launch
wrappers, and replace the current process via syscall.Exec.

Intended for Steam LaunchOptions: 'solas run -- %command%'.`

const runExample = `solas run -- %command%
solas run --app-id 1091500 -- env`

func newRunCmd(opts *cliOptions) *cobra.Command {
	cmd := &cobra.Command{
		Use:                "run [--app-id APPID] -- <command> [args...]",
		GroupID:            groupSteam,
		Short:              "Steam launch wrapper (syscall.Exec)",
		Long:               runLong,
		Example:            runExample,
		DisableFlagParsing: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			runArgs, colorMode, help, err := parseRunFlags(args, opts.colorMode)
			opts.colorMode = colorMode
			if err != nil {
				return usageErr("%v", err)
			}
			if help {
				return cmd.Help()
			}
			if err := runner.Run(runArgs); err != nil {
				if errors.Is(err, runner.ErrUsage) {
					return usageErr("%s", formatRunUsageError(err))
				}
				if errors.Is(err, config.ErrInvalidAppID) {
					return usageErr("%v", err)
				}
				return runtimeErr("%v", err)
			}
			return nil
		},
	}

	cmd.Flags().String("app-id", "", "explicit Steam App ID override")
	setFlagPlaceholder(cmd.Flags(), "app-id", "APPID")
	return cmd
}

type parsedRunInvocation struct {
	isRun     bool
	wantsHelp bool
	colorMode string
	runArgs   []string
	err       error
}

// parseRunInvocation inspects top-level CLI arguments to detect `solas [--color WHEN] run ...`
// before Cobra initialization, preserving <2ms Steam launch overhead.
func parseRunInvocation(args []string) parsedRunInvocation {
	colorMode := "auto"
	var colorErr error

	i := 0
	for i < len(args) {
		tok := args[i]
		if tok == "--color" {
			if i+1 >= len(args) {
				return parsedRunInvocation{}
			}
			val := args[i+1]
			if colorErr == nil {
				if norm, err := validateColorMode(val); err != nil {
					colorErr = err
				} else {
					colorMode = norm
				}
			}
			i += 2
			continue
		}
		if val, ok := strings.CutPrefix(tok, "--color="); ok {
			if colorErr == nil {
				if norm, err := validateColorMode(val); err != nil {
					colorErr = err
				} else {
					colorMode = norm
				}
			}
			i++
			continue
		}
		break
	}

	if i >= len(args) || args[i] != "run" {
		return parsedRunInvocation{}
	}

	if colorErr != nil {
		return parsedRunInvocation{
			isRun:     true,
			colorMode: colorMode,
			err:       colorErr,
		}
	}

	runArgs, mode, help, err := parseRunFlags(args[i+1:], colorMode)
	return parsedRunInvocation{
		isRun:     true,
		wantsHelp: help,
		colorMode: mode,
		runArgs:   runArgs,
		err:       err,
	}
}

// parseRunFlags extracts `--color` and help flags appearing before `--` or the wrapped command
// in `solas run` arguments, returning the remaining arguments to forward to runner.Run.
func parseRunFlags(args []string, initialColor string) (cleanArgs []string, colorMode string, wantsHelp bool, err error) {
	colorMode = initialColor
	if colorMode == "" {
		colorMode = "auto"
	}

	cleanArgs = make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		tok := args[i]
		switch {
		case tok == "--":
			cleanArgs = append(cleanArgs, args[i:]...)
			return cleanArgs, colorMode, wantsHelp, nil
		case tok == "-h" || tok == "--help":
			wantsHelp = true
		case tok == "--color":
			if i+1 >= len(args) || args[i+1] == "--" {
				return nil, colorMode, false, errors.New("--color requires a value (expected auto, always, or never)")
			}
			norm, verr := validateColorMode(args[i+1])
			if verr != nil {
				return nil, colorMode, false, verr
			}
			colorMode = norm
			i++
		case strings.HasPrefix(tok, "--color="):
			val, _ := strings.CutPrefix(tok, "--color=")
			norm, verr := validateColorMode(val)
			if verr != nil {
				return nil, colorMode, false, verr
			}
			colorMode = norm
		case tok == "--app-id":
			cleanArgs = append(cleanArgs, tok)
			if i+1 < len(args) && args[i+1] != "--" {
				cleanArgs = append(cleanArgs, args[i+1])
				i++
			}
		case strings.HasPrefix(tok, "--app-id="):
			cleanArgs = append(cleanArgs, tok)
		case strings.HasPrefix(tok, "-") && tok != "-":
			cleanArgs = append(cleanArgs, tok)
		default:
			// First positional token starts the wrapped command; any flags after belong to it.
			cleanArgs = append(cleanArgs, args[i:]...)
			return cleanArgs, colorMode, wantsHelp, nil
		}
	}
	return cleanArgs, colorMode, wantsHelp, nil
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
		case tok == "--app-id", tok == "--color":
			if i+1 < len(args) && args[i+1] == "--" {
				return false
			}
			i++
		case strings.HasPrefix(tok, "--app-id="), strings.HasPrefix(tok, "--color="):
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

func formatRunUsageError(err error) string {
	msg := err.Error()
	prefix := runner.ErrUsage.Error()
	if detail, ok := strings.CutPrefix(msg, prefix+": "); ok && detail != "" {
		return detail
	}
	if msg == prefix {
		return "missing target command"
	}
	return msg
}
