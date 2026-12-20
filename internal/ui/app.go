package ui

import (
	"context"
	_ "embed"
	"fmt"
	"log/slog"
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
	"github.com/phergul/solas/internal/planner"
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

type startupStateMsg struct {
	prefs      config.Preferences
	hasPrefs   bool
	catalog    catalog.Index
	hasCatalog bool
	shaders    []fetch.InstalledShaderPack
	hasShaders bool
}

// App owns the GTK4 / Libadwaita application shell and retains signal handler closures.
type App struct {
	adwApp           *adw.Application
	window           *adw.ApplicationWindow
	toastOverlay     *adw.ToastOverlay
	splitView        *adw.NavigationSplitView
	sidebarHeaderBar  *adw.HeaderBar
	detailHeaderBar   *adw.HeaderBar
	sidebarMenuButton *gtk.MenuButton
	cssProvider       *gtk.CssProvider
	version          string
	hostInfo         host.Info
	actions          Actions
	smokeExit        bool
	screenshotDir    string
	screenshotFailed bool

	sidebar        *Sidebar
	detail         *Detail
	preferences    *PreferencesDialog
	about          *AboutDialog
	shortcuts      *ShortcutsDialog
	errDialog      *errorDialog
	catalogSet     bool
	prefsApplied   bool
	shadersApplied bool

	startupLoading bool
	startupSlot    asyncSlot[startupStateMsg]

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
	onScreenshotTick  glib.SourceFunc
}

// Run initializes and runs the Solas GTK4/Libadwaita GUI.
func Run(version string, info host.Info, actions Actions) int {
	smokeExit := os.Getenv("SOLAS_SMOKE_EXIT") == "1"
	screenshotDir := os.Getenv("SOLAS_SCREENSHOT_DIR")
	if screenshotDir != "" {
		smokeExit = true
	}

	flags := gio.GApplicationFlagsNoneValue
	if smokeExit {
		flags = gio.GApplicationNonUniqueValue
	}

	appCtx, appCancel := context.WithCancel(context.Background())
	defer appCancel()

	app := &App{
		adwApp:        adw.NewApplication(AppID, flags),
		version:       version,
		hostInfo:      info,
		actions:       actions,
		smokeExit:     smokeExit,
		screenshotDir: screenshotDir,
		appCtx:        appCtx,
		appCancel:     appCancel,
	}

	app.onActivate = func(_ gio.Application) {
		app.activate()
	}
	app.adwApp.ConnectActivate(&app.onActivate)

	app.onShutdown = func(_ gio.Application) {
		app.shutdown()
	}
	app.adwApp.ConnectShutdown(&app.onShutdown)

	code := int(app.adwApp.Run(0, nil))
	if code == 0 && app.screenshotFailed {
		return 1
	}
	return code
}

func (a *App) shutdown() {
	if a.detail != nil {
		a.detail.FlushPendingSave()
		a.detail.cfgSlot.invalidate()
		a.detail.cancelHeroArt()
		a.detail.hookSlot.invalidate()
		if a.detail.modOps != nil {
			a.detail.modOps.cleanup()
		}
	}
	if a.sidebar != nil {
		a.sidebar.cancelRescanTimer()
		a.sidebar.cancelCapsuleLoads()
		a.sidebar.cancelCatalogMatches()
	}
	if a.preferences != nil {
		a.preferences.cleanup()
	}

	a.startupSlot.invalidate()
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
	if menuObj := builder.GetObject("sidebar_menu_button"); menuObj != nil {
		a.sidebarMenuButton = gtk.MenuButtonNewFromInternalPtr(menuObj.GoPointer())
	}

	detailActions := a.actions
	if a.smokeExit {
		// Smoke mode must not read or mutate user config/Steam files.
		detailActions = smokeActions()
	}

	a.errDialog = newErrorDialog(a.window, detailActions.LogPath, detailActions.OpenPath, a.showToast)
	a.detail = newDetail(builder, a.window, a.appCtx, a.hostInfo, detailActions, a.showToast, a.showToastWithAction, a.showError, a.handleEntryUpdated, a.handleAnalysisUpdated, a.handleModStateUpdated, a.handleConfiguredUpdated, a.openShadersPreferences, func() {
		a.startScan(true)
	})
	a.sidebar = newSidebar(builder, a.appCtx, a.handleGameSelected, a.handleGameActivated, a.handleSidebarEmpty, func() {
		a.startScan(true)
	})
	a.preferences = newPreferencesDialog(builder, a.window, a.appCtx, detailActions, a.showToast, a.showErrorOn, a.applyPreferences, a.handleCatalogUpdated, a.handleShadersChanged)

	a.startupSlot.init(a.applyStartupState)
	a.startStartupLoad(detailActions)

	a.prefsAction = gio.NewSimpleAction("preferences", nil)
	a.onPreferences = func(_ gio.SimpleAction, _ uintptr) {
		if a.preferences != nil {
			a.preferences.Present()
		}
	}
	a.prefsAction.ConnectActivate(&a.onPreferences)
	a.adwApp.AddAction(a.prefsAction)
	a.adwApp.SetAccelsForAction("app.preferences", []string{"<Primary>comma"})

	a.about = newAboutDialog(a.window, a.version, a.hostInfo)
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
			a.startScan(true)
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

	if a.screenshotDir != "" {
		a.window.SetDefaultSize(1280, 820)
	}
	a.adwApp.AddWindow(&a.window.Window)
	a.window.Present()

	if a.screenshotDir != "" {
		a.startScreenshotSequence()
		return
	}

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

	a.startScan(false)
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

func (a *App) startStartupLoad(actions Actions) {
	if actions.LoadPreferences == nil && actions.ListInstalledShaders == nil && actions.LoadCatalog == nil {
		return
	}
	a.startupLoading = true
	gen := a.startupSlot.nextGen()
	ctx := a.appCtx
	if ctx == nil {
		ctx = context.Background()
	}

	go func() {
		var msg startupStateMsg
		if actions.LoadPreferences != nil {
			if cfg, err := actions.LoadPreferences(); err != nil {
				slog.Warn("failed to load preferences on startup", "err", err)
			} else {
				msg.prefs = cfg
				msg.hasPrefs = true
			}
		}
		if ctx.Err() != nil {
			return
		}
		if actions.ListInstalledShaders != nil {
			if installed, err := actions.ListInstalledShaders(); err != nil {
				slog.Warn("failed to list installed shaders on startup", "err", err)
			} else {
				msg.shaders = installed
				msg.hasShaders = true
			}
		}
		if ctx.Err() != nil {
			return
		}
		if actions.LoadCatalog != nil {
			if idx, err := actions.LoadCatalog(); err != nil {
				slog.Warn("failed to load catalog on startup", "err", err)
			} else {
				msg.catalog = idx
				msg.hasCatalog = true
			}
		}
		if ctx.Err() != nil {
			return
		}
		a.startupSlot.deliver(gen, msg)
	}()
}

func (a *App) applyStartupState(msg startupStateMsg) {
	a.startupLoading = false
	if msg.hasPrefs && !a.prefsApplied {
		a.applyPreferences(msg.prefs)
	}
	if msg.hasShaders && !a.shadersApplied {
		a.handleShadersChanged(msg.shaders)
	}
	if msg.hasCatalog && !a.catalogSet {
		a.catalogSet = true
		if a.detail != nil {
			a.detail.SetCatalog(msg.catalog)
		}
	}
	if a.preferences != nil {
		a.preferences.seedStartupState(msg)
	}
}

func (a *App) applyPreferences(cfg config.Preferences) {
	a.prefsApplied = true
	show := !cfg.HideWindowControls
	if a.sidebarHeaderBar != nil {
		a.sidebarHeaderBar.SetShowStartTitleButtons(show)
		a.sidebarHeaderBar.SetShowEndTitleButtons(show)
	}
	if a.detailHeaderBar != nil {
		a.detailHeaderBar.SetShowStartTitleButtons(show)
		a.detailHeaderBar.SetShowEndTitleButtons(show)
	}
	if a.detail != nil {
		a.detail.SetProviderVersions(planner.ProviderVersionsFromPreferences(cfg))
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

func (a *App) handleModStateUpdated(appID string, applied, drifted bool, summary string) {
	if a.sidebar != nil {
		a.sidebar.UpdateModState(appID, applied, drifted, summary)
	}
}

func (a *App) handleConfiguredUpdated(appID string, configured bool) {
	if a.sidebar != nil {
		a.sidebar.UpdateConfigured(appID, configured)
	}
}

func (a *App) handleCatalogUpdated(idx catalog.Index) {
	if !idx.HasRenoDXData() && !idx.HasLumaData() && len(idx.SpecialK) == 0 {
		return
	}
	a.catalogSet = true
	if a.sidebar != nil {
		a.sidebar.UpdateRenoDXMatches(idx)
	}
	if a.detail != nil {
		a.detail.ApplyCatalogUpdate(idx)
	}
}

func (a *App) handleShadersChanged(installed []fetch.InstalledShaderPack) {
	a.shadersApplied = true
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
		a.detail.ShowEmpty("No Matching Games", "Clear or adjust the sidebar search filter to view installed games.", false)
		return
	}
	a.detail.ShowEmpty("No Steam Games Found", "Install a Steam game or verify your Steam library path, then click Rescan Library.", true)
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
