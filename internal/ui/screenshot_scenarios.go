package ui

import (
	"slices"

	"codeberg.org/puregotk/puregotk/v4/gtk"
	"github.com/phergul/solas/internal/fetch"
)

type screenshotHarness struct {
	app     *App
	entries []GameEntry
}

func newScreenshotHarness(a *App) *screenshotHarness {
	entries := syntheticSmokeEntries()
	if a.detail != nil && a.detail.actions.LoadConfig != nil {
		for _, e := range entries {
			if cfg, _, err := a.detail.actions.LoadConfig(e.Game.AppID); err == nil {
				a.detail.cfgCache[e.Game.AppID] = cfg
			}
		}
	}
	return &screenshotHarness{
		app:     a,
		entries: entries,
	}
}

func (h *screenshotHarness) findEntry(appID string) GameEntry {
	for _, e := range h.entries {
		if e.Game.AppID == appID {
			return e
		}
	}
	return h.entries[0]
}

func (h *screenshotHarness) selectGame(appID string) {
	a := h.app
	if a.sidebar != nil {
		if len(a.sidebar.allEntries) != len(h.entries) {
			a.sidebar.SetEntries(h.entries, nil)
		}
		if pos := slices.Index(a.sidebar.visibleIDs, appID); pos >= 0 && a.sidebar.selection != nil {
			a.sidebar.selection.SetSelected(uint32(pos))
		}
	}
	if a.detail != nil {
		a.detail.ShowGame(h.findEntry(appID))
	}
}

func (h *screenshotHarness) setExpandedRows(expanded bool) {
	a := h.app
	if a.detail == nil {
		return
	}
	if a.detail.preview != nil && a.detail.preview.rowLaunchPreview != nil {
		a.detail.preview.rowLaunchPreview.SetExpanded(expanded)
	}
	if a.detail.controls != nil {
		if a.detail.controls.rowModOptiScaler != nil {
			a.detail.controls.rowModOptiScaler.SetExpanded(expanded)
		}
		if a.detail.controls.rowModTargetExe != nil {
			a.detail.controls.rowModTargetExe.SetExpanded(expanded)
		}
		if a.detail.controls.tweaks != nil {
			if tw := a.detail.controls.tweaks.widgets["gamescope"]; tw != nil && tw.expander != nil {
				tw.expander.SetExpanded(expanded)
			}
		}
	}
}

func (h *screenshotHarness) resetFilters() {
	a := h.app
	if a.sidebar != nil {
		if a.sidebar.searchEntry != nil && a.sidebar.searchEntry.GetText() != "" {
			a.sidebar.searchEntry.SetText("")
		}
		if a.sidebar.filterTabs != nil {
			a.sidebar.filterTabs.SetActiveName(sidebarFilterAll)
		}
	}
	if a.detail != nil && a.detail.controls != nil && a.detail.controls.tweaks != nil {
		tb := a.detail.controls.tweaks
		if tb.searchEntry != nil && tb.searchEntry.GetText() != "" {
			tb.searchEntry.SetText("")
		}
		if tb.filterTabs != nil {
			tb.filterTabs.SetActiveName(tweakFilterAll)
		}
	}
	if a.preferences != nil && a.preferences.shadersSearch != nil && a.preferences.shadersSearch.GetText() != "" {
		a.preferences.shadersSearch.SetText("")
	}
}

func (h *screenshotHarness) dismissTransientUI() {
	a := h.app
	h.resetFilters()
	if a.toastOverlay != nil {
		a.toastOverlay.DismissAll()
	}
	if a.sidebarMenuButton != nil {
		a.sidebarMenuButton.Popdown()
	}
	if a.detail != nil {
		if a.detail.preview != nil && a.detail.preview.btnExistingOpts != nil {
			a.detail.preview.btnExistingOpts.Popdown()
		}
		if a.detail.modOps != nil {
			a.detail.modOps.popdownDrift()
			if a.detail.modOps.progress != nil {
				a.detail.modOps.progress.Hide()
			}
		}
	}
}

