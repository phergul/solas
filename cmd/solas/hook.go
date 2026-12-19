package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"

	"github.com/phergul/solas/internal/app"
	"github.com/phergul/solas/internal/config"
	"github.com/phergul/solas/internal/steam"
)

func runHook(args []string) int {
	fs := flag.NewFlagSet("hook", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	asJSON := fs.Bool("json", false, "output hook result as JSON")
	steamRoot := fs.String("steam-root", "", "explicit Steam root directory to scan")
	configDir := fs.String("config-dir", "", "override Solas config directory")
	solasBin := fs.String("solas-bin", "", "explicit solas binary path to use in LaunchOptions")

	if err := fs.Parse(reorderFlagsFirst(args, fs)); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "usage: solas hook [flags] <appid>")
		return 2
	}
	appID := strings.TrimSpace(fs.Arg(0))

	_, cleanupLog, _ := config.InitLogging(config.LogOptions{MirrorStderr: false})
	defer cleanupLog()

	store, err := openConfigStore(*configDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "solas hook: %v\n", err)
		return 1
	}

	game, err := app.FindGameByAppID(*steamRoot, appID)
	if err != nil {
		fmt.Fprintf(os.Stderr, "solas hook: %v\n", err)
		return 1
	}

	res, err := app.HookLocalConfigForGame(store, game, *solasBin)
	if err != nil {
		slog.Error("CLI hook failed", "app_id", appID, "game", game.Name, "err", err)
		fmt.Fprintf(os.Stderr, "solas hook: %v\n", err)
		return 1
	}

	if *asJSON {
		if err := writeJSON(os.Stdout, res); err != nil {
			fmt.Fprintf(os.Stderr, "solas hook: encode json: %v\n", err)
			return 1
		}
		return 0
	}

	printHookResult(os.Stdout, game.Name, appID, res, false)
	return 0
}

func runUnhook(args []string) int {
	fs := flag.NewFlagSet("unhook", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	asJSON := fs.Bool("json", false, "output unhook result as JSON")
	steamRoot := fs.String("steam-root", "", "explicit Steam root directory to scan")
	configDir := fs.String("config-dir", "", "override Solas config directory")
	clearSaved := fs.Bool("clear", false, "clear LaunchOptions instead of restoring previously saved custom options")

	if err := fs.Parse(reorderFlagsFirst(args, fs)); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "usage: solas unhook [flags] <appid>")
		return 2
	}
	appID := strings.TrimSpace(fs.Arg(0))

	_, cleanupLog, _ := config.InitLogging(config.LogOptions{MirrorStderr: false})
	defer cleanupLog()

	store, err := openConfigStore(*configDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "solas unhook: %v\n", err)
		return 1
	}

	game, err := app.FindGameByAppID(*steamRoot, appID)
	if err != nil {
		fmt.Fprintf(os.Stderr, "solas unhook: %v\n", err)
		return 1
	}

	res, err := app.UnhookLocalConfigForGame(store, game, *clearSaved)
	if err != nil {
		slog.Error("CLI unhook failed", "app_id", appID, "game", game.Name, "err", err)
		fmt.Fprintf(os.Stderr, "solas unhook: %v\n", err)
		return 1
	}

	if *asJSON {
		if err := writeJSON(os.Stdout, res); err != nil {
			fmt.Fprintf(os.Stderr, "solas unhook: encode json: %v\n", err)
			return 1
		}
		return 0
	}

	printHookResult(os.Stdout, game.Name, appID, res, true)
	return 0
}

func printHookResult(w io.Writer, gameName, appID string, res steam.HookResult, unhook bool) {
	if gameName != "" {
		fmt.Fprintf(w, "Game:     %s (AppID %s)\n", gameName, appID)
	} else {
		fmt.Fprintf(w, "Game:     AppID %s\n", appID)
	}
	fmt.Fprintf(w, "VDF:      %s\n", res.VDFPath)
	switch {
	case !res.Changed && unhook:
		fmt.Fprintln(w, "Status:   Not hooked by Solas (no changes)")
	case !res.Changed:
		fmt.Fprintln(w, "Status:   Already hooked (no changes)")
	case unhook && res.NewOptions != "":
		fmt.Fprintln(w, "Status:   Unhooked (restored previous launch options)")
	case unhook:
		fmt.Fprintln(w, "Status:   Unhooked (cleared launch options)")
	default:
		fmt.Fprintln(w, "Status:   Hooked")
	}
	if res.PreviousOptions != "" {
		fmt.Fprintf(w, "Previous: %s\n", res.PreviousOptions)
	}
	if res.NewOptions != "" {
		fmt.Fprintf(w, "Current:  %s\n", res.NewOptions)
	} else {
		fmt.Fprintln(w, "Current:  (empty)")
	}
	if res.BackupPath != "" {
		fmt.Fprintf(w, "Backup:   %s\n", res.BackupPath)
	}
}
