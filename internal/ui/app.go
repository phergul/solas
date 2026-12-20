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
	"github.com/phergul/solas/internal/host"
)

// AppID is the reverse-DNS application identifier for Solas.
const AppID = "io.github.phergul.Solas"

//go:embed blueprint/window.ui
var windowUI string

//go:embed blueprint/detail_overview.ui
var detailOverviewUI string

//go:embed blueprint/detail_mods.ui
var detailModsUI string

//go:embed blueprint/detail_tweaks.ui
var detailTweaksUI string

//go:embed blueprint/popovers.ui
var popoversUI string

//go:embed blueprint/info_dialog.ui
var infoDialogUI string

//go:embed blueprint/preferences_dialog.ui
var preferencesDialogUI string

//go:embed blueprint/renodx_picker.ui
var renodxPickerUI string

//go:embed style.css
var styleCSS string

// App owns the GTK4 / Libadwaita application shell and retains signal handler closures.
type App struct {
	adwApp            *adw.Application
	window            *adw.ApplicationWindow
	toastOverlay      *adw.ToastOverlay
	splitView         *adw.NavigationSplitView
	sidebarHeaderBar  *adw.HeaderBar
	detailHeaderBar   *adw.HeaderBar
	sidebarMenuButton *gtk.MenuButton
	cssProvider       *gtk.CssProvider
	version           string
	hostInfo          host.Info
	actions           Actions
	smokeExit         bool
	screenshotDir     string
	screenshotFailed  bool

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
	templates := []string{
		windowUI,
		detailOverviewUI,
		detailModsUI,
		detailTweaksUI,
		popoversUI,
		infoDialogUI,
		preferencesDialogUI,
		renodxPickerUI,
	}
	for _, uiXML := range templates {
		if _, err := builder.AddFromString(uiXML, len(uiXML)); err != nil {
			fmt.Fprintf(os.Stderr, "solas: failed to load UI blueprint: %v\n", err)
			a.adwApp.Quit()
			return
		}
	}
	assembleWindowTemplates(builder)

	a.window = getWidget(builder, "main_window", adw.ApplicationWindowNewFromInternalPtr)
	if a.window == nil {
		fmt.Fprintln(os.Stderr, "solas: missing main_window object in UI blueprint")
		a.adwApp.Quit()
		return
	}

	a.toastOverlay = getWidget(builder, "toast_overlay", adw.ToastOverlayNewFromInternalPtr)
	a.splitView = getWidget(builder, "split_view", adw.NavigationSplitViewNewFromInternalPtr)
	a.sidebarHeaderBar = getHeaderBar(builder, "sidebar_header_bar")
	a.detailHeaderBar = getHeaderBar(builder, "detail_header_bar")
	a.sidebarMenuButton = getWidget(builder, "sidebar_menu_button", gtk.MenuButtonNewFromInternalPtr)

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

	a.registerActions()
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

func assembleWindowTemplates(builder *gtk.Builder) {
	if detailBody := getWidget(builder, "detail_body", gtk.BoxNewFromInternalPtr); detailBody != nil {
		if steamLaunch := getWidget(builder, "steam_launch_section", gtk.BoxNewFromInternalPtr); steamLaunch != nil {
			detailBody.Prepend(&steamLaunch.Widget)
		}
		if heroCard := getWidget(builder, "hero_card", gtk.OverlayNewFromInternalPtr); heroCard != nil {
			detailBody.Prepend(&heroCard.Widget)
		}
	}
	if detailCols := getWidget(builder, "detail_columns", gtk.BoxNewFromInternalPtr); detailCols != nil {
		if colLeft := getWidget(builder, "detail_col_left", gtk.BoxNewFromInternalPtr); colLeft != nil {
			detailCols.Append(&colLeft.Widget)
		}
		if colRight := getWidget(builder, "detail_col_right", gtk.BoxNewFromInternalPtr); colRight != nil {
			detailCols.Append(&colRight.Widget)
		}
	}
	if btn := getWidget(builder, "sidebar_menu_button", gtk.MenuButtonNewFromInternalPtr); btn != nil {
		if pop := getWidget(builder, "primary_menu_popover", gtk.PopoverMenuNewFromInternalPtr); pop != nil {
			btn.SetPopover(&pop.Popover)
		}
	}
	if btn := getWidget(builder, "btn_existing_launch_opts", gtk.MenuButtonNewFromInternalPtr); btn != nil {
		if pop := getWidget(builder, "existing_launch_opts_popover", gtk.PopoverNewFromInternalPtr); pop != nil {
			btn.SetPopover(pop)
		}
	}
	if btn := getWidget(builder, "btn_drift_details", gtk.MenuButtonNewFromInternalPtr); btn != nil {
		if pop := getWidget(builder, "mod_drift_popover", gtk.PopoverNewFromInternalPtr); pop != nil {
			btn.SetPopover(pop)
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
