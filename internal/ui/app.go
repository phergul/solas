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

//go:embed blueprint/info_dialog.ui
var infoDialogUI string

//go:embed blueprint/preferences_dialog.ui
var preferencesDialogUI string

//go:embed blueprint/renodx_picker.ui
var renodxPickerUI string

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
	Status            ModStatus
	Message           string
	RefreshedAnalysis *inspect.Analysis
}

// Actions injects domain operations so internal/ui remains presentation-only.
type Actions struct {
	Scan           ScanFunc
	LoadConfig     func(appID string) (config.GameConfig, bool, error)
	SaveConfig     func(cfg config.GameConfig) error
	ResetConfig    func(appID string) error
	PlayGame       func(appID string) error
	HookCommand    func() string
	AutoHook       func(entry GameEntry) (steam.HookResult, error)
	ModStatus      func(appID string) (ModStatus, error)
	ApplyMods      func(ctx context.Context, entry GameEntry, cfg config.GameConfig, allowAntiCheat bool) (ApplyOutcome, error)
	RestoreMods    func(ctx context.Context, entry GameEntry) (ApplyOutcome, error)
	LoadPreferences func() (config.Preferences, error)
	SavePreferences func(config.Preferences) error
	LoadCatalog          func() (catalog.Index, error)
	RefreshCatalog       func(ctx context.Context) (catalog.Index, error)
	InspectCache         func() (fetch.CacheSummary, error)
	ClearCache           func() (int, error)
	ShadersDir           func() string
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
}

// App owns the GTK4 / Libadwaita application shell and retains signal handler closures.
type App struct {
	adwApp           *adw.Application
	window           *adw.ApplicationWindow
	toastOverlay     *adw.ToastOverlay
	splitView        *adw.NavigationSplitView
	sidebarHeaderBar *adw.HeaderBar
	detailHeaderBar  *adw.HeaderBar
	cssProvider      *gtk.CssProvider
	version      string
	hostInfo     host.Info
	actions      Actions
	smokeExit    bool

	sidebar     *Sidebar
	detail      *Detail
	preferences *PreferencesDialog
	about       *AboutDialog
	shortcuts   *ShortcutsDialog
	errDialog   *errorDialog
	catalogIdx  catalog.Index

	scanCancelMu sync.Mutex
	scanCancel   context.CancelFunc
	scanSlot     asyncSlot[scanResultMsg]

	appCtx    context.Context
	appCancel context.CancelFunc

	// Retain GTK/GLib callback closures and GActions on the struct so Go's GC cannot collect active handlers.
	prefsAction       *gio.SimpleAction
	aboutAction       *gio.SimpleAction
	shortcutsAction   *gio.SimpleAction
	copyHookAction    *gio.SimpleAction
	focusSearchAction *gio.SimpleAction
	rescanAction      *gio.SimpleAction
	quitAction        *gio.SimpleAction
	onPreferences     func(gio.SimpleAction, uintptr)
	onAbout           func(gio.SimpleAction, uintptr)
	onShortcuts       func(gio.SimpleAction, uintptr)
	onCopyHook        func(gio.SimpleAction, uintptr)
	onFocusSearch     func(gio.SimpleAction, uintptr)
	onRescanAction    func(gio.SimpleAction, uintptr)
	onQuitAction      func(gio.SimpleAction, uintptr)
	onActivate        func(gio.Application)
	onShutdown        func(gio.Application)
	onSmokeExit       glib.SourceFunc
}

