package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/phergul/solas/internal/apply"
	"github.com/phergul/solas/internal/catalog"
	"github.com/phergul/solas/internal/config"
	"github.com/phergul/solas/internal/fetch"
	"github.com/phergul/solas/internal/inspect"
	"github.com/phergul/solas/internal/planner"
	"github.com/phergul/solas/internal/steam"
	"github.com/phergul/solas/internal/ui"
)

func runApply(args []string) int {
	fs := flag.NewFlagSet("apply", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	asJSON := fs.Bool("json", false, "output apply result as JSON")
	steamRoot := fs.String("steam-root", "", "explicit Steam root directory to scan")
	configDir := fs.String("config-dir", "", "override Solas config directory")
	backupDir := fs.String("backup-dir", "", "override Solas backups directory")
	cacheDir := fs.String("cache-dir", "", "override Solas downloads cache directory")
	shadersDir := fs.String("shaders-dir", "", "override shared ReShade shaders directory")
	force := fs.Bool("force", false, "allow DLL injection even when anti-cheat is detected")

	reordered := reorderFlagsFirst(args, map[string]bool{
		"--steam-root":  true,
		"-steam-root":   true,
		"--config-dir":  true,
		"-config-dir":   true,
		"--backup-dir":  true,
		"-backup-dir":   true,
		"--cache-dir":   true,
		"-cache-dir":    true,
		"--shaders-dir": true,
		"-shaders-dir":  true,
	})
	if err := fs.Parse(reordered); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}

	if fs.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "usage: solas apply [flags] <appid>")
		return 2
	}
	appID := strings.TrimSpace(fs.Arg(0))

	store, err := openConfigStore(*configDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "solas apply: %v\n", err)
		return 1
	}

	cfg, _, err := store.Load(appID)
	if err != nil {
		fmt.Fprintf(os.Stderr, "solas apply: %v\n", err)
		return 1
	}

	game, analysis, err := findInstalledGame(*steamRoot, appID)
	if err != nil {
		fmt.Fprintf(os.Stderr, "solas apply: %v\n", err)
		return 1
	}

	var renodxMatch *catalog.RenoDXMatch
	if cfg.Mods.RenoDX {
		catIdx := loadRenoDXCatalog(context.Background())
		renodxMatch = matchRenoDXForGame(catIdx, game, analysis)
		if cfg.Mods.RenoDXAddon == "" && renodxMatch != nil {
			cfg.Mods.RenoDXAddon = renodxMatch.AddonName
		}
	}

	plan := planner.Build(cfg, analysis)
	if !*asJSON {
		for _, w := range plan.Warnings {
			fmt.Fprintf(os.Stderr, "[%s] %s\n", strings.ToUpper(string(w.Severity)), w.Message)
		}
	}

	mgr, err := openApplyManager(*backupDir, *cacheDir, *shadersDir, store, renodxMatch)
	if err != nil {
		fmt.Fprintf(os.Stderr, "solas apply: %v\n", err)
		return 1
	}

	res, err := mgr.Apply(context.Background(), apply.Request{
		AppID:          appID,
		GameName:       game.Name,
		TargetDir:      analysis.TargetDir,
		PrefixPath:     game.PrefixPath,
		Arch:           analysis.Arch,
		Analysis:       analysis,
		Plan:           plan,
		AllowAntiCheat: *force,
	})
	if err != nil {
		if errors.Is(err, apply.ErrAntiCheatBlocked) {
			fmt.Fprintf(os.Stderr, "solas apply: %v (pass --force to proceed)\n", err)
		} else {
			fmt.Fprintf(os.Stderr, "solas apply: %v\n", err)
		}
		return 1
	}

	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(res); err != nil {
			fmt.Fprintf(os.Stderr, "solas apply: encode json: %v\n", err)
			return 1
		}
		return 0
	}

	printApplyResult(os.Stdout, game.Name, res)
	return 0
}

