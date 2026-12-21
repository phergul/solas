package ui

import (
	"context"
	"fmt"

	"github.com/phergul/solas/internal/catalog"
	"github.com/phergul/solas/internal/config"
	"github.com/phergul/solas/internal/fetch"
	"github.com/phergul/solas/internal/inspect"
	"github.com/phergul/solas/internal/steam"
)

// GameEntry pairs read-only Steam discovery metadata with binary inspection, catalog matches,
// saved config state, and deployed mod status.
type GameEntry struct {
	Game         steam.Game
	Analysis     inspect.Analysis
	RenoDX       *catalog.RenoDXMatch
	Luma         *catalog.LumaMatch
	Configured   bool
	Applied      bool
	Drifted      bool
	DriftSummary string
}

// ScanFunc loads read-only Steam games and binary analyses for the UI to present.
type ScanFunc func(ctx context.Context) ([]GameEntry, error)

// ModStatus summarizes the persisted deployment state for a game.
type ModStatus struct {
	Applied          bool
	TargetDir        string
	Summary          string
	Signature        string
	Files            []string
	Drifted          bool
	DriftSummary     string
	TargetDirMissing bool
}

// ApplyOutcome reports the result of an ApplyMods or RestoreMods action.
type ApplyOutcome struct {
	Status            ModStatus
	Message           string
	RefreshedAnalysis *inspect.Analysis
	UpdatedConfig     *config.GameConfig
}

// Actions injects domain operations so internal/ui remains presentation-only.
type Actions struct {
	Scan                 ScanFunc
	LoadConfig           func(appID string) (config.GameConfig, bool, error)
	SaveConfig           func(cfg config.GameConfig) error
	ResetConfig          func(appID string) error
	PlayGame             func(appID string) error
	HookCommand          func() string
	AutoHook             func(entry GameEntry) (steam.HookResult, error)
	AutoUnhook           func(entry GameEntry) (steam.HookResult, error)
	ModStatus            func(appID string) (ModStatus, error)
	ApplyMods            func(ctx context.Context, entry GameEntry, cfg config.GameConfig, allowAntiCheat bool) (ApplyOutcome, error)
	RestoreMods          func(ctx context.Context, entry GameEntry) (ApplyOutcome, error)
	LoadPreferences      func() (config.Preferences, error)
	SavePreferences      func(config.Preferences) error
	LoadCatalog          func() (catalog.Index, error)
	RefreshCatalog       func(ctx context.Context) (catalog.Index, error)
	InspectCache         func() (fetch.CacheSummary, error)
	DeleteCacheFile      func(name string) error
	ClearCache           func() (int, error)
	ShadersDir           func() string
	OpenShadersDir       func() error
	ListInstalledShaders func() ([]fetch.InstalledShaderPack, error)
	InstallShaderPack    func(ctx context.Context, pack catalog.ShaderPack, allPacks []catalog.ShaderPack) ([]fetch.ShaderInstallResult, error)
	RemoveShaderPack     func(packID string) (int, error)
	UpdateShaderPacks    func(ctx context.Context, allPacks []catalog.ShaderPack) (fetch.ShaderUpdateSummary, error)
	OpenPath             func(path string) error
	LogPath              string
}

type scanResultMsg struct {
	entries []GameEntry
	catalog catalog.Index
	err     error
	manual  bool
}

func (a *App) startScan(manual bool) {
	if a.actions.Scan == nil {
		if a.sidebar != nil {
			a.sidebar.SetEntries(nil, nil)
		}
		if a.detail != nil {
			a.detail.ShowEmpty("No Scanner Configured", "Unable to scan Steam libraries.", false)
		}
		return
	}

	gen := a.scanSlot.nextGen()
	baseCtx := a.appCtx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	ctx, cancel := context.WithCancel(baseCtx)
	a.scanCancelMu.Lock()
	if a.scanCancel != nil {
		a.scanCancel()
	}
	a.scanCancel = cancel
	a.scanCancelMu.Unlock()

	if a.sidebar != nil {
		a.sidebar.SetLoading(true)
	}

	go func() {
		entries, err := a.actions.Scan(ctx)
		if ctx.Err() != nil {
			return
		}
		var loadedCatalog catalog.Index
		if a.actions.LoadCatalog != nil {
			if idx, cErr := a.actions.LoadCatalog(); cErr == nil && (idx.HasRenoDXData() || idx.HasLumaData()) {
				loadedCatalog = idx
			}
		}
		if ctx.Err() != nil {
			return
		}

		a.scanSlot.deliver(gen, scanResultMsg{
			entries: entries,
			catalog: loadedCatalog,
			err:     err,
			manual:  manual,
		})
	}()
}

func (a *App) applyPendingScan(msg scanResultMsg) {
	var prevIDs map[string]struct{}
	if msg.manual && msg.err == nil && a.sidebar != nil {
		prevIDs = make(map[string]struct{}, len(a.sidebar.allEntries))
		for _, e := range a.sidebar.allEntries {
			prevIDs[e.Game.AppID] = struct{}{}
		}
	}

	if msg.catalog.HasRenoDXData() || msg.catalog.HasLumaData() {
		a.catalogSet = true
		if a.detail != nil {
			a.detail.SetCatalog(msg.catalog)
		}
	}
	if a.detail != nil {
		a.detail.ClearCaches()
	}

	if a.sidebar != nil {
		a.sidebar.SetEntries(msg.entries, msg.err)
	}
	if a.detail != nil {
		if msg.err != nil {
			a.detail.ShowEmpty("Scan Failed", msg.err.Error(), true)
		} else if len(msg.entries) == 0 {
			a.detail.ShowEmpty("No Steam Games Found", "Install a Steam game or verify your Steam library path, then click Rescan Library.", true)
		}
	}

	if msg.manual && msg.err == nil {
		a.showToast(formatManualRescanToast(prevIDs, msg.entries))
	}
}

func formatManualRescanToast(prevIDs map[string]struct{}, next []GameEntry) string {
	nextIDs := make(map[string]struct{}, len(next))
	added := 0
	for _, e := range next {
		nextIDs[e.Game.AppID] = struct{}{}
		if _, existed := prevIDs[e.Game.AppID]; !existed {
			added++
		}
	}
	removed := 0
	for id := range prevIDs {
		if _, stillThere := nextIDs[id]; !stillThere {
			removed++
		}
	}
	if added == 0 && removed == 0 {
		if len(next) == 1 {
			return "Library up to date (1 game)"
		}
		return fmt.Sprintf("Library up to date (%d games)", len(next))
	}
	switch {
	case added > 0 && removed > 0:
		return fmt.Sprintf("Library updated: %d added, %d removed", added, removed)
	case added > 0:
		return fmt.Sprintf("Library updated: %d added (%d total)", added, len(next))
	default:
		return fmt.Sprintf("Library updated: %d removed (%d total)", removed, len(next))
	}
}