func (h *screenshotHarness) closeAllDialogs() {
	a := h.app
	h.dismissTransientUI()
	if a.detail != nil {
		if a.detail.preview != nil && a.detail.preview.infoDialog != nil && isDialogPresented(&a.detail.preview.infoDialog.Widget) {
			a.detail.preview.infoDialog.ForceClose()
		}
		if a.detail.controls != nil && a.detail.controls.picker != nil && a.detail.controls.picker.dialog != nil && isDialogPresented(&a.detail.controls.picker.dialog.Widget) {
			a.detail.controls.picker.dialog.ForceClose()
		}
		if a.detail.modOps != nil && a.detail.modOps.antiCheatDialog != nil {
			a.detail.modOps.antiCheatDialog.ForceClose()
			a.detail.modOps.antiCheatDialog = nil
		}
		if a.detail.replaceHookDialog != nil {
			a.detail.replaceHookDialog.ForceClose()
			a.detail.replaceHookDialog = nil
		}
		if a.detail.resetDialog != nil {
			a.detail.resetDialog.ForceClose()
			a.detail.resetDialog = nil
		}
		if a.detail.playWarnDialog != nil {
			a.detail.playWarnDialog.ForceClose()
			a.detail.playWarnDialog = nil
		}
	}
	if a.preferences != nil {
		if a.preferences.removeRequiredDialog != nil {
			a.preferences.removeRequiredDialog.ForceClose()
			a.preferences.removeRequiredDialog = nil
		}
		if a.preferences.dialog != nil && isDialogPresented(&a.preferences.dialog.Widget) {
			a.preferences.dialog.ForceClose()
		}
	}
	if a.about != nil && a.about.dialog != nil && isDialogPresented(&a.about.dialog.Widget) {
		a.about.dialog.ForceClose()
	}
	if a.shortcuts != nil && a.shortcuts.dialog != nil && isDialogPresented(&a.shortcuts.dialog.Widget) {
		a.shortcuts.dialog.ForceClose()
	}
	if a.errDialog != nil && a.errDialog.activeDialog != nil {
		a.errDialog.activeDialog.ForceClose()
		a.errDialog.activeDialog = nil
	}
}

