package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"text/tabwriter"

	"github.com/phergul/solas/internal/app"
	"github.com/phergul/solas/internal/inspect"
)

func runScan(args []string) int {
	fs := flag.NewFlagSet("scan", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	asJSON := fs.Bool("json", false, "output scan results as JSON")
	steamRoot := fs.String("steam-root", "", "explicit Steam root directory to scan")
	backupDir := fs.String("backup-dir", "", "override Solas backups directory")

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

	entries, err := app.ScanLibraryWithBackups(ctx, *steamRoot, *backupDir)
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

func printScanTable(w io.Writer, entries []app.ScannedGame) {
	tw := tabwriter.NewWriter(w, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, "APPID\tNAME\tARCH\tAPI\tENGINE\tUPSCALERS\tRENODX\tANTI-CHEAT\tMODS\tEXECUTABLE")
	driftedCount := 0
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
		mods := "-"
		if e.Applied {
			if e.Drift != nil && e.Drift.Drifted {
				mods = "Drifted"
				driftedCount++
			} else {
				mods = "Applied"
			}
		}
		exe := e.Analysis.PrimaryRelExe
		if exe == "" {
			exe = "-"
		}

		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
			e.Game.AppID,
			e.Game.Name,
			arch,
			apis,
			engine,
			upscalers,
			renodx,
			antiCheat,
			mods,
			exe,
		)
	}
	_ = tw.Flush()
	if driftedCount == 1 {
		fmt.Fprintln(w, "\n1 game has drifted mod files. Run 'solas preview <appid>' to inspect or 'solas apply <appid>' to re-apply.")
	} else if driftedCount > 1 {
		fmt.Fprintf(w, "\n%d games have drifted mod files. Run 'solas preview <appid>' to inspect or 'solas apply <appid>' to re-apply.\n", driftedCount)
	}
}
