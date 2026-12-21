package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/phergul/solas/internal/apply"
	"github.com/phergul/solas/internal/catalog"
	"github.com/phergul/solas/internal/config"
	"github.com/phergul/solas/internal/inspect"
	"github.com/phergul/solas/internal/planner"
	"github.com/phergul/solas/internal/steam"
)

// ErrGameNotFound indicates that an AppID is not installed in any scanned Steam library.
var ErrGameNotFound = errors.New("not found in Steam libraries")

// ScannedGame bundles Steam library discovery, PE inspection, catalog matching,
// saved config status, and deployed mod drift status.
type ScannedGame struct {
	Game       steam.Game           `json:"game"`
	Analysis   inspect.Analysis     `json:"analysis"`
	RenoDX     *catalog.RenoDXMatch `json:"renodx,omitempty"`
	Luma       *catalog.LumaMatch   `json:"luma,omitempty"`
	Configured bool                 `json:"configured,omitempty"`
	Applied    bool                 `json:"applied,omitempty"`
	Drift      *apply.DriftReport   `json:"drift,omitempty"`
}

// ScanOptions configures optional directory overrides for ScanLibraryWithOptions.
type ScanOptions struct {
	SteamRoot string
	BackupDir string
	ConfigDir string
}

// ScanGames discovers installed Steam games, optionally restricting to steamRoot.
func ScanGames(steamRoot string) ([]steam.Game, error) {
	if strings.TrimSpace(steamRoot) != "" {
		return steam.ScanRoot(steamRoot)
	}
	return steam.Scan()
}

// ScanLibrary scans Steam libraries, inspects installed binaries, matches RenoDX/Luma mods,
// and checks deployed mod manifests for drift using the default XDG directories.
func ScanLibrary(ctx context.Context, steamRoot string) ([]ScannedGame, error) {
	return ScanLibraryWithOptions(ctx, ScanOptions{SteamRoot: steamRoot})
}

// ScanLibraryWithBackups scans Steam libraries, inspects installed binaries, matches RenoDX/Luma mods,
// and checks deployed mod manifests for drift under backupDir (or default XDG backups when empty).
func ScanLibraryWithBackups(ctx context.Context, steamRoot, backupDir string) ([]ScannedGame, error) {
	return ScanLibraryWithOptions(ctx, ScanOptions{SteamRoot: steamRoot, BackupDir: backupDir})
}

// ScanLibraryWithOptions scans Steam libraries, inspects installed binaries, matches RenoDX/Luma mods,
// loads configured games, and checks deployed mod manifests for drift using the given overrides.
func ScanLibraryWithOptions(ctx context.Context, opts ScanOptions) ([]ScannedGame, error) {
	games, err := ScanGames(opts.SteamRoot)
	if err != nil {
		return nil, err
	}
	if len(games) == 0 {
		return nil, nil
	}

	dirs := make([]string, len(games))
	appIDs := make([]string, len(games))
	for i, g := range games {
		dirs[i] = g.InstallDir
		appIDs[i] = g.AppID
	}
	var (
		analyses       []inspect.Analysis
		catIdx         catalog.Index
		modStates      []apply.State
		configuredCfgs map[string]config.GameConfig
		wg             sync.WaitGroup
	)

	wg.Go(func() {
		analyses = inspect.AnalyzeAll(ctx, dirs)
	})

	wg.Go(func() {
		idx := LoadRenoDXCatalog(ctx)
		if !idx.HasLumaData() {
			if lumaIdx := LoadLumaCatalog(ctx); lumaIdx.HasLumaData() {
				idx = lumaIdx
			}
		}
		catIdx = idx
	})

	wg.Go(func() {
		if mgr, mgrErr := OpenBackupManager(opts.BackupDir); mgrErr == nil {
			modStates = mgr.CheckAllStatus(ctx, appIDs)
		} else {
			slog.Warn("failed to open backup manager during scan", "err", mgrErr)
		}
	})

	wg.Go(func() {
		store, storeErr := OpenConfigStore(opts.ConfigDir)
		if storeErr == nil {
			if cfgs, cfgErr := store.LoadConfigured(); cfgErr == nil {
				configuredCfgs = cfgs
			} else {
				slog.Warn("failed to scan configured games", "err", cfgErr)
			}
		}
	})

	wg.Wait()

	matcher := catIdx.NewRenoDXMatcher()
	lumaMatcher := catIdx.NewLumaMatcher()

	entries := make([]ScannedGame, len(games))
	for i := range games {
		g := games[i]
		analysis := analyses[i]
		cfg, configured := configuredCfgs[g.AppID]
		if configured && cfg.TargetExe != "" {
			analysis, _ = analysis.ResolveTarget(cfg.TargetExe)
		}
		populatePrefixRuntime(&analysis, g.PrefixPath)
		entry := ScannedGame{
			Game:       g,
			Analysis:   analysis,
			RenoDX:     matcher.MatchGame(g.AppID, g.Name, g.InstallDir, analysis),
			Luma:       lumaMatcher.MatchGame(g.AppID, g.Name, g.InstallDir, analysis),
			Configured: configured,
		}
		if i < len(modStates) && modStates[i].Applied {
			entry.Applied = true
			if modStates[i].IsDrifted() {
				entry.Drift = modStates[i].Drift
			}
		}
		entries[i] = entry
	}
	return entries, nil
}

