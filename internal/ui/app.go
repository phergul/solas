package ui

import (
	"context"
	_ "embed"
	"fmt"
	"os"
	"sync"

	"codeberg.org/puregotk/puregotk/v4/adw"
	"codeberg.org/puregotk/puregotk/v4/gdk"
	"codeberg.org/puregotk/puregotk/v4/gio"
	"codeberg.org/puregotk/puregotk/v4/glib"
	"codeberg.org/puregotk/puregotk/v4/gtk"
	"github.com/phergul/solas/internal/catalog"
	"github.com/phergul/solas/internal/config"
	"github.com/phergul/solas/internal/fetch"
	"github.com/phergul/solas/internal/host"
	"github.com/phergul/solas/internal/inspect"
	"github.com/phergul/solas/internal/steam"
)

// AppID is the reverse-DNS application identifier for Solas.
const AppID = "io.github.phergul.Solas"

//go:embed blueprint/window.ui
var windowUI string

//go:embed style.css
var styleCSS string

// GameEntry pairs read-only Steam discovery metadata with binary inspection and catalog matches.
type GameEntry struct {
	Game     steam.Game
	Analysis inspect.Analysis
	RenoDX   *catalog.RenoDXMatch
}

// ScanFunc loads read-only Steam games and binary analyses for the UI to present.
type ScanFunc func(ctx context.Context) ([]GameEntry, error)

// ModStatus summarizes the persisted deployment state for a game.
type ModStatus struct {
	Applied   bool
	Summary   string
	Signature string
	Files     []string
}

// ApplyOutcome reports the result of an ApplyMods or RestoreMods action.
type ApplyOutcome struct {
	Status  ModStatus
	Message string
}

// Actions injects domain operations so internal/ui remains presentation-only.
type Actions struct {
	Scan        ScanFunc
	LoadConfig  func(appID string) (config.GameConfig, bool, error)
	SaveConfig  func(cfg config.GameConfig) error
	ResetConfig func(appID string) error
	PlayGame    func(appID string) error
	HookCommand func() string
	AutoHook    func(entry GameEntry) (steam.HookResult, error)
	ModStatus   func(appID string) (ModStatus, error)
	ApplyMods      func(ctx context.Context, entry GameEntry, cfg config.GameConfig, allowAntiCheat bool) (ApplyOutcome, error)
	RestoreMods    func(ctx context.Context, entry GameEntry) (ApplyOutcome, error)
	Reanalyze      func(installDir string) (inspect.Analysis, error)
	LoadSettings   func() (config.AppSettings, error)
	SaveSettings   func(config.AppSettings) error
	LoadCatalog    func() (catalog.Index, error)
	RefreshCatalog func(ctx context.Context) (catalog.Index, error)
	InspectCache   func() (fetch.CacheSummary, error)
	ClearCache     func() (int, error)
	OpenPath       func(path string) error
}

type scanResultMsg struct {
	gen     uint64
	entries []GameEntry
	catalog catalog.Index
	err     error
}

// App owns the GTK4 / Libadwaita application shell and retains signal handler closures.
type App struct {
	adwApp       *adw.Application
	window       *adw.ApplicationWindow
	toastOverlay *adw.ToastOverlay
	splitView    *adw.NavigationSplitView
	cssProvider  *gtk.CssProvider
	hostInfo     host.Info
	actions      Actions
	smokeExit    bool

	sidebar    *Sidebar
	detail     *Detail
	settings   *SettingsDialog
	catalogIdx catalog.Index

	scanMu      sync.Mutex
	scanGen     uint64
	scanCancel  context.CancelFunc
	pendingScan *scanResultMsg

	appCtx    context.Context
	appCancel context.CancelFunc

	// Retain GTK/GLib callback closures and GActions on the struct so Go's GC cannot collect active handlers.
	prefsAction       *gio.SimpleAction
	focusSearchAction *gio.SimpleAction
	rescanAction      *gio.SimpleAction
	quitAction        *gio.SimpleAction
	onPreferences     func(gio.SimpleAction, uintptr)
	onFocusSearch     func(gio.SimpleAction, uintptr)
	onRescanAction    func(gio.SimpleAction, uintptr)
	onQuitAction      func(gio.SimpleAction, uintptr)
	onActivate        func(gio.Application)
	onShutdown        func(gio.Application)
	onSmokeExit       glib.SourceFunc
	onScanApplied     glib.SourceFunc
}

