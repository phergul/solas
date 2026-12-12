package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"

	"github.com/phergul/solas/internal/host"
	"github.com/phergul/solas/internal/inspect"
	"github.com/phergul/solas/internal/steam"
	"github.com/phergul/solas/internal/ui"
)

var version = "0.1.0-dev"

type scanOutputEntry struct {
	Game     steam.Game       `json:"game"`
	Analysis inspect.Analysis `json:"analysis"`
}

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if len(args) == 0 {
		loader := func(ctx context.Context) ([]ui.GameEntry, error) {
			return scanLibrary(ctx, "")
		}
		return ui.Run(host.Detect(), loader)
	}

	switch args[0] {
	case "scan":
		return runScan(args[1:])
	case "-h", "--help", "help":
		printUsageTo(os.Stdout)
		return 0
	case "-v", "--version", "version":
		fmt.Printf("solas %s\n", version)
		return 0
	default:
		fmt.Fprintf(os.Stderr, "solas: unknown command or flag %q\n\n", args[0])
		printUsageTo(os.Stderr)
		return 2
	}
}

func runScan(args []string) int {
	fs := flag.NewFlagSet("scan", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	asJSON := fs.Bool("json", false, "output scan results as JSON")
	steamRoot := fs.String("steam-root", "", "explicit Steam root directory to scan")

	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}

	entries, err := scanLibrary(context.Background(), *steamRoot)
	if err != nil {
		fmt.Fprintf(os.Stderr, "solas scan: %v\n", err)
		return 1
	}

	if *asJSON {
		out := make([]scanOutputEntry, len(entries))
		for i, e := range entries {
			out[i] = scanOutputEntry{
				Game:     e.Game,
				Analysis: e.Analysis,
			}
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(out); err != nil {
			fmt.Fprintf(os.Stderr, "solas scan: encode json: %v\n", err)
			return 1
		}
		return 0
	}

	if len(entries) == 0 {
		fmt.Println("No Steam games found.")
		return 0
	}

	printScanTable(os.Stdout, entries)
	return 0
}

func scanLibrary(ctx context.Context, steamRoot string) ([]ui.GameEntry, error) {
	var (
		games []steam.Game
		err   error
	)
	if strings.TrimSpace(steamRoot) != "" {
		games, err = steam.ScanRoot(steamRoot)
	} else {
		games, err = steam.Scan()
	}
	if err != nil {
		return nil, err
	}
	if len(games) == 0 {
		return nil, nil
	}

	dirs := make([]string, len(games))
	for i, g := range games {
		dirs[i] = g.InstallDir
	}
	analyses := inspect.AnalyzeAll(ctx, dirs)

	entries := make([]ui.GameEntry, len(games))
	for i := range games {
		entries[i] = ui.GameEntry{
			Game:     games[i],
			Analysis: analyses[i],
		}
	}
	return entries, nil
}

func printScanTable(w io.Writer, entries []ui.GameEntry) {
	tw := tabwriter.NewWriter(w, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, "APPID\tNAME\tARCH\tAPI\tENGINE\tUPSCALERS\tANTI-CHEAT\tEXECUTABLE")
	for _, e := range entries {
		arch := string(e.Analysis.Arch)
		if e.Analysis.IsNativeLinux {
			arch = "Linux"
		}
		if arch == "" {
			arch = "-"
		}

		apis := joinGraphicsAPIs(e.Analysis.GraphicsAPIs)
		engine := string(e.Analysis.Engine)
		if engine == "" || engine == string(inspect.EngineUnknown) {
			engine = "-"
		}
		upscalers := joinUpscalers(e.Analysis.Upscalers)
		antiCheat := joinAntiCheat(e.Analysis.AntiCheat)
		exe := e.Analysis.PrimaryRelExe
		if exe == "" {
			exe = "-"
		}

		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
			e.Game.AppID,
			e.Game.Name,
			arch,
			apis,
			engine,
			upscalers,
			antiCheat,
			exe,
		)
	}
	_ = tw.Flush()
}

func joinGraphicsAPIs(apis []inspect.GraphicsAPI) string {
	if len(apis) == 0 {
		return "-"
	}
	parts := make([]string, len(apis))
	for i, a := range apis {
		parts[i] = string(a)
	}
	return strings.Join(parts, ",")
}

func joinUpscalers(upscalers []inspect.Upscaler) string {
	if len(upscalers) == 0 {
		return "-"
	}
	parts := make([]string, len(upscalers))
	for i, u := range upscalers {
		parts[i] = string(u)
	}
	return strings.Join(parts, ",")
}

func joinAntiCheat(acs []inspect.AntiCheat) string {
	if len(acs) == 0 {
		return "-"
	}
	parts := make([]string, len(acs))
	for i, ac := range acs {
		parts[i] = string(ac)
	}
	return strings.Join(parts, ",")
}

func printUsageTo(w *os.File) {
	fmt.Fprintf(w, `Linux-native graphics mod and Steam Proton launch manager

Usage:
  solas                         Launch the GTK4 / Libadwaita GUI
  solas scan [flags]            Scan Steam libraries and inspect game binaries
  solas help                    Show this help message
  solas version                 Print version information

Scan flags:
  --json                        Output scan results as JSON
  --steam-root <path>           Override Steam root directory
`)
}
