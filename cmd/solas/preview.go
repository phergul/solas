package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/phergul/solas/internal/app"
	"github.com/phergul/solas/internal/apply"
	"github.com/phergul/solas/internal/catalog"
	"github.com/phergul/solas/internal/config"
	"github.com/phergul/solas/internal/inspect"
	"github.com/phergul/solas/internal/planner"
	"github.com/phergul/solas/internal/steam"
)

type previewOutput struct {
	AppID      string               `json:"app_id"`
	Game       *steam.Game          `json:"game,omitempty"`
	Analysis   *inspect.Analysis    `json:"analysis,omitempty"`
	RenoDX     *catalog.RenoDXMatch `json:"renodx,omitempty"`
	Configured bool                 `json:"configured"`
	Applied    bool                 `json:"applied"`
	Drift      *apply.DriftReport   `json:"drift,omitempty"`
	Config     config.GameConfig    `json:"config"`
	Plan       planner.Plan         `json:"plan"`
	Command    string               `json:"command_preview"`
	DLLChain   string               `json:"dll_chain_summary"`
}

func runPreview(args []string) int {
	fs := flag.NewFlagSet("preview", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	asJSON := fs.Bool("json", false, "output plan preview as JSON")
	steamRoot := fs.String("steam-root", "", "explicit Steam root directory to scan")
	configDir := fs.String("config-dir", "", "override Solas config directory")
	backupDir := fs.String("backup-dir", "", "override Solas backups directory")

	// Allow <appid> either before or after flags (e.g. `solas preview 1091500 --json`).
	reordered := reorderFlagsFirst(args, fs)
	if err := fs.Parse(reordered); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}

	if fs.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "usage: solas preview [flags] <appid>")
		return 2
	}
	appID := strings.TrimSpace(fs.Arg(0))

	store, err := openConfigStore(*configDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "solas preview: %v\n", err)
		return 1
	}

	cfg, configured, err := store.Load(appID)
	if err != nil {
		fmt.Fprintf(os.Stderr, "solas preview: %v\n", err)
		return 1
	}

	ctx, stop := cliContext()
	defer stop()

	var (
		foundGame   *steam.Game
		analysis    inspect.Analysis
		renodxMatch *catalog.RenoDXMatch
	)
	if g, a, findErr := app.FindInstalledGame(*steamRoot, appID); findErr == nil {
		foundGame = &g
		if cfg.TargetExe != "" {
			a, _ = a.ResolveTarget(cfg.TargetExe)
		}
		analysis = a
	} else if !errors.Is(findErr, app.ErrGameNotFound) {
		fmt.Fprintf(os.Stderr, "solas preview: warning: failed to inspect installed game %s: %v\n", appID, findErr)
	}

	if foundGame == nil && !configured {
		fmt.Fprintf(os.Stderr, "solas preview: app %s not found in Steam libraries and has no saved config\n", appID)
		return 1
	}

	var plan planner.Plan
	if foundGame != nil {
		cfg, plan, renodxMatch = app.PrepareGamePlan(ctx, cfg, *foundGame, analysis, nil, true)
	} else {
		plan = planner.Build(cfg, analysis)
	}

	var modState apply.State
	if mgr, mgrErr := app.OpenBackupManager(*backupDir); mgrErr == nil {
		if st, stErr := mgr.Status(appID); stErr == nil {
			modState = st
		} else {
			fmt.Fprintf(os.Stderr, "solas preview: warning: failed to check mod status for %s: %v\n", appID, stErr)
		}
	}

	if *asJSON {
		out := previewOutput{
			AppID:      appID,
			Game:       foundGame,
			RenoDX:     renodxMatch,
			Configured: configured,
			Applied:    modState.Applied,
			Drift:      modState.Drift,
			Config:     cfg,
			Plan:       plan,
			Command:    plan.CommandPreview(),
			DLLChain:   plan.DLLChainSummary(),
		}
		if foundGame != nil {
			a := analysis
			out.Analysis = &a
		}
		if err := writeJSON(os.Stdout, out); err != nil {
			fmt.Fprintf(os.Stderr, "solas preview: encode json: %v\n", err)
			return 1
		}
		return 0
	}

	printPreview(os.Stdout, appID, foundGame, analysis, cfg, renodxMatch, configured, modState, plan)
	return 0
}