// Run initializes and runs the Solas GTK4/Libadwaita GUI.
func Run(info host.Info, actions Actions) int {
	smokeExit := os.Getenv("SOLAS_SMOKE_EXIT") == "1"

	flags := gio.GApplicationFlagsNoneValue
	if smokeExit {
		flags = gio.GApplicationNonUniqueValue
	}

	appCtx, appCancel := context.WithCancel(context.Background())
	defer appCancel()

	app := &App{
		adwApp:    adw.NewApplication(AppID, flags),
		hostInfo:  info,
		actions:   actions,
		smokeExit: smokeExit,
		appCtx:    appCtx,
		appCancel: appCancel,
	}

	app.onActivate = func(_ gio.Application) {
		app.activate()
	}
	app.adwApp.ConnectActivate(&app.onActivate)

	app.onShutdown = func(_ gio.Application) {
		app.shutdown()
	}
	app.adwApp.ConnectShutdown(&app.onShutdown)

	return int(app.adwApp.Run(0, nil))
}

func (a *App) shutdown() {
	a.scanMu.Lock()
	if a.scanCancel != nil {
		a.scanCancel()
		a.scanCancel = nil
	}
	a.scanGen++
	a.pendingScan = nil
	a.scanMu.Unlock()

	if a.appCancel != nil {
		a.appCancel()
	}
}

func (a *App) activate() {
	if a.window != nil {
		a.window.Present()
		return
	}

	a.loadCSS()

	builder := gtk.NewBuilder()
	if _, err := builder.AddFromString(windowUI, len(windowUI)); err != nil {
		fmt.Fprintf(os.Stderr, "solas: failed to load UI blueprint: %v\n", err)
		a.adwApp.Quit()
		return
	}

	winObj := builder.GetObject("main_window")
	if winObj == nil {
		fmt.Fprintln(os.Stderr, "solas: missing main_window object in UI blueprint")
		a.adwApp.Quit()
		return
	}

	a.window = adw.ApplicationWindowNewFromInternalPtr(winObj.GoPointer())
	if toastObj := builder.GetObject("toast_overlay"); toastObj != nil {
		a.toastOverlay = adw.ToastOverlayNewFromInternalPtr(toastObj.GoPointer())
	}
	if splitObj := builder.GetObject("split_view"); splitObj != nil {
		a.splitView = adw.NavigationSplitViewNewFromInternalPtr(splitObj.GoPointer())
	}

	detailActions := a.actions
	if a.smokeExit {
		// Smoke mode must not read or mutate user config/Steam files.
		detailActions = smokeActions()
	}

	a.detail = newDetail(builder, a.window, a.appCtx, a.hostInfo, detailActions, a.showToast, a.handleEntryUpdated, a.handleAnalysisUpdated)
	a.sidebar = newSidebar(builder, a.appCtx, a.handleGameSelected, a.startScan)
	a.settings = newSettingsDialog(builder, a.window, a.appCtx, detailActions, a.showToast, a.handleCatalogUpdated)

	if detailActions.LoadCatalog != nil {
		if idx, err := detailActions.LoadCatalog(); err == nil {
			a.catalogIdx = idx
			if a.detail != nil {
				a.detail.SetCatalog(idx)
			}
		}
	}

	a.prefsAction = gio.NewSimpleAction("preferences", nil)
	a.onPreferences = func(_ gio.SimpleAction, _ uintptr) {
		if a.settings != nil {
			a.settings.Present()
		}
	}
	a.prefsAction.ConnectActivate(&a.onPreferences)
	a.adwApp.AddAction(a.prefsAction)
	a.adwApp.SetAccelsForAction("app.preferences", []string{"<Primary>comma"})

	a.focusSearchAction = gio.NewSimpleAction("focus-search", nil)
	a.onFocusSearch = func(_ gio.SimpleAction, _ uintptr) {
		if a.splitView != nil {
			a.splitView.SetShowContent(false)
		}
		if a.sidebar != nil {
			a.sidebar.FocusSearch()
		}
	}
	a.focusSearchAction.ConnectActivate(&a.onFocusSearch)
	a.adwApp.AddAction(a.focusSearchAction)
	a.adwApp.SetAccelsForAction("app.focus-search", []string{"<Primary>f"})

	a.rescanAction = gio.NewSimpleAction("rescan", nil)
	a.onRescanAction = func(_ gio.SimpleAction, _ uintptr) {
		if !a.smokeExit {
			a.startScan()
		}
	}
	a.rescanAction.ConnectActivate(&a.onRescanAction)
	a.adwApp.AddAction(a.rescanAction)
	a.adwApp.SetAccelsForAction("app.rescan", []string{"<Primary>r", "F5"})

	a.quitAction = gio.NewSimpleAction("quit", nil)
	a.onQuitAction = func(_ gio.SimpleAction, _ uintptr) {
		a.adwApp.Quit()
	}
	a.quitAction.ConnectActivate(&a.onQuitAction)
	a.adwApp.AddAction(a.quitAction)
	a.adwApp.SetAccelsForAction("app.quit", []string{"<Primary>q"})

	a.onScanApplied = func(_ uintptr) bool {
		a.applyPendingScan()
		return glib.SOURCE_REMOVE
	}

	a.adwApp.AddWindow(&a.window.Window)
	a.window.Present()

	if a.smokeExit {
		entry := syntheticSmokeEntry()
		if a.sidebar != nil {
			a.sidebar.SetEntries([]GameEntry{entry}, nil)
		}
		if a.detail != nil {
			a.detail.ShowGame(entry)
		}
		a.onSmokeExit = func(_ uintptr) bool {
			a.adwApp.Quit()
			return glib.SOURCE_REMOVE
		}
		glib.IdleAdd(&a.onSmokeExit, 0)
		return
	}

	a.startScan()
}