func (h *screenshotHarness) steps() []screenshotStep {
	a := h.app
	return []screenshotStep{
		{
			file: "01_main.png",
			prepare: func() {
				h.closeAllDialogs()
				h.selectGame("1091500")
				h.setExpandedRows(false)
			},
		},
		{
			file: "02_main_expanded.png",
			prepare: func() {
				h.closeAllDialogs()
				h.selectGame("1245620")
				h.setExpandedRows(true)
				if a.detail != nil && a.detail.modOps != nil && a.detail.modOps.progress != nil {
					a.detail.modOps.progress.Show(fetch.Progress{
						Stage:   "Downloading OptiScaler v0.7.7-pre8",
						Current: 12_400_000,
						Total:   18_432_000,
					})
				}
			},
		},
		{
			file: "03_popover_menu_toast.png",
			prepare: func() {
				h.closeAllDialogs()
				h.selectGame("1091500")
				h.setExpandedRows(false)
				a.showToast("Library updated: 2 added (5 total)")
				if a.sidebarMenuButton != nil {
					a.sidebarMenuButton.Popup()
				}
			},
			popover: func() *gtk.Popover {
				if a.sidebarMenuButton != nil {
					return a.sidebarMenuButton.GetPopover()
				}
				return nil
			},
		},
		{
			file: "04_popover_existing_opts_toast.png",
			prepare: func() {
				h.closeAllDialogs()
				h.selectGame("1245620")
				h.setExpandedRows(false)
				a.showToastWithAction("Close Steam before updating Steam launch options", "Copy", "app.copy-hook")
				if a.detail != nil && a.detail.preview != nil && a.detail.preview.btnExistingOpts != nil {
					a.detail.preview.btnExistingOpts.Popup()
				}
			},
			popover: func() *gtk.Popover {
				if a.detail != nil && a.detail.preview != nil && a.detail.preview.btnExistingOpts != nil {
					return a.detail.preview.btnExistingOpts.GetPopover()
				}
				return nil
			},
		},
		{
			file: "05_popover_drift.png",
			prepare: func() {
				h.closeAllDialogs()
				h.selectGame("480490")
				h.setExpandedRows(false)
				if a.detail != nil && a.detail.modOps != nil && a.detail.modOps.btnDriftDetails != nil {
					a.detail.modOps.btnDriftDetails.Popup()
				}
			},
			popover: func() *gtk.Popover {
				if a.detail != nil && a.detail.modOps != nil && a.detail.modOps.btnDriftDetails != nil {
					return a.detail.modOps.btnDriftDetails.GetPopover()
				}
				return nil
			},
		},
		{
			file: "06_empty.png",
			prepare: func() {
				h.closeAllDialogs()
				if a.sidebar != nil {
					a.sidebar.SetEntries(nil, nil)
				}
				if a.detail != nil {
					a.detail.ShowEmpty("No Steam Games Found", "Install a Steam game or verify your Steam library path, then click Rescan Library.", true)
				}
			},
		},
		{
			file: "07_info_dialog.png",
			prepare: func() {
				h.closeAllDialogs()
				h.selectGame("1245620")
				h.setExpandedRows(false)
				if a.detail != nil && a.detail.preview != nil {
					if a.detail.preview.rowExecutables != nil {
						a.detail.preview.rowExecutables.SetExpanded(true)
					}
					a.detail.preview.presentInfo(a.window, h.findEntry("1245620").Game.Name)
				}
			},
		},
		{
			file: "08_preferences_general.png",
			prepare: func() {
				h.closeAllDialogs()
				h.selectGame("1091500")
				if a.preferences != nil {
					a.preferences.PresentPage("general")
				}
			},
			isReady: func() bool {
				if a.preferences == nil {
					return true
				}
				if a.preferences.openLoading || a.preferences.cacheBusy || a.preferences.refreshing {
					return false
				}
				if a.preferences.rowCacheFiles != nil && !a.preferences.rowCacheFiles.GetExpanded() {
					a.preferences.rowCacheFiles.SetExpanded(true)
					return false
				}
				return true
			},
		},
		{
			file: "09_preferences_shaders.png",
			prepare: func() {
				if a.preferences != nil && a.preferences.dialog != nil {
					a.preferences.dialog.SetVisiblePageName("shaders")
				}
			},
			isReady: func() bool {
				return a.preferences == nil || (!a.preferences.openLoading && !a.preferences.shaderBusy && !a.preferences.refreshing)
			},
		},
		{
			file: "10_confirm_remove_shader.png",
			prepare: func() {
				if a.preferences != nil && len(a.preferences.currentCatalog.ShaderPacks) > 0 {
					a.preferences.confirmRemoveRequiredShader(a.preferences.currentCatalog.ShaderPacks[0])
				}
			},
		},
		{
			file: "11_renodx_picker.png",
			prepare: func() {
				h.closeAllDialogs()
				h.selectGame("1091500")
				if a.detail != nil && a.detail.controls != nil && a.detail.controls.picker != nil {
					a.detail.controls.picker.Present(
						a.detail.controls.renodxOptions,
						a.detail.controls.currentRenoDX,
						a.detail.controls.userRenoDXOverride,
						func(string) {},
					)
				}
			},
		},
		{
			file: "12_confirm_anticheat.png",
			prepare: func() {
				h.closeAllDialogs()
				h.selectGame("1091500")
				if a.detail != nil && a.detail.modOps != nil {
					a.detail.modOps.confirmAntiCheatApply(a.detail.current, a.detail.currentCfg)
				}
			},
		},
		{
			file: "13_confirm_replace_hook.png",
			prepare: func() {
				h.closeAllDialogs()
				h.selectGame("1245620")
				if a.detail != nil {
					a.detail.confirmReplaceHook(h.findEntry("1245620").Game.LaunchOptions)
				}
			},
		},
		{
			file: "14_confirm_reset.png",
			prepare: func() {
				h.closeAllDialogs()
				h.selectGame("1091500")
				if a.detail != nil {
					a.detail.confirmReset()
				}
			},
		},
		{
			file: "15_about.png",
			prepare: func() {
				h.closeAllDialogs()
				h.selectGame("1091500")
				if a.about != nil {
					a.about.Present()
				}
			},
		},
		{
			file: "16_shortcuts.png",
			prepare: func() {
				h.closeAllDialogs()
				if a.shortcuts != nil {
					a.shortcuts.Present()
				}
			},
		},
		{
			file: "17_error_dialog.png",
			prepare: func() {
				h.closeAllDialogs()
				if a.errDialog != nil {
					a.errDialog.present(
						"Apply Failed",
						"Could not copy mod archive into the game directory.",
						"Permission denied while writing /tmp/solas-smoke/Cyberpunk 2077/bin/x64/dxgi.dll",
					)
				}
			},
		},
	}
}