// OpenConfigStore opens a config.Store rooted at configDir, or the default XDG config store when empty.
func OpenConfigStore(configDir string) (*config.Store, error) {
	if strings.TrimSpace(configDir) != "" {
		return config.NewStore(configDir), nil
	}
	return config.DefaultStore()
}

// FindGameByAppID locates an installed Steam game by AppID without running binary inspection.
func FindGameByAppID(steamRoot, appID string) (steam.Game, error) {
	games, err := ScanGames(steamRoot)
	if err != nil {
		return steam.Game{}, err
	}
	for i := range games {
		if games[i].AppID == appID {
			return games[i], nil
		}
	}
	return steam.Game{}, fmt.Errorf("app %s %w", appID, ErrGameNotFound)
}

// FindInstalledGame locates an installed game by AppID and runs binary inspection on its directory.
func FindInstalledGame(steamRoot, appID string) (steam.Game, inspect.Analysis, error) {
	game, err := FindGameByAppID(steamRoot, appID)
	if err != nil {
		return steam.Game{}, inspect.Analysis{}, err
	}
	analysis, aErr := inspect.Analyze(game.InstallDir)
	if aErr != nil {
		return steam.Game{}, inspect.Analysis{}, fmt.Errorf("inspect %s: %w", game.InstallDir, aErr)
	}
	populatePrefixRuntime(&analysis, game.PrefixPath)
	return game, analysis, nil
}

// LoadRenoDXCatalog loads or refreshes the RenoDX catalog index with a bounded timeout.
func LoadRenoDXCatalog(ctx context.Context) catalog.Index {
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

// LoadLumaCatalog loads or refreshes the Luma Framework catalog index with a bounded timeout.
func LoadLumaCatalog(ctx context.Context) catalog.Index {
	c, err := catalog.DefaultClient()
	if err != nil {
		slog.Warn("failed to open catalog client", "err", err)
		return catalog.Index{}
	}
	refreshCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	idx, err := c.LoadOrRefreshLuma(refreshCtx)
	if err != nil {
		slog.Warn("failed to refresh Luma catalog", "err", err)
	}
	return idx
}

// PreparedPlan holds the resolved config, target-resolved analysis, pure planner.Plan,
// and catalog matches for a game.
type PreparedPlan struct {
	Config   config.GameConfig
	Analysis inspect.Analysis
	Plan     planner.Plan
	RenoDX   *catalog.RenoDXMatch
	Luma     *catalog.LumaMatch
}

// PrepareGamePlan resolves TargetExe and catalog matches (when enabled or requested),
// applies fallback mod names onto cfg, and builds the shared planner.Plan used by CLI preview/apply and GUI apply.
func PrepareGamePlan(
	ctx context.Context,
	cfg config.GameConfig,
	game steam.Game,
	analysis inspect.Analysis,
	existingRenoDX *catalog.RenoDXMatch,
	existingLuma *catalog.LumaMatch,
	alwaysMatchCatalog bool,
) PreparedPlan {
	if cfg.TargetExe != "" {
		analysis, _ = analysis.ResolveTarget(cfg.TargetExe)
	}
	if game.PrefixPath != "" && (analysis.MSVCP140Version == "" || cfg.TargetExe != "") {
		populatePrefixRuntime(&analysis, game.PrefixPath)
	}
	var catIdx catalog.Index
	var catLoaded bool

	renodxMatch := existingRenoDX
	if renodxMatch == nil && (cfg.Mods.RenoDX || alwaysMatchCatalog) {
		catIdx = LoadRenoDXCatalog(ctx)
		catLoaded = true
		renodxMatch = catIdx.MatchGame(game.AppID, game.Name, game.InstallDir, analysis)
	}
	lumaMatch := existingLuma
	if lumaMatch == nil && (cfg.Mods.Luma || alwaysMatchCatalog) {
		if !catLoaded || !catIdx.HasLumaData() {
			catIdx = LoadLumaCatalog(ctx)
		}
		lumaMatch = catIdx.MatchLumaGame(game.AppID, game.Name, game.InstallDir, analysis)
	}
	if renodxMatch != nil {
		cfg = cfg.WithRenoDXFallback(renodxMatch.AddonName)
	}
	if lumaMatch != nil {
		cfg = cfg.WithLumaFallback(lumaMatch.AssetName)
	}
	return PreparedPlan{
		Config:   cfg,
		Analysis: analysis,
		Plan:     planner.Build(cfg, analysis),
		RenoDX:   renodxMatch,
		Luma:     lumaMatch,
	}
}

// OpenBackupManager opens a backup-only apply.Manager for status and restore operations.
func OpenBackupManager(backupDir string) (*apply.Manager, error) {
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

func populatePrefixRuntime(analysis *inspect.Analysis, prefixPath string) {
	if analysis == nil || analysis.IsNativeLinux || strings.TrimSpace(prefixPath) == "" {
		return
	}
	analysis.MSVCP140Version, analysis.OutdatedMSVCP140 = inspect.InspectPrefixVCRuntime(prefixPath, analysis.Arch)
}