func runRestore(args []string) int {
	fs := flag.NewFlagSet("restore", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	asJSON := fs.Bool("json", false, "output restore result as JSON")
	backupDir := fs.String("backup-dir", "", "override Solas backups directory")

	reordered := reorderFlagsFirst(args, map[string]bool{
		"--backup-dir": true,
		"-backup-dir":  true,
	})
	if err := fs.Parse(reordered); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}

	if fs.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "usage: solas restore [flags] <appid>")
		return 2
	}
	appID := strings.TrimSpace(fs.Arg(0))

	bDir := strings.TrimSpace(*backupDir)
	if bDir == "" {
		var err error
		bDir, err = apply.DefaultBackupsDir()
		if err != nil {
			fmt.Fprintf(os.Stderr, "solas restore: %v\n", err)
			return 1
		}
	}

	mgr := apply.NewManager(bDir, "", nil)
	res, err := mgr.Restore(appID)
	if err != nil {
		if errors.Is(err, apply.ErrNotApplied) {
			if *asJSON {
				enc := json.NewEncoder(os.Stdout)
				enc.SetIndent("", "  ")
				_ = enc.Encode(apply.RestoreResult{AppID: appID, Restored: false})
				return 0
			}
			fmt.Printf("No applied Solas mods found for AppID %s.\n", appID)
			return 0
		}
		fmt.Fprintf(os.Stderr, "solas restore: %v\n", err)
		return 1
	}

	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(res); err != nil {
			fmt.Fprintf(os.Stderr, "solas restore: encode json: %v\n", err)
			return 1
		}
		return 0
	}

	printRestoreResult(os.Stdout, res)
	return 0
}

func openConfigStore(configDir string) (*config.Store, error) {
	if strings.TrimSpace(configDir) != "" {
		return config.NewStore(configDir), nil
	}
	return config.DefaultStore()
}

func openApplyManager(backupDir, cacheDir, shadersDir string, store *config.Store, renodxMatch *catalog.RenoDXMatch) (*apply.Manager, error) {
	bDir := strings.TrimSpace(backupDir)
	if bDir == "" {
		var err error
		bDir, err = apply.DefaultBackupsDir()
		if err != nil {
			return nil, err
		}
	}

	sDir := strings.TrimSpace(shadersDir)
	if sDir == "" {
		var err error
		sDir, err = fetch.DefaultShadersDir()
		if err != nil {
			return nil, err
		}
	}

	var fetchClient *fetch.Client
	if strings.TrimSpace(cacheDir) != "" {
		fetchClient = fetch.NewClient(cacheDir)
	} else {
		var err error
		fetchClient, err = fetch.DefaultClient()
		if err != nil {
			return nil, err
		}
	}

	resolver := apply.NewFetchResolver(fetchClient)
	resolver.RenoDXMatch = renodxMatch
	if catClient, err := catalog.DefaultClient(); err == nil {
		resolver.Catalog = catClient
	}
	if store != nil {
		if settings, err := store.LoadSettings(); err == nil {
			resolver.ReShadeVersion = settings.ReShadeVersion
			resolver.OptiScalerVersion = settings.OptiScalerVersion
		}
	}

	return apply.NewManager(bDir, sDir, resolver), nil
}

func findInstalledGame(steamRoot, appID string) (steam.Game, inspect.Analysis, error) {
	games, err := scanGames(steamRoot)
	if err != nil {
		return steam.Game{}, inspect.Analysis{}, err
	}
	for i := range games {
		if games[i].AppID == appID {
			analysis, aErr := inspect.Analyze(games[i].InstallDir)
			if aErr != nil {
				return steam.Game{}, inspect.Analysis{}, fmt.Errorf("inspect %s: %w", games[i].InstallDir, aErr)
			}
			return games[i], analysis, nil
		}
	}
	return steam.Game{}, inspect.Analysis{}, fmt.Errorf("app %s not found in Steam libraries", appID)
}

func printApplyResult(w io.Writer, gameName string, res apply.ApplyResult) {
	if gameName != "" {
		fmt.Fprintf(w, "Game:          %s (AppID %s)\n", gameName, res.AppID)
	} else {
		fmt.Fprintf(w, "Game:          AppID %s\n", res.AppID)
	}
	fmt.Fprintf(w, "Target Dir:    %s\n", res.TargetDir)
	fmt.Fprintf(w, "Summary:       %s\n", res.Summary)
	if len(res.DeployedFiles) > 0 {
		fmt.Fprintf(w, "Deployed DLLs: %s\n", strings.Join(res.DeployedFiles, ", "))
	}
	if len(res.PatchedINIs) > 0 {
		fmt.Fprintf(w, "Patched INIs:  %s\n", strings.Join(res.PatchedINIs, ", "))
	}
	if len(res.RemovedFiles) > 0 {
		fmt.Fprintf(w, "Cleaned Files: %s\n", strings.Join(res.RemovedFiles, ", "))
	}
	if res.UserRegPath != "" {
		status := "Up to date"
		if res.UserRegUpdated {
			status = "Updated"
		}
		fmt.Fprintf(w, "Prefix Reg:    %s (%s)\n", status, res.UserRegPath)
	}
	if res.ManifestPath != "" {
		fmt.Fprintf(w, "Backup:        %s\n", res.ManifestPath)
	}
}

