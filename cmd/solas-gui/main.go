package main

import (
	"fmt"
	"log/slog"
	"os"
	"strings"

	"github.com/phergul/solas/internal/app"
	"github.com/phergul/solas/internal/config"
	"github.com/phergul/solas/internal/host"
	"github.com/phergul/solas/internal/ui"
)

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if len(args) > 0 {
		if len(args) == 1 {
			switch args[0] {
			case "-v", "--version", "version":
				fmt.Printf("solas-gui %s\n", app.ResolvedVersion())
				return 0
			case "-h", "--help", "help":
				fmt.Println("Usage: solas-gui\n\nLaunch the Solas GTK4 / Libadwaita GUI (normally invoked via `solas`).")
				return 0
			}
		}
		fmt.Fprintf(os.Stderr, "solas-gui: unexpected argument(s): %s\nRun 'solas-gui --help' for usage.\n", strings.Join(args, " "))
		return 2
	}

	ver := app.ResolvedVersion()
	info := host.Detect()
	var logPath string
	if os.Getenv("SOLAS_SMOKE_EXIT") == "1" || os.Getenv("SOLAS_SCREENSHOT_DIR") != "" {
		config.DiscardLogging()
	} else {
		p, cleanup, err := config.InitLogging(config.LogOptions{MirrorStderr: true})
		defer cleanup()
		if err != nil {
			slog.Warn("failed to initialize log file", "path", p, "err", err)
		} else {
			logPath = p
		}
		slog.Info("starting Solas GUI",
			"version", ver,
			"log_path", logPath,
			"session", info.Session,
			"gpu", info.GPUVendor,
		)
	}
	return ui.Run(ver, info, buildUIActions(logPath))
}
