package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/phergul/solas/internal/catalog"
	"github.com/phergul/solas/internal/inspect"
	"github.com/phergul/solas/internal/steam"
)

type scanOutputEntry struct {
	Game     steam.Game           `json:"game"`
	Analysis inspect.Analysis     `json:"analysis"`
	RenoDX   *catalog.RenoDXMatch `json:"renodx,omitempty"`
}

func runScan(args []string) int {
	fs := flag.NewFlagSet("scan", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	asJSON := fs.Bool("json", false, "output scan results as JSON")
	steamRoot := fs.String("steam-root", "", "explicit Steam root directory to scan")

	if err := fs.Parse(reorderFlagsFirst(args, fs)); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() != 0 {
		fmt.Fprintf(os.Stderr, "solas scan: unexpected argument %q\nusage: solas scan [flags]\n", fs.Arg(0))
		return 2
	}

	ctx, stop := cliContext()
	defer stop()

	entries, err := scanLibrary(ctx, *steamRoot)
	if err != nil {
		fmt.Fprintf(os.Stderr, "solas scan: %v\n", err)
		return 1
	}

	if *asJSON {
		if err := writeJSON(os.Stdout, entries); err != nil {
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

func scanGames(steamRoot string) ([]steam.Game, error) {
	if strings.TrimSpace(steamRoot) != "" {
		return steam.ScanRoot(steamRoot)
	}
	return steam.Scan()
}

func scanLibrary(ctx context.Context, steamRoot string) ([]scanOutputEntry, error) {
	games, err := scanGames(steamRoot)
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
	catIdx := loadRenoDXCatalog(ctx)
	matcher := catIdx.NewRenoDXMatcher()

	entries := make([]scanOutputEntry, len(games))
	for i := range games {
		g := games[i]
		entries[i] = scanOutputEntry{
			Game:     g,
			Analysis: analyses[i],
			RenoDX:   matcher.MatchGame(g.AppID, g.Name, g.InstallDir, analyses[i]),
		}
	}
	return entries, nil
}

func loadRenoDXCatalog(ctx context.Context) catalog.Index {
	c, err := catalog.DefaultClient()
	if err != nil {
		slog.Warn("failed to open catalog client", "err", err)
		return catalog.Index{}
	}
	refreshCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	idx, err := c.LoadOrRefreshRenoDX(refreshCtx)
	if err != nil {
		slog.Warn("failed to refresh RenoDX catalog", "err", err)
	}
	return idx
}

func printScanTable(w io.Writer, entries []scanOutputEntry) {
	tw := tabwriter.NewWriter(w, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, "APPID\tNAME\tARCH\tAPI\tENGINE\tUPSCALERS\tRENODX\tANTI-CHEAT\tEXECUTABLE")
	for _, e := range entries {
		arch := string(e.Analysis.Arch)
		if e.Analysis.IsNativeLinux {
			arch = "Linux"
		}
		if arch == "" {
			arch = "-"
		}

		apis := joinStringTypes(e.Analysis.GraphicsAPIs, ",", "-")
		engine := string(e.Analysis.Engine)
		if engine == "" || engine == string(inspect.EngineUnknown) {
			engine = "-"
		}
		upscalers := joinStringTypes(e.Analysis.Upscalers, ",", "-")
		renodx := "-"
		if e.RenoDX != nil {
			renodx = e.RenoDX.AddonName
			if e.RenoDX.Generic {
				renodx += " (generic)"
			}
		}
		antiCheat := joinStringTypes(e.Analysis.AntiCheat, ",", "-")
		exe := e.Analysis.PrimaryRelExe
		if exe == "" {
			exe = "-"
		}

		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
			e.Game.AppID,
			e.Game.Name,
			arch,
			apis,
			engine,
			upscalers,
			renodx,
			antiCheat,
			exe,
		)
	}
	_ = tw.Flush()
}
