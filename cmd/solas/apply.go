package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"

	"github.com/phergul/solas/internal/apply"
	"github.com/phergul/solas/internal/catalog"
	"github.com/phergul/solas/internal/config"
	"github.com/phergul/solas/internal/fetch"
	"github.com/phergul/solas/internal/inspect"
	"github.com/phergul/solas/internal/planner"
	"github.com/phergul/solas/internal/steam"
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

	reordered := reorderFlagsFirst(args, fs)
	if err := fs.Parse(reordered); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}

	if fs.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "usage: solas apply [flags] <appid>")
		return 2
	}
	appID := strings.TrimSpace(fs.Arg(0))

	_, cleanupLog, _ := config.InitLogging(config.LogOptions{MirrorStderr: false})
	defer cleanupLog()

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

	ctx, stop := cliContext()
	defer stop()

	savedCfg := cfg
	var renodxMatch *catalog.RenoDXMatch
	if cfg.Mods.RenoDX {
		catIdx := loadRenoDXCatalog(ctx)
		renodxMatch = catIdx.MatchGame(game.AppID, game.Name, game.InstallDir, analysis)
		if renodxMatch != nil {
			cfg = cfg.WithRenoDXFallback(renodxMatch.AddonName)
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

	res, err := mgr.Apply(ctx, apply.Request{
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
		slog.Error("CLI apply failed", "app_id", appID, "game", game.Name, "err", err)
		if errors.Is(err, apply.ErrAntiCheatBlocked) {
			fmt.Fprintf(os.Stderr, "solas apply: %v (pass --force to proceed)\n", err)
		} else {
			fmt.Fprintf(os.Stderr, "solas apply: %v\n", err)
		}
		return 1
	}

	// Persist detected non-default proxy DLL (e.g. d3d9.dll / opengl32.dll) so `solas run`
	// emits matching WINEDLLOVERRIDES without re-scanning the game directory at launch time.
	persistedProxy, persistedAuto := planner.ResolvePersistedProxyState(savedCfg, savedCfg.Mods, analysis)
	if persistedProxy != savedCfg.Mods.ProxyDLL || persistedAuto != savedCfg.Mods.ProxyDLLAuto {
		savedCfg.Mods.ProxyDLL = persistedProxy
		savedCfg.Mods.ProxyDLLAuto = persistedAuto
		if saveErr := store.Save(savedCfg); saveErr != nil {
			slog.Warn("failed to persist detected proxy DLL", "app_id", appID, "proxy_dll", persistedProxy, "err", saveErr)
		}
	}

	if *asJSON {
		if err := writeJSON(os.Stdout, res); err != nil {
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

	reordered := reorderFlagsFirst(args, fs)
	if err := fs.Parse(reordered); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}

	if fs.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "usage: solas restore [flags] <appid>")
		return 2
	}
	appID := strings.TrimSpace(fs.Arg(0))

	_, cleanupLog, _ := config.InitLogging(config.LogOptions{MirrorStderr: false})
	defer cleanupLog()

	mgr, err := openBackupManager(*backupDir)
	if err != nil {
		slog.Error("CLI restore failed", "app_id", appID, "err", err)
		fmt.Fprintf(os.Stderr, "solas restore: %v\n", err)
		return 1
	}

	res, err := mgr.Restore(appID)
	if err != nil {
		if errors.Is(err, apply.ErrNotApplied) {
			if *asJSON {
				if encErr := writeJSON(os.Stdout, apply.RestoreResult{AppID: appID, Restored: false}); encErr != nil {
					fmt.Fprintf(os.Stderr, "solas restore: encode json: %v\n", encErr)
					return 1
				}
				return 0
			}
			fmt.Printf("No applied Solas mods found for AppID %s.\n", appID)
			return 0
		}
		slog.Error("CLI restore failed", "app_id", appID, "err", err)
		fmt.Fprintf(os.Stderr, "solas restore: %v\n", err)
		return 1
	}

	if *asJSON {
		if err := writeJSON(os.Stdout, res); err != nil {
			fmt.Fprintf(os.Stderr, "solas restore: encode json: %v\n", err)
			return 1
		}
		return 0
	}

	printRestoreResult(os.Stdout, res)
	return 0
}

func openBackupManager(backupDir string) (*apply.Manager, error) {
	bDir := strings.TrimSpace(backupDir)
	if bDir == "" {
		var err error
		bDir, err = apply.DefaultBackupsDir()
		if err != nil {
			return nil, err
		}
	}
	return apply.NewManager(bDir, "", nil), nil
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
	} else {
		slog.Warn("failed to initialize catalog client for apply", "err", err)
	}
	if store != nil {
		if prefs, err := store.LoadPreferences(); err == nil {
			resolver.ReShadeVersion = prefs.ReShadeVersion
			resolver.OptiScalerVersion = prefs.OptiScalerVersion
		} else {
			slog.Warn("failed to load preferences for apply", "err", err)
		}
	}

	return apply.NewManager(bDir, sDir, resolver), nil
}

var errGameNotFound = errors.New("not found in Steam libraries")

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
	return steam.Game{}, inspect.Analysis{}, fmt.Errorf("app %s %w", appID, errGameNotFound)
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
