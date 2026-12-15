package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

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
	if g, a, findErr := findInstalledGame(*steamRoot, appID); findErr == nil {
		foundGame = &g
		analysis = a
	} else if !errors.Is(findErr, errGameNotFound) {
		fmt.Fprintf(os.Stderr, "solas preview: warning: failed to inspect installed game %s: %v\n", appID, findErr)
	}

	if foundGame == nil && !configured {
		fmt.Fprintf(os.Stderr, "solas preview: app %s not found in Steam libraries and has no saved config\n", appID)
		return 1
	}

	if foundGame != nil {
		catIdx := loadRenoDXCatalog(ctx)
		renodxMatch = catIdx.MatchGame(foundGame.AppID, foundGame.Name, foundGame.InstallDir, analysis)
		if renodxMatch != nil {
			cfg = cfg.WithRenoDXFallback(renodxMatch.AddonName)
		}
	}

	plan := planner.Build(cfg, analysis)

	if *asJSON {
		out := previewOutput{
			AppID:      appID,
			Game:       foundGame,
			RenoDX:     renodxMatch,
			Configured: configured,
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

	printPreview(os.Stdout, appID, foundGame, analysis, renodxMatch, configured, plan)
	return 0
}

func printPreview(w io.Writer, appID string, game *steam.Game, analysis inspect.Analysis, renodxMatch *catalog.RenoDXMatch, configured bool, plan planner.Plan) {
	if game != nil {
		fmt.Fprintf(w, "Game:             %s (AppID %s)\n", game.Name, appID)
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

	if len(plan.Warnings) > 0 {
		fmt.Fprintln(w, "Warnings:")
		for _, warn := range plan.Warnings {
			fmt.Fprintf(w, "  [%s] %s\n", strings.ToUpper(string(warn.Severity)), warn.Message)
		}
	}
}