// Run initializes and runs the Solas GTK4/Libadwaita GUI.
func Run(version string, info host.Info, actions Actions) int {
	smokeExit := os.Getenv("SOLAS_SMOKE_EXIT") == "1"

	flags := gio.GApplicationFlagsNoneValue
	if smokeExit {
		flags = gio.GApplicationNonUniqueValue
	}

	appCtx, appCancel := context.WithCancel(context.Background())
	defer appCancel()

	app := &App{
		adwApp:    adw.NewApplication(AppID, flags),
		version:   version,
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
	if a.detail != nil {
		a.detail.FlushPendingSave()
		a.detail.cancelHeroArt()
		a.detail.hookSlot.invalidate()
		if a.detail.modOps != nil {
			a.detail.modOps.opSlot.invalidate()
		}
	}
	if a.sidebar != nil {
		a.sidebar.cancelCapsuleLoads()
	}
	if a.preferences != nil {
		a.preferences.refreshSlot.invalidate()
		a.preferences.cacheSlot.invalidate()
		a.preferences.shaderOpSlot.invalidate()
	}

	a.scanCancelMu.Lock()
	if a.scanCancel != nil {
		a.scanCancel()
		a.scanCancel = nil
	}
	a.scanCancelMu.Unlock()
	a.scanSlot.invalidate()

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
	for _, uiXML := range []string{windowUI, infoDialogUI, preferencesDialogUI, renodxPickerUI} {
		if _, err := builder.AddFromString(uiXML, len(uiXML)); err != nil {
			fmt.Fprintf(os.Stderr, "solas: failed to load UI blueprint: %v\n", err)
			a.adwApp.Quit()
			return
		}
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
	a.sidebarHeaderBar = getHeaderBar(builder, "sidebar_header_bar")
	a.detailHeaderBar = getHeaderBar(builder, "detail_header_bar")

	detailActions := a.actions
	if a.smokeExit {
		// Smoke mode must not read or mutate user config/Steam files.
		detailActions = smokeActions()
	}

	a.errDialog = newErrorDialog(a.window, detailActions.LogPath, detailActions.OpenPath, a.showToast)
	a.detail = newDetail(builder, a.window, a.appCtx, a.hostInfo, detailActions, a.showToast, a.showToastWithAction, a.showError, a.handleEntryUpdated, a.handleAnalysisUpdated, a.openShadersPreferences)
	a.sidebar = newSidebar(builder, a.appCtx, a.handleGameSelected, a.handleGameActivated, a.handleSidebarEmpty, a.startScan)
	a.preferences = newPreferencesDialog(builder, a.window, a.appCtx, detailActions, a.showToast, a.showErrorOn, a.applyPreferences, a.handleCatalogUpdated, a.handleShadersChanged)

	if detailActions.LoadPreferences != nil {
		if cfg, err := detailActions.LoadPreferences(); err == nil {
			a.applyPreferences(cfg)
		}
	}

	if detailActions.ListInstalledShaders != nil {
		if installed, err := detailActions.ListInstalledShaders(); err == nil && a.detail != nil {
			a.detail.SetInstalledShaders(installed)
		}
	}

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
		if a.preferences != nil {
			a.preferences.Present()
		}
	}
	a.prefsAction.ConnectActivate(&a.onPreferences)
	a.adwApp.AddAction(a.prefsAction)
	a.adwApp.SetAccelsForAction("app.preferences", []string{"<Primary>comma"})

	a.about = newAboutDialog(a.window, a.version)
	a.aboutAction = gio.NewSimpleAction("about", nil)
	a.onAbout = func(_ gio.SimpleAction, _ uintptr) {
		if a.about != nil {
			a.about.Present()
		}
	}
	a.aboutAction.ConnectActivate(&a.onAbout)
	a.adwApp.AddAction(a.aboutAction)

	a.shortcuts = newShortcutsDialog(a.window)
	a.shortcutsAction = gio.NewSimpleAction("shortcuts", nil)
	a.onShortcuts = func(_ gio.SimpleAction, _ uintptr) {
		if a.shortcuts != nil {
			a.shortcuts.Present()
		}
	}
	a.shortcutsAction.ConnectActivate(&a.onShortcuts)
	a.adwApp.AddAction(a.shortcutsAction)
	a.adwApp.SetAccelsForAction("app.shortcuts", []string{"<Primary>question"})

	a.copyHookAction = gio.NewSimpleAction("copy-hook", nil)
	a.onCopyHook = func(_ gio.SimpleAction, _ uintptr) {
		if a.detail != nil {
			a.detail.CopyHookCommand()
		}
	}
	a.copyHookAction.ConnectActivate(&a.onCopyHook)
	a.adwApp.AddAction(a.copyHookAction)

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

	a.scanSlot.init(a.applyPendingScan)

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

func (a *App) showToastWithAction(message, buttonLabel, actionName string) {
	if a.toastOverlay == nil || message == "" {
		return
	}
	toast := adw.NewToast(message)
	if buttonLabel != "" && actionName != "" {
		toast.SetButtonLabel(buttonLabel)
		toast.SetActionName(actionName)
	}
	a.toastOverlay.AddToast(toast)
}

func (a *App) showError(heading, summary, details string) {
	if a.errDialog != nil {
		a.errDialog.present(heading, summary, details)
		return
	}
	a.showToast(heading + ": " + details)
}

func (a *App) showErrorOn(parent *gtk.Widget, heading, summary, details string) {
	if a.errDialog != nil {
		a.errDialog.presentOn(parent, heading, summary, details)
		return
	}
	a.showToast(heading + ": " + details)
}

func (a *App) applyPreferences(cfg config.Preferences) {
	show := !cfg.HideWindowControls
	if a.sidebarHeaderBar != nil {
		a.sidebarHeaderBar.SetShowStartTitleButtons(show)
		a.sidebarHeaderBar.SetShowEndTitleButtons(show)
	}
	if a.detailHeaderBar != nil {
		a.detailHeaderBar.SetShowStartTitleButtons(show)
		a.detailHeaderBar.SetShowEndTitleButtons(show)
	}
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
	if a.detail != nil {
		a.detail.RefreshCatalogMatch(idx)
	}
}

func (a *App) handleShadersChanged(installed []fetch.InstalledShaderPack) {
	if a.detail != nil {
		a.detail.SetInstalledShaders(installed)
	}
}

func (a *App) openShadersPreferences() {
	if a.preferences != nil {
		a.preferences.PresentPage("shaders")
	}
}

func (a *App) handleGameSelected(entry GameEntry) {
	if a.detail != nil {
		a.detail.ShowGame(entry)
	}
}

func (a *App) handleGameActivated(_ GameEntry) {
	if a.splitView != nil {
		a.splitView.SetShowContent(true)
	}
}

func (a *App) handleSidebarEmpty(hasGames bool) {
	if a.detail == nil {
		return
	}
	if hasGames {
		a.detail.ShowEmpty("No Matching Games", "Clear or adjust the sidebar search filter to view installed games.")
		return
	}
	a.detail.ShowEmpty("No Steam Games Found", "Install a Steam game or verify your Steam library path, then click Rescan.")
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
			if idx, cErr := a.actions.LoadCatalog(); cErr == nil && idx.HasRenoDXData() {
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
		})
	}()
}

func (a *App) applyPendingScan(msg scanResultMsg) {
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