func (a *App) showToast(message string) {
	if a.toastOverlay == nil || message == "" {
		return
	}
	toast := adw.NewToast(message)
	a.toastOverlay.AddToast(toast)
}

func (a *App) handleEntryUpdated(updated GameEntry) {
	if a.sidebar != nil {
		a.sidebar.UpdateEntry(updated)
	}
}

func (a *App) handleAnalysisUpdated(appID string, analysis inspect.Analysis) {
	if a.sidebar != nil {
		a.sidebar.UpdateAnalysis(appID, analysis)
	}
}

func (a *App) handleCatalogUpdated(idx catalog.Index) {
	if !idx.HasRenoDXData() {
		return
	}
	a.catalogIdx = idx
	if a.detail != nil {
		a.detail.SetCatalog(idx)
	}
	if a.sidebar != nil {
		a.sidebar.UpdateRenoDXMatches(idx)
	}
	if a.detail != nil && a.detail.hasCurrent {
		cur := a.detail.current
		a.detail.UpdateRenoDX(matchRenoDXEntry(idx, cur))
	}
}

func matchRenoDXEntry(idx catalog.Index, entry GameEntry) *catalog.RenoDXMatch {
	if entry.Analysis.IsNativeLinux || !idx.HasRenoDXData() {
		return nil
	}
	return matchRenoDXEntryWithMatcher(idx.NewRenoDXMatcher(), entry)
}

func matchRenoDXEntryWithMatcher(matcher *catalog.RenoDXMatcher, entry GameEntry) *catalog.RenoDXMatch {
	if entry.Analysis.IsNativeLinux || !matcher.HasData() {
		return nil
	}
	primaryExe := entry.Analysis.PrimaryExe
	if primaryExe == "" {
		primaryExe = entry.Analysis.PrimaryRelExe
	}
	m, ok := matcher.Match(catalog.MatchQuery{
		AppID:      entry.Game.AppID,
		GameName:   entry.Game.Name,
		InstallDir: entry.Game.InstallDir,
		PrimaryExe: primaryExe,
		Arch:       entry.Analysis.Arch,
		Engine:     entry.Analysis.Engine,
	})
	if !ok {
		return nil
	}
	return &m
}

func (a *App) handleGameSelected(entry GameEntry) {
	if a.detail != nil {
		a.detail.ShowGame(entry)
	}
	if a.splitView != nil {
		a.splitView.SetShowContent(true)
	}
}

func (a *App) startScan() {
	if a.actions.Scan == nil {
		if a.sidebar != nil {
			a.sidebar.SetEntries(nil, nil)
		}
		if a.detail != nil {
			a.detail.ShowEmpty("No Scanner Configured", "Unable to scan Steam libraries.")
		}
		return
	}

	a.scanMu.Lock()
	if a.scanCancel != nil {
		a.scanCancel()
	}
	a.scanGen++
	gen := a.scanGen
	baseCtx := a.appCtx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	ctx, cancel := context.WithCancel(baseCtx)
	a.scanCancel = cancel
	a.scanMu.Unlock()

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
			if idx, cErr := a.actions.LoadCatalog(); cErr == nil && idx.HasRenoDXData() {
				loadedCatalog = idx
			}
		}
		if ctx.Err() != nil {
			return
		}

		a.scanMu.Lock()
		if gen != a.scanGen {
			a.scanMu.Unlock()
			return
		}
		a.pendingScan = &scanResultMsg{
			gen:     gen,
			entries: entries,
			catalog: loadedCatalog,
			err:     err,
		}
		a.scanMu.Unlock()

		glib.IdleAdd(&a.onScanApplied, 0)
	}()
}

