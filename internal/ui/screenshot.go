package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"codeberg.org/puregotk/puregotk/v4/adw"
	"codeberg.org/puregotk/puregotk/v4/gdk"
	"codeberg.org/puregotk/puregotk/v4/glib"
	"codeberg.org/puregotk/puregotk/v4/graphene"
	"codeberg.org/puregotk/puregotk/v4/gtk"
	"github.com/phergul/solas/internal/fetch"
)

type screenshotStep struct {
	file    string
	prepare func()
	isReady func() bool
	popover func() *gtk.Popover
}

func (a *App) startScreenshotSequence() {
	if err := os.MkdirAll(a.screenshotDir, 0o755); err != nil {
		fmt.Fprintf(os.Stderr, "solas: failed to create screenshot directory: %v\n", err)
		a.screenshotFailed = true
		a.adwApp.Quit()
		return
	}

	if settings := gtk.SettingsGetDefault(); settings != nil {
		settings.SetPropertyGtkEnableAnimations(false)
	}

	entries := syntheticSmokeEntries()
	if a.detail != nil && a.detail.actions.LoadConfig != nil {
		for _, e := range entries {
			if cfg, _, err := a.detail.actions.LoadConfig(e.Game.AppID); err == nil {
				a.detail.cfgCache[e.Game.AppID] = cfg
			}
		}
	}
	findEntry := func(appID string) GameEntry {
		for _, e := range entries {
			if e.Game.AppID == appID {
				return e
			}
		}
		return entries[0]
	}

	selectGame := func(appID string) {
		if a.sidebar != nil {
			if len(a.sidebar.allEntries) != len(entries) {
				a.sidebar.SetEntries(entries, nil)
			}
			if pos := slices.Index(a.sidebar.visibleIDs, appID); pos >= 0 && a.sidebar.selection != nil {
				a.sidebar.selection.SetSelected(uint32(pos))
			}
		}
		if a.detail != nil {
			a.detail.ShowGame(findEntry(appID))
		}
	}

	setExpandedRows := func(expanded bool) {
		if a.detail == nil {
			return
		}
		if a.detail.preview != nil && a.detail.preview.rowLaunchPreview != nil {
			a.detail.preview.rowLaunchPreview.SetExpanded(expanded)
		}
		if a.detail.controls != nil {
			if a.detail.controls.rowModRenoDX != nil {
				a.detail.controls.rowModRenoDX.SetExpanded(expanded)
			}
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

	dismissTransientUI := func() {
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

	closeAllDialogs := func() {
		dismissTransientUI()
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

	steps := []screenshotStep{
		{
			file: "01_main.png",
			prepare: func() {
				closeAllDialogs()
				selectGame("1091500")
				setExpandedRows(false)
			},
		},
		{
			file: "02_main_expanded.png",
			prepare: func() {
				closeAllDialogs()
				selectGame("1245620")
				setExpandedRows(true)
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
				closeAllDialogs()
				selectGame("1091500")
				setExpandedRows(false)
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
				closeAllDialogs()
				selectGame("1245620")
				setExpandedRows(false)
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
				closeAllDialogs()
				selectGame("480490")
				setExpandedRows(false)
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
				closeAllDialogs()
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
				closeAllDialogs()
				selectGame("1245620")
				setExpandedRows(false)
				if a.detail != nil && a.detail.preview != nil {
					if a.detail.preview.rowExecutables != nil {
						a.detail.preview.rowExecutables.SetExpanded(true)
					}
					a.detail.preview.presentInfo(a.window, findEntry("1245620").Game.Name)
				}
			},
		},
		{
			file: "08_preferences_general.png",
			prepare: func() {
				closeAllDialogs()
				selectGame("1091500")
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
				closeAllDialogs()
				selectGame("1091500")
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
				closeAllDialogs()
				selectGame("1091500")
				if a.detail != nil && a.detail.modOps != nil {
					a.detail.modOps.confirmAntiCheatApply(a.detail.current, a.detail.currentCfg)
				}
			},
		},
		{
			file: "13_confirm_replace_hook.png",
			prepare: func() {
				closeAllDialogs()
				selectGame("1245620")
				if a.detail != nil {
					a.detail.confirmReplaceHook(findEntry("1245620").Game.LaunchOptions)
				}
			},
		},
		{
			file: "14_confirm_reset.png",
			prepare: func() {
				closeAllDialogs()
				selectGame("1091500")
				if a.detail != nil {
					a.detail.confirmReset()
				}
			},
		},
		{
			file: "15_about.png",
			prepare: func() {
				closeAllDialogs()
				selectGame("1091500")
				if a.about != nil {
					a.about.Present()
				}
			},
		},
		{
			file: "16_shortcuts.png",
			prepare: func() {
				closeAllDialogs()
				if a.shortcuts != nil {
					a.shortcuts.Present()
				}
			},
		},
		{
			file: "17_error_dialog.png",
			prepare: func() {
				closeAllDialogs()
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

	idx := 0
	waitingForPaint := false
	retries := 0

	var tick glib.SourceFunc
	tick = func(_ uintptr) bool {
		if idx >= len(steps) {
			closeAllDialogs()
			a.adwApp.Quit()
			return glib.SOURCE_REMOVE
		}

		step := steps[idx]
		if !waitingForPaint {
			if a.startupLoading && retries < 10 {
				retries++
				return glib.SOURCE_CONTINUE
			}
			if step.prepare != nil {
				step.prepare()
			}
			waitingForPaint = true
			retries = 0
			return glib.SOURCE_CONTINUE
		}

		if ((a.detail != nil && a.detail.isAsyncLoading()) || (step.isReady != nil && !step.isReady())) && retries < 10 {
			retries++
			return glib.SOURCE_CONTINUE
		}

		var pop *gtk.Popover
		if step.popover != nil {
			pop = step.popover()
		}

		outPath := filepath.Join(a.screenshotDir, step.file)
		if err := snapshotWindowToPNG(a.window, pop, outPath); err != nil {
			retries++
			if retries < 10 {
				return glib.SOURCE_CONTINUE
			}
			fmt.Fprintf(os.Stderr, "solas: screenshot %s failed: %v\n", step.file, err)
			a.screenshotFailed = true
		} else {
			fmt.Fprintf(os.Stderr, "solas: saved screenshot %s\n", outPath)
		}

		idx++
		waitingForPaint = false
		return glib.SOURCE_CONTINUE
	}

	a.onScreenshotTick = tick
	glib.TimeoutAdd(200, &a.onScreenshotTick, 0)
}

func snapshotWindowToPNG(win *adw.ApplicationWindow, pop *gtk.Popover, path string) error {
	if win == nil {
		return fmt.Errorf("window is nil")
	}
	w := win.GetWidth()
	h := win.GetHeight()
	if w <= 0 || h <= 0 {
		return fmt.Errorf("window not yet sized (%dx%d)", w, h)
	}
	renderer := win.GetRenderer()
	if renderer == nil {
		return fmt.Errorf("window renderer is nil")
	}

	paintable := gtk.NewWidgetPaintable(&win.Widget)
	if paintable == nil {
		return fmt.Errorf("failed to create widget paintable")
	}
	defer paintable.Unref()

	snap := gtk.NewSnapshot()
	if snap == nil {
		return fmt.Errorf("failed to create snapshot")
	}
	paintable.Snapshot(&snap.Snapshot, float64(w), float64(h))

	if pop != nil {
		if err := compositePopover(win, pop, snap); err != nil {
			snap.Unref()
			return err
		}
	}

	node := snap.ToNode()
	snap.Unref()
	if node == nil {
		return fmt.Errorf("snapshot produced nil render node")
	}
	defer node.Unref()

	tex := renderer.RenderTexture(node, nil)
	if tex == nil {
		return fmt.Errorf("renderer returned nil texture")
	}
	defer tex.Unref()

	if !tex.SaveToPng(path) {
		return fmt.Errorf("SaveToPng returned false for %s", path)
	}
	return nil
}

func compositePopover(win *adw.ApplicationWindow, pop *gtk.Popover, snap *gtk.Snapshot) error {
	pw := pop.GetWidth()
	ph := pop.GetHeight()
	if !pop.GetVisible() || pw <= 0 || ph <= 0 {
		return fmt.Errorf("popover not yet visible/sized (%dx%d)", pw, ph)
	}
	surf := pop.GetSurface()
	if surf == nil {
		return fmt.Errorf("popover surface is nil")
	}

	var wx, wy, px, py float64
	win.GetSurfaceTransform(&wx, &wy)
	pop.GetSurfaceTransform(&px, &py)

	popup := &gdk.PopupBase{Ptr: surf.GoPointer()}
	origin := graphene.Point{
		X: float32(float64(popup.GetPositionX()) + px - wx),
		Y: float32(float64(popup.GetPositionY()) + py - wy),
	}

	popPaintable := gtk.NewWidgetPaintable(&pop.Widget)
	if popPaintable == nil {
		return fmt.Errorf("failed to create popover widget paintable")
	}
	defer popPaintable.Unref()

	snap.Save()
	snap.Translate(&origin)
	popPaintable.Snapshot(&snap.Snapshot, float64(pw), float64(ph))
	snap.Restore()
	return nil
}