func printPreview(w io.Writer, appID string, game *steam.Game, analysis inspect.Analysis, cfg config.GameConfig, renodxMatch *catalog.RenoDXMatch, configured bool, modState apply.State, plan planner.Plan) {
	if game != nil {
		fmt.Fprintf(w, "Game:             %s (AppID %s)\n", game.Name, appID)
		if analysis.PrimaryRelExe != "" {
			exeLabel := analysis.PrimaryRelExe
			if cfg.TargetExe != "" {
				if _, ok := analysis.ResolveTarget(cfg.TargetExe); ok {
					exeLabel += " (manual override)"
				} else {
					exeLabel += " (fallback)"
				}
			}
			fmt.Fprintf(w, "Executable:       %s\n", exeLabel)
		}
		if analysis.TargetDir != "" {
			fmt.Fprintf(w, "Target Dir:       %s\n", analysis.TargetDir)
		}
		if len(analysis.GraphicsAPIs) > 0 {
			fmt.Fprintf(w, "Graphics APIs:    %s (%s)\n", joinStringTypes(analysis.GraphicsAPIs, ",", "-"), analysis.Arch)
		}
		if renodxMatch != nil {
			label := renodxMatch.AddonName
			if renodxMatch.Generic {
				label = fmt.Sprintf("%s (generic %s fallback)", label, renodxMatch.EngineLabel())
			} else if renodxMatch.Status != "" {
				label = fmt.Sprintf("%s (%s)", label, renodxMatch.Status)
			}
			fmt.Fprintf(w, "RenoDX Match:     %s\n", label)
		} else {
			fmt.Fprintln(w, "RenoDX Match:     None")
		}
		hookStatus := "Not hooked"
		if steam.IsHooked(game.LaunchOptions) {
			hookStatus = "Hooked (" + game.LaunchOptions + ")"
		} else if strings.TrimSpace(game.LaunchOptions) != "" {
			hookStatus = "Not hooked (current: " + game.LaunchOptions + ")"
		}
		fmt.Fprintf(w, "Steam Hook:       %s\n", hookStatus)
	} else {
		fmt.Fprintf(w, "Game:             AppID %s (not installed locally)\n", appID)
	}

	if configured {
		fmt.Fprintln(w, "Config State:     Saved")
	} else {
		fmt.Fprintln(w, "Config State:     Default (unconfigured)")
	}

	switch {
	case !modState.Applied:
		fmt.Fprintln(w, "Mod State:        Not applied")
	case modState.IsDrifted():
		fmt.Fprintf(w, "Mod State:        Drifted (%s)\n", modState.Drift.Summary())
	default:
		fmt.Fprintln(w, "Mod State:        Applied")
	}

	fmt.Fprintf(w, "DLL Chain:        %s\n", plan.DLLChainSummary())
	if plan.WineDLLOverrides != "" {
		fmt.Fprintf(w, "WINEDLLOVERRIDES: %s\n", plan.WineDLLOverrides)
	} else {
		fmt.Fprintln(w, "WINEDLLOVERRIDES: None")
	}
	if len(plan.INIEdits) > 0 {
		edits := make([]string, len(plan.INIEdits))
		for i, e := range plan.INIEdits {
			edits[i] = e.File + " (" + e.Summary + ")"
		}
		fmt.Fprintf(w, "Planned INI:      %s\n", strings.Join(edits, "; "))
	}

	if keys := plan.EnvKeys(); len(keys) > 0 {
		fmt.Fprintln(w, "Environment:")
		for _, k := range keys {
			fmt.Fprintf(w, "  %s=%s\n", k, plan.Env[k])
		}
	}

	fmt.Fprintf(w, "Command Preview:  %s\n", plan.CommandPreview())

	if len(plan.Warnings) > 0 || modState.IsDrifted() {
		fmt.Fprintln(w, "Warnings:")
		for _, warn := range plan.Warnings {
			fmt.Fprintf(w, "  [%s] %s\n", strings.ToUpper(string(warn.Severity)), warn.Message)
		}
		if modState.IsDrifted() {
			if modState.Drift.TargetDirMissing {
				fmt.Fprintf(w, "  [WARN] Deployed mod target directory is missing; run 'solas restore %s' to clear stale backups.\n", appID)
			} else {
				fmt.Fprintf(w, "  [WARN] Deployed mod files drifted (%s); run 'solas apply %s' to re-apply.\n", modState.Drift.Summary(), appID)
			}
		}
	}
}