func printRestoreResult(w io.Writer, res apply.RestoreResult) {
	fmt.Fprintf(w, "Restored AppID %s (%s)\n", res.AppID, res.TargetDir)
	if len(res.RemovedFiles) > 0 {
		fmt.Fprintf(w, "Removed Files:  %s\n", strings.Join(res.RemovedFiles, ", "))
	}
	if len(res.RestoredFiles) > 0 {
		fmt.Fprintf(w, "Restored Files: %s\n", strings.Join(res.RestoredFiles, ", "))
	}
	if res.UserRegReverted {
		fmt.Fprintf(w, "Prefix Reg:     Reverted (%s)\n", res.UserRegPath)
	}
}

func queryModStatus(appID string) (ui.ModStatus, error) {
	bDir, err := apply.DefaultBackupsDir()
	if err != nil {
		return ui.ModStatus{}, err
	}
	mgr := apply.NewManager(bDir, "", nil)
	state, err := mgr.Status(appID)
	if err != nil {
		return ui.ModStatus{}, err
	}
	return modStatusFromState(state), nil
}

func applyGameMods(ctx context.Context, entry ui.GameEntry, cfg config.GameConfig, allowAntiCheat bool) (ui.ApplyOutcome, error) {
	mgr, err := apply.DefaultManager()
	if err != nil {
		return ui.ApplyOutcome{}, err
	}
	renodxMatch := entry.RenoDX
	if cfg.Mods.RenoDX {
		if renodxMatch == nil {
			catIdx := loadRenoDXCatalog(ctx)
			renodxMatch = matchRenoDXForGame(catIdx, entry.Game, entry.Analysis)
		}
		if cfg.Mods.RenoDXAddon == "" && renodxMatch != nil {
			cfg.Mods.RenoDXAddon = renodxMatch.AddonName
		}
		if fr, ok := mgr.Resolver.(*apply.FetchResolver); ok {
			fr.RenoDXMatch = renodxMatch
		}
	}
	plan := planner.Build(cfg, entry.Analysis)
	res, err := mgr.Apply(ctx, apply.Request{
		AppID:          entry.Game.AppID,
		GameName:       entry.Game.Name,
		TargetDir:      entry.Analysis.TargetDir,
		PrefixPath:     entry.Game.PrefixPath,
		Arch:           entry.Analysis.Arch,
		Analysis:       entry.Analysis,
		Plan:           plan,
		AllowAntiCheat: allowAntiCheat,
	})
	if err != nil {
		return ui.ApplyOutcome{}, err
	}

	state, _ := mgr.Status(entry.Game.AppID)
	msg := fmt.Sprintf("Applied mods to %s", entry.Game.Name)
	switch {
	case res.Restored:
		msg = fmt.Sprintf("Removed mods and restored %s", entry.Game.Name)
	case !res.Changed && res.ManifestPath == "":
		msg = "No file mods enabled to apply"
	case !res.Changed:
		msg = fmt.Sprintf("Mod files already up to date for %s", entry.Game.Name)
	}
	return ui.ApplyOutcome{
		Status:  modStatusFromState(state),
		Message: msg,
	}, nil
}

func restoreGameMods(_ context.Context, entry ui.GameEntry) (ui.ApplyOutcome, error) {
	bDir, err := apply.DefaultBackupsDir()
	if err != nil {
		return ui.ApplyOutcome{}, err
	}
	mgr := apply.NewManager(bDir, "", nil)
	_, err = mgr.Restore(entry.Game.AppID)
	if err != nil {
		if errors.Is(err, apply.ErrNotApplied) {
			return ui.ApplyOutcome{
				Status:  ui.ModStatus{Applied: false},
				Message: "No applied mods found to restore",
			}, nil
		}
		return ui.ApplyOutcome{}, err
	}
	return ui.ApplyOutcome{
		Status:  ui.ModStatus{Applied: false},
		Message: fmt.Sprintf("Restored original files for %s", entry.Game.Name),
	}, nil
}

func modStatusFromState(state apply.State) ui.ModStatus {
	if !state.Applied || state.Manifest == nil {
		return ui.ModStatus{Applied: false}
	}
	files := make([]string, len(state.Manifest.Files))
	for i, f := range state.Manifest.Files {
		files[i] = f.RelPath
	}
	sig := state.Manifest.ApplySignature
	if sig == "" {
		sig = state.Manifest.PlanSummary
	}
	return ui.ModStatus{
		Applied:   true,
		Summary:   state.Manifest.PlanSummary,
		Signature: sig,
		Files:     files,
	}
}
