package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/phergul/solas/internal/config"
	"github.com/phergul/solas/internal/host"
	"github.com/phergul/solas/internal/runner"
	"github.com/phergul/solas/internal/ui"
)

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if len(args) == 0 {
		ver := resolvedVersion()
		info := host.Detect()
		var logPath string
		if os.Getenv("SOLAS_SMOKE_EXIT") == "1" {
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

	switch args[0] {
	case "run":
		if err := runner.Run(args[1:]); err != nil {
			if errors.Is(err, runner.ErrUsage) {
				fmt.Fprintln(os.Stderr, err)
				return 2
			}
			fmt.Fprintf(os.Stderr, "solas run: %v\n", err)
			return 1
		}
		return 0
	case "preview":
		return runPreview(args[1:])
	case "apply":
		return runApply(args[1:])
	case "restore":
		return runRestore(args[1:])
	case "scan":
		return runScan(args[1:])
	case "shaders":
		return runShaders(args[1:])
	case "-h", "--help", "help":
		printUsageTo(os.Stdout)
		return 0
	case "-v", "--version", "version":
		fmt.Printf("solas %s\n", resolvedVersion())
		return 0
	default:
		fmt.Fprintf(os.Stderr, "solas: unknown command or flag %q\n\n", args[0])
		printUsageTo(os.Stderr)
		return 2
	}
}

func openConfigStore(configDir string) (*config.Store, error) {
	if strings.TrimSpace(configDir) != "" {
		return config.NewStore(configDir), nil
	}
	return config.DefaultStore()
}

func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func cliContext() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
}

func reorderFlagsFirst(args []string, fs *flag.FlagSet) []string {
	type boolFlag interface {
		IsBoolFlag() bool
	}
	valueFlags := make(map[string]bool)
	fs.VisitAll(func(f *flag.Flag) {
		if bf, ok := f.Value.(boolFlag); ok && bf.IsBoolFlag() {
			return
		}
		valueFlags["-"+f.Name] = true
		valueFlags["--"+f.Name] = true
	})

	var flags, positional []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			// Preserve "--" so arguments after it (including "-..." tokens) remain positional.
			out := make([]string, 0, len(flags)+1+len(positional)+len(args)-i-1)
			out = append(out, flags...)
			out = append(out, "--")
			out = append(out, positional...)
			out = append(out, args[i+1:]...)
			return out
		}
		if strings.HasPrefix(arg, "-") && arg != "-" {
			flags = append(flags, arg)
			if valueFlags[arg] && !strings.Contains(arg, "=") && i+1 < len(args) {
				i++
				flags = append(flags, args[i])
			}
			continue
		}
		positional = append(positional, arg)
	}
	return append(flags, positional...)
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

func printUsageTo(w *os.File) {
	fmt.Fprintf(w, `Linux-native graphics mod and Steam Proton launch manager

Usage:
  solas                              Launch the GTK4 / Libadwaita GUI
  solas run [--app-id <id>] -- ...   Steam launch wrapper (syscall.Exec)
  solas preview [flags] <appid>      Preview planned DLL chain, env, and command
  solas apply [flags] <appid>        Deploy planned mod DLLs, INIs, and Wine overrides
  solas restore [flags] <appid>      Remove deployed mods and restore backups
  solas scan [flags]                 Scan Steam libraries and inspect game binaries
  solas shaders <subcommand>         Manage shared ReShade shader packs (list, install, remove, update)
  solas help                         Show this help message
  solas version                      Print version information

Flags:
  --app-id <id>                      Explicit Steam App ID override (run)
  --json                             Output results as JSON
  --steam-root <path>                Override Steam root directory (scan, preview, apply)
  --config-dir <path>                Override Solas config directory (preview, apply)
  --backup-dir <path>                Override Solas backups directory (apply, restore)
  --cache-dir <path>                 Override Solas downloads cache directory (apply)
  --shaders-dir <path>               Override shared ReShade shaders directory (apply)
  --force                            Allow DLL injection when anti-cheat is detected (apply)
`)
}