func (a *App) applyPendingScan() {
	a.scanMu.Lock()
	msg := a.pendingScan
	a.pendingScan = nil
	currentGen := a.scanGen
	a.scanMu.Unlock()

	if msg == nil || msg.gen != currentGen {
		return
	}

	if msg.catalog.HasRenoDXData() {
		a.catalogIdx = msg.catalog
		if a.detail != nil {
			a.detail.SetCatalog(msg.catalog)
		}
	}

	if a.sidebar != nil {
		a.sidebar.SetEntries(msg.entries, msg.err)
	}
	if a.detail != nil {
		if msg.err != nil {
			a.detail.ShowEmpty("Scan Failed", msg.err.Error())
		} else if len(msg.entries) == 0 {
			a.detail.ShowEmpty("No Steam Games Found", "Install a Steam game or verify your Steam library path, then click Rescan.")
		}
	}
}

func (a *App) loadCSS() {
	display := gdk.DisplayGetDefault()
	if display == nil {
		return
	}
	a.cssProvider = gtk.NewCssProvider()
	a.cssProvider.LoadFromString(styleCSS)
	gtk.StyleContextAddProviderForDisplay(
		display,
		a.cssProvider,
		uint32(gtk.STYLE_PROVIDER_PRIORITY_APPLICATION),
	)
}

func syntheticSmokeEntry() GameEntry {
	return GameEntry{
		Game: steam.Game{
			AppID:         "1091500",
			Name:          "Cyberpunk 2077 (Smoke)",
			InstallDir:    "/tmp/solas-smoke/Cyberpunk 2077",
			PrefixPath:    "/tmp/solas-smoke/compatdata/1091500/pfx",
			ProtonVersion: "9.0-4",
			LaunchOptions: "solas run -- %command%",
		},
		Analysis: inspect.Analysis{
			InstallDir:    "/tmp/solas-smoke/Cyberpunk 2077",
			PrimaryExe:    "/tmp/solas-smoke/Cyberpunk 2077/bin/x64/Cyberpunk2077.exe",
			PrimaryRelExe: "bin/x64/Cyberpunk2077.exe",
			TargetDir:     "/tmp/solas-smoke/Cyberpunk 2077/bin/x64",
			Arch:          inspect.ArchX64,
			GraphicsAPIs:  []inspect.GraphicsAPI{inspect.APIDX12},
			Engine:        inspect.EngineRED,
			Upscalers:     []inspect.Upscaler{inspect.UpscalerDLSS, inspect.UpscalerFSR31},
			AntiCheat:     []inspect.AntiCheat{inspect.AntiCheatEAC},
		},
		RenoDX: &catalog.RenoDXMatch{
			GameName:  "Cyberpunk 2077",
			AddonName: "renodx-cp2077.addon64",
			Arch:      string(inspect.ArchX64),
			Status:    "Working",
			MatchKind: "exact",
		},
	}
}

func smokeActions() Actions {
	return Actions{
		LoadConfig: func(appID string) (config.GameConfig, bool, error) {
			cfg := config.DefaultGameConfig(appID)
			cfg.HDRMode = config.HDRWayland
			cfg.NTSync = true
			cfg.Mods.OptiScaler = true
			cfg.Mods.RenoDX = true
			return cfg, true, nil
		},
		SaveConfig:  func(config.GameConfig) error { return nil },
		ResetConfig: func(string) error { return nil },
		PlayGame:    func(string) error { return nil },
		HookCommand: func() string { return "solas run -- %command%" },
		AutoHook: func(entry GameEntry) (steam.HookResult, error) {
			return steam.HookResult{Changed: false, NewOptions: "solas run -- %command%"}, nil
		},
		ModStatus: func(string) (ModStatus, error) {
			return ModStatus{Applied: false}, nil
		},
		ApplyMods: func(context.Context, GameEntry, config.GameConfig, bool) (ApplyOutcome, error) {
			return ApplyOutcome{Status: ModStatus{Applied: false}, Message: "Smoke mode"}, nil
		},
		RestoreMods: func(context.Context, GameEntry) (ApplyOutcome, error) {
			return ApplyOutcome{Status: ModStatus{Applied: false}, Message: "Smoke mode"}, nil
		},
		LoadSettings: func() (config.AppSettings, error) { return config.AppSettings{}, nil },
		SaveSettings: func(config.AppSettings) error { return nil },
		LoadCatalog: func() (catalog.Index, error) {
			return catalog.Index{
				RenoDX: []catalog.RenoDXMod{
					{GameName: "Cyberpunk 2077", SteamAppID: "1091500", Addon64: "renodx-cp2077.addon64", Status: "Working"},
					{GameName: "Unreal Engine", Addon64: "renodx-unrealengine.addon64", Generic: true},
					{GameName: "Unity Engine", Addon64: "renodx-unityengine.addon64", Generic: true},
				},
			}, nil
		},
		InspectCache: func() (fetch.CacheSummary, error) { return fetch.CacheSummary{}, nil },
		ClearCache:   func() (int, error) { return 0, nil },
		OpenPath:     func(string) error { return nil },
	}
}
