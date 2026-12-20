package main

import (
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/phergul/solas/internal/app"
	"github.com/phergul/solas/internal/inspect"
)

const scanLong = `Scan Steam libraries, inspect installed game executables (PE architecture,
graphics APIs, engine, upscalers, anti-cheat), and report applied mod status.`

func newScanCmd(opts *cliOptions) *cobra.Command {
	var (
		asJSON    bool
		steamRoot string
		configDir string
		backupDir string
	)

	cmd := &cobra.Command{
		Use:     "scan",
		GroupID: groupGame,
		Short:   "Scan Steam libraries and inspect game binaries",
		Long:    scanLong,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			defer initCLILogging()()

			ctx, stop := cliContext()
			defer stop()

			entries, err := app.ScanLibraryWithOptions(ctx, app.ScanOptions{
				SteamRoot: steamRoot,
				BackupDir: backupDir,
				ConfigDir: configDir,
			})
			if err != nil {
				return runtimeErr("%v", err)
			}

			out := cmd.OutOrStdout()
			if asJSON {
				if entries == nil {
					entries = []app.ScannedGame{}
				}
				return emitJSON(out, entries)
			}

			if len(entries) == 0 {
				fmt.Fprintln(out, "No Steam games found.")
				return nil
			}

			printScanTable(out, entries, opts.style(out))
			return nil
		},
	}

	addJSONFlag(cmd, &asJSON, "output scan results as JSON")
	addSteamRootFlag(cmd, &steamRoot)
	addConfigDirFlag(cmd, &configDir)
	addBackupDirFlag(cmd, &backupDir)

	return cmd
}

func printScanTable(w io.Writer, entries []app.ScannedGame, st cliStyle) {
	headers := []string{"APPID", "NAME", "ARCH", "API", "ENGINE", "UPSCALERS", "RENODX", "LUMA", "ANTI-CHEAT", "MODS", "EXECUTABLE"}
	rows := make([][]tableCell, 0, len(entries))
	driftedCount := 0

	dash := func(v string) tableCell {
		if v == "-" {
			return styledCell(v, st.dim)
		}
		return plainCell(v)
	}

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

		luma := "-"
		if e.Luma != nil {
			luma = e.Luma.AssetName
			if e.Luma.Generic {
				luma += " (generic)"
			}
		}

		antiCheat := joinStringTypes(e.Analysis.AntiCheat, ",", "-")
		antiCheatCell := dash(antiCheat)
		if antiCheat != "-" {
			antiCheatCell = styledCell(antiCheat, st.yellow)
		}

		modsCell := styledCell("-", st.dim)
		if e.Applied {
			if e.Drift != nil && e.Drift.Drifted {
				modsCell = styledCell("Drifted", st.yellow)
				driftedCount++
			} else {
				modsCell = styledCell("Applied", st.green)
			}
		}

		exe := e.Analysis.PrimaryRelExe
		if exe == "" {
			exe = "-"
		}

		rows = append(rows, []tableCell{
			styledCell(e.Game.AppID, st.accent),
			plainCell(e.Game.Name),
			dash(arch),
			dash(apis),
			dash(engine),
			dash(upscalers),
			dash(renodx),
			dash(luma),
			antiCheatCell,
			modsCell,
			dash(exe),
		})
	}

	writeTable(w, headers, rows, st)

	if driftedCount == 1 {
		fmt.Fprintf(w, "\n%s\n", st.yellow("1 game has drifted mod files. Run 'solas preview <appid>' to inspect or 'solas apply <appid>' to re-apply."))
	} else if driftedCount > 1 {
		fmt.Fprintf(w, "\n%s\n", st.yellow(fmt.Sprintf("%d games have drifted mod files. Run 'solas preview <appid>' to inspect or 'solas apply <appid>' to re-apply.", driftedCount)))
	}
}
