package ui

import (
	"context"
	"log/slog"

	"codeberg.org/puregotk/puregotk/v4/adw"
	"codeberg.org/puregotk/puregotk/v4/gio"
	"codeberg.org/puregotk/puregotk/v4/gtk"
	"github.com/phergul/solas/internal/catalog"
	"github.com/phergul/solas/internal/config"
	"github.com/phergul/solas/internal/fetch"
	"github.com/phergul/solas/internal/inspect"
	"github.com/phergul/solas/internal/planner"
)

type startupStateMsg struct {
	prefs      config.Preferences
	hasPrefs   bool
	catalog    catalog.Index
	hasCatalog bool
	shaders    []fetch.InstalledShaderPack
	hasShaders bool
}

func (a *App) registerActions() {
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
