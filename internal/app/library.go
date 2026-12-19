package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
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

// ScannedGame bundles Steam library discovery, PE inspection, and RenoDX catalog matching.
type ScannedGame struct {
	Game     steam.Game           `json:"game"`
	Analysis inspect.Analysis     `json:"analysis"`
	RenoDX   *catalog.RenoDXMatch `json:"renodx,omitempty"`
}

// ScanGames discovers installed Steam games, optionally restricting to steamRoot.
func ScanGames(steamRoot string) ([]steam.Game, error) {
	if strings.TrimSpace(steamRoot) != "" {
		return steam.ScanRoot(steamRoot)
	}
	return steam.Scan()
}

// ScanLibrary scans Steam libraries, inspects installed binaries, and matches RenoDX addons.
func ScanLibrary(ctx context.Context, steamRoot string) ([]ScannedGame, error) {
	games, err := ScanGames(steamRoot)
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
	catIdx := LoadRenoDXCatalog(ctx)
	matcher := catIdx.NewRenoDXMatcher()

	entries := make([]ScannedGame, len(games))
	for i := range games {
		g := games[i]
		entries[i] = ScannedGame{
			Game:     g,
			Analysis: analyses[i],
			RenoDX:   matcher.MatchGame(g.AppID, g.Name, g.InstallDir, analyses[i]),
		}
	}
	return entries, nil
}

// FindInstalledGame locates an installed game by AppID and runs binary inspection on its directory.
func FindInstalledGame(steamRoot, appID string) (steam.Game, inspect.Analysis, error) {
	games, err := ScanGames(steamRoot)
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
	return steam.Game{}, inspect.Analysis{}, fmt.Errorf("app %s %w", appID, ErrGameNotFound)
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

// PrepareGamePlan resolves the RenoDX match (when enabled or requested), applies any fallback
// addon name onto cfg, and builds the shared planner.Plan used by CLI preview/apply and GUI apply.
func PrepareGamePlan(
	ctx context.Context,
	cfg config.GameConfig,
	game steam.Game,
	analysis inspect.Analysis,
	existingMatch *catalog.RenoDXMatch,
	alwaysMatchRenoDX bool,
) (config.GameConfig, planner.Plan, *catalog.RenoDXMatch) {
	renodxMatch := existingMatch
	if renodxMatch == nil && (cfg.Mods.RenoDX || alwaysMatchRenoDX) {
		catIdx := LoadRenoDXCatalog(ctx)
		renodxMatch = catIdx.MatchGame(game.AppID, game.Name, game.InstallDir, analysis)
	}
	if renodxMatch != nil {
		cfg = cfg.WithRenoDXFallback(renodxMatch.AddonName)
	}
	return cfg, planner.Build(cfg, analysis), renodxMatch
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
