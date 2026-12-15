package ui

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"codeberg.org/puregotk/puregotk/v4/adw"
	"codeberg.org/puregotk/puregotk/v4/glib"
	"codeberg.org/puregotk/puregotk/v4/gtk"
	"github.com/phergul/solas/internal/catalog"
	"github.com/phergul/solas/internal/config"
	"github.com/phergul/solas/internal/fetch"
	"github.com/phergul/solas/internal/host"
	"github.com/phergul/solas/internal/inspect"
	"github.com/phergul/solas/internal/planner"
	"github.com/phergul/solas/internal/steam"
)

type autoHookResult struct {
	entry GameEntry
	res   steam.HookResult
	err   error
}

const saveDebounceMs uint32 = 150

// Detail owns the hero banner, action buttons, and coordinates per-game controls and live preview.
type Detail struct {
	parentWindow  *adw.ApplicationWindow
	appCtx        context.Context
	titleButton   *gtk.Button
	titleLabel    *gtk.Label
	headerActions *gtk.Box
	btnPlay       *gtk.Button
	btnReset      *gtk.Button
	btnCopyHook   *gtk.Button
	btnAutoHook   *gtk.Button

	stack     *gtk.Stack
	emptyPage *adw.StatusPage
	scroll    *gtk.ScrolledWindow

	heroPicture    *gtk.Picture
	heroLogoWrap   *gtk.Overlay
	heroLogoSpacer *gtk.Box
	heroLogo       *gtk.Picture
	heroTitle      *gtk.Label
	heroBadges     *adw.WrapBox
	logos          *logoCache
	heroes         *textureCache

	artMu      sync.Mutex
	artGen     uint64
	artCancel  context.CancelFunc
	pendingArt *heroArtResult

	controls *detailControls
	preview  *detailPreview
	modOps   *detailModOps

	hostInfo          host.Info
	actions           Actions
	notifyToast       func(string)
	notifyToastAction func(title, buttonLabel, actionName string)
	showError         errorDialogPresenter
	onEntryUpdated    func(GameEntry)
	onAnalysisUpdated func(appID string, analysis inspect.Analysis)

	hasCurrent bool
	current    GameEntry
	currentCfg config.GameConfig
	catalogIdx catalog.Index

	hookBusy       bool
	hookSlot       asyncSlot[autoHookResult]
	saveTimer      uint32
	hasPendingSave bool
	pendingSaveCfg config.GameConfig

	playWarnDialog *adw.AlertDialog
	resetDialog    *adw.AlertDialog

	// Retained GTK/GLib signal closures.
	cbInfoClicked      func(gtk.Button)
	cbPlayClicked      func(gtk.Button)
	cbResetClicked     func(gtk.Button)
	cbCopyHookClicked  func(gtk.Button)
	cbAutoHookClicked  func(gtk.Button)
	cbPlayWarnResponse func(adw.AlertDialog, string)
	cbResetResponse    func(adw.AlertDialog, string)
	onHeroArtReady     glib.SourceFunc
	onSaveTimer        glib.SourceFunc
}

func newDetail(
	builder *gtk.Builder,
	parentWindow *adw.ApplicationWindow,
	appCtx context.Context,
	hostInfo host.Info,
	actions Actions,
	notifyToast func(string),
	notifyToastAction func(title, buttonLabel, actionName string),
	showError errorDialogPresenter,
	onEntryUpdated func(GameEntry),
	onAnalysisUpdated func(appID string, analysis inspect.Analysis),
	onOpenShaders func(),
) *Detail {
	d := &Detail{
		parentWindow:      parentWindow,
		appCtx:            appCtx,
		logos:             newLogoCache(maxCachedLogos),
		heroes:            newTextureCache(maxCachedHeroes),
		hostInfo:          hostInfo,
		actions:           actions,
		notifyToast:       notifyToast,
		notifyToastAction: notifyToastAction,
		showError:         showError,
		onEntryUpdated:    onEntryUpdated,
		onAnalysisUpdated: onAnalysisUpdated,
	}
	d.onHeroArtReady = func(_ uintptr) bool {
		d.applyPendingHeroArt()
		return glib.SOURCE_REMOVE
	}
	d.onSaveTimer = func(_ uintptr) bool {
		d.saveTimer = 0
		d.FlushPendingSave()
		return glib.SOURCE_REMOVE
	}
	d.hookSlot.init(d.handlePendingAutoHook)

	d.titleButton = getButton(builder, "detail_title_button")
	if obj := builder.GetObject("detail_title_label"); obj != nil {
		d.titleLabel = gtk.LabelNewFromInternalPtr(obj.GoPointer())
	}
	if obj := builder.GetObject("detail_header_actions"); obj != nil {
		d.headerActions = gtk.BoxNewFromInternalPtr(obj.GoPointer())
	}
	d.btnPlay = getButton(builder, "btn_play")
	d.btnReset = getButton(builder, "btn_reset")
	d.btnCopyHook = getButton(builder, "btn_copy_hook")
	d.btnAutoHook = getButton(builder, "btn_auto_hook")
	if obj := builder.GetObject("detail_stack"); obj != nil {
		d.stack = gtk.StackNewFromInternalPtr(obj.GoPointer())
	}
	if obj := builder.GetObject("detail_empty"); obj != nil {
		d.emptyPage = adw.StatusPageNewFromInternalPtr(obj.GoPointer())
	}
	if obj := builder.GetObject("detail_scroll"); obj != nil {
		d.scroll = gtk.ScrolledWindowNewFromInternalPtr(obj.GoPointer())
	}
	if obj := builder.GetObject("hero_picture"); obj != nil {
		d.heroPicture = gtk.PictureNewFromInternalPtr(obj.GoPointer())
	}
	if obj := builder.GetObject("hero_logo_wrap"); obj != nil {
		d.heroLogoWrap = gtk.OverlayNewFromInternalPtr(obj.GoPointer())
	}
	if obj := builder.GetObject("hero_logo_spacer"); obj != nil {
		d.heroLogoSpacer = gtk.BoxNewFromInternalPtr(obj.GoPointer())
	}
	if obj := builder.GetObject("hero_logo"); obj != nil {
		d.heroLogo = gtk.PictureNewFromInternalPtr(obj.GoPointer())
	}
	if obj := builder.GetObject("hero_title"); obj != nil {
		d.heroTitle = gtk.LabelNewFromInternalPtr(obj.GoPointer())
	}
	if obj := builder.GetObject("hero_badges_box"); obj != nil {
		d.heroBadges = adw.WrapBoxNewFromInternalPtr(obj.GoPointer())
	}

	d.controls = newDetailControls(builder, parentWindow, hostInfo, d.handleControlsChanged, onOpenShaders)
	d.preview = newDetailPreview(builder, actions.OpenPath)
	d.modOps = newDetailModOps(
		builder,
		parentWindow,
		appCtx,
		actions,
		notifyToast,
		showError,
		d.currentState,
		d.handleAnalysisRefreshed,
		d.handleModBusyChanged,
		d.handleModsRestored,
	)
	d.wireActionButtons()

	return d
}

func (d *Detail) wireActionButtons() {
	if d.titleButton != nil {
		d.cbInfoClicked = func(_ gtk.Button) {
			if !d.hasCurrent {
				return
			}
			d.preview.presentInfo(d.parentWindow, d.current.Game.Name)
		}
		d.titleButton.ConnectClicked(&d.cbInfoClicked)
	}

	d.cbPlayWarnResponse = func(_ adw.AlertDialog, response string) {
		d.playWarnDialog = nil
		if response == "launch" {
			d.launchCurrentGame()
		}
	}
	d.cbResetResponse = func(_ adw.AlertDialog, response string) {
		d.resetDialog = nil
		if response == "reset" {
			d.performReset()
		}
	}

	if d.btnPlay != nil {
		d.cbPlayClicked = func(_ gtk.Button) {
			if !d.hasCurrent || d.actions.PlayGame == nil {
				return
			}
			d.controls.commitPendingEntries()
			d.FlushPendingSave()

			hasPendingMods := d.modOps != nil && d.modOps.hasPendingChanges()
			needsSteamLink := !d.currentCfg.IsDefault() && !steam.IsHooked(d.current.Game.LaunchOptions)
			if (hasPendingMods || needsSteamLink) && d.parentWindow != nil {
				d.confirmPlayWithWarnings(hasPendingMods, needsSteamLink)
				return
			}
			d.launchCurrentGame()
		}
		d.btnPlay.ConnectClicked(&d.cbPlayClicked)
	}

	if d.btnReset != nil {
		d.cbResetClicked = func(_ gtk.Button) {
			if !d.hasCurrent || (d.modOps != nil && d.modOps.busy) {
				return
			}
			if d.parentWindow != nil {
				d.confirmReset()
				return
			}
			d.performReset()
		}
		d.btnReset.ConnectClicked(&d.cbResetClicked)
	}

	if d.btnCopyHook != nil {
		if d.actions.HookCommand != nil {
			d.btnCopyHook.SetTooltipText(fmt.Sprintf("Copy '%s' to clipboard", d.actions.HookCommand()))
		}
		d.cbCopyHookClicked = func(_ gtk.Button) {
			d.CopyHookCommand()
		}
		d.btnCopyHook.ConnectClicked(&d.cbCopyHookClicked)
	}

	if d.btnAutoHook != nil {
		d.cbAutoHookClicked = func(_ gtk.Button) {
			if !d.hasCurrent || d.hookBusy || d.actions.AutoHook == nil {
				return
			}
			entry := d.current
			d.hookBusy = true
			d.btnAutoHook.SetSensitive(false)
			gen := d.hookSlot.nextGen()
			ctx := d.appCtx
			if ctx == nil {
				ctx = context.Background()
			}
			go func() {
				res, err := d.actions.AutoHook(entry)
				if ctx.Err() != nil {
					return
				}
				d.hookSlot.deliver(gen, autoHookResult{
					entry: entry,
					res:   res,
					err:   err,
				})
			}()
		}
		d.btnAutoHook.ConnectClicked(&d.cbAutoHookClicked)
	}
}

func (d *Detail) handlePendingAutoHook(out autoHookResult) {
	d.hookBusy = false
	if out.err != nil {
		d.updateHookStatus()
		if errors.Is(out.err, steam.ErrSteamRunning) {
			if d.notifyToastAction != nil {
				d.notifyToastAction("Close Steam before updating Steam launch options", "Copy", "app.copy-hook")
			} else {
				d.toast("Close Steam before updating Steam launch options")
			}
		} else if d.showError != nil {
			d.showError("Steam Update Failed", "Could not update Steam launch options for "+out.entry.Game.Name+".", out.err.Error())
		} else {
			d.toast("Failed to update Steam launch options: " + out.err.Error())
		}
		return
	}

	updated := out.entry
	updated.Game.LaunchOptions = out.res.NewOptions
	if out.res.VDFPath != "" {
		updated.Game.LocalConfigPath = out.res.VDFPath
	}
	if d.onEntryUpdated != nil {
		d.onEntryUpdated(updated)
	}
	if d.hasCurrent && d.current.Game.AppID == updated.Game.AppID {
		d.current.Game.LaunchOptions = updated.Game.LaunchOptions
		d.current.Game.LocalConfigPath = updated.Game.LocalConfigPath
		d.updateHookStatus()
	}
	if !out.res.Changed {
		d.toast("Steam launch options already configured")
	} else {
		d.toast("Updated Steam launch options (backup created)")
	}
}

func (d *Detail) CopyHookCommand() {
	hookCmd := "solas run -- %command%"
	if d.actions.HookCommand != nil {
		hookCmd = d.actions.HookCommand()
	}
	if copyToClipboard(hookCmd) {
		d.toast("Copied launch option to clipboard")
		return
	}
	d.toast("Launch option: " + hookCmd)
}

func (d *Detail) launchCurrentGame() {
	if !d.hasCurrent || d.actions.PlayGame == nil {
		return
	}
	if err := d.actions.PlayGame(d.current.Game.AppID); err != nil {
		d.toast("Failed to launch game: " + err.Error())
		return
	}
	d.toast("Launching " + d.current.Game.Name + " via Steam")
}

func (d *Detail) confirmPlayWithWarnings(hasPendingMods, needsSteamLink bool) {
	if d.playWarnDialog != nil {
		return
	}
	var heading, body string
	switch {
	case hasPendingMods && needsSteamLink:
		heading = "Unapplied Changes and Steam Not Linked"
		body = fmt.Sprintf(
			"%s has unapplied mod changes and Steam launch options are not linked to Solas. Your mod and runtime settings will not take effect until you apply mods and link Steam.",
			d.current.Game.Name,
		)
	case hasPendingMods:
		heading = "Unapplied Mod Changes"
		body = fmt.Sprintf(
			"%s has unapplied graphics mod changes. Launch anyway without applying them?",
			d.current.Game.Name,
		)
	default:
		heading = "Steam Launch Options Not Linked"
		body = fmt.Sprintf(
			"Steam is not linked to Solas for %s. Your HDR and runtime settings will not take effect until you set the Steam launch option.",
			d.current.Game.Name,
		)
	}

	dlg := adw.NewAlertDialog(heading, body)
	dlg.AddResponse("cancel", "Cancel")
	dlg.AddResponse("launch", "Launch Anyway")
	dlg.SetDefaultResponse("cancel")
	dlg.SetCloseResponse("cancel")

	d.playWarnDialog = dlg
	dlg.ConnectResponse(&d.cbPlayWarnResponse)
	dlg.Present(&d.parentWindow.Widget)
}

func (d *Detail) confirmReset() {
	if d.resetDialog != nil || !d.hasCurrent {
		return
	}
	body := fmt.Sprintf("Reset all HDR, runtime, and mod preferences for %s back to defaults?", d.current.Game.Name)
	if d.modOps != nil && d.modOps.currentStatus.Applied {
		body = fmt.Sprintf(
			"Reset all HDR, runtime, and mod toggles for %s back to defaults? Deployed mod files on disk will remain until you click Restore.",
			d.current.Game.Name,
		)
	}
	dlg := adw.NewAlertDialog("Reset Preferences?", body)
	dlg.AddResponse("cancel", "Cancel")
	dlg.AddResponse("reset", "Reset")
	dlg.SetResponseAppearance("reset", adw.ResponseDestructiveValue)
	dlg.SetDefaultResponse("cancel")
	dlg.SetCloseResponse("cancel")

	d.resetDialog = dlg
	dlg.ConnectResponse(&d.cbResetResponse)
	dlg.Present(&d.parentWindow.Widget)
}

func (d *Detail) performReset() {
	if !d.hasCurrent {
		return
	}
	d.cancelPendingSave()
	if d.actions.ResetConfig != nil {
		if err := d.actions.ResetConfig(d.current.Game.AppID); err != nil {
			d.toast("Reset failed: " + err.Error())
			return
		}
	}
	d.currentCfg = config.DefaultGameConfig(d.current.Game.AppID)
	d.controls.populate(d.currentCfg, d.current.Analysis, d.current.RenoDX)
	d.refreshPreview()
	d.toast("Reset preferences for " + d.current.Game.Name)
}

func (d *Detail) toast(msg string) {
	if d.notifyToast != nil {
		d.notifyToast(msg)
	}
}

func (d *Detail) ShowEmpty(title, description string) {
	d.hasCurrent = false
	if d.titleLabel != nil {
		d.titleLabel.SetText("")
	}
	if d.titleButton != nil {
		d.titleButton.SetVisible(false)
	}
	if d.headerActions != nil {
		d.headerActions.SetVisible(false)
	}
	if d.preview != nil {
		d.preview.renderWarnings(nil)
	}
	if d.emptyPage != nil {
		if title != "" {
			d.emptyPage.SetTitle(title)
		}
		if description != "" {
			d.emptyPage.SetDescription(description)
		}
	}
	if d.stack != nil {
		d.stack.SetVisibleChildName("empty")
	}
}

func (d *Detail) ShowGame(entry GameEntry) {
	if d.hasCurrent && d.controls != nil {
		d.controls.commitPendingEntries()
	}
	d.FlushPendingSave()

	d.hasCurrent = true
	d.current = entry
	game := entry.Game
	analysis := entry.Analysis

	if d.titleLabel != nil {
		d.titleLabel.SetText(game.Name)
	}
	if d.titleButton != nil {
		d.titleButton.SetTooltipText("Game Details: " + game.Name)
		setAccessibleLabel(&d.titleButton.Widget, "Game Details for "+game.Name)
		d.titleButton.SetVisible(true)
	}
	if d.headerActions != nil {
		d.headerActions.SetVisible(true)
	}

	// Load per-game config (or default when unconfigured).
	cfg := config.DefaultGameConfig(game.AppID)
	if d.actions.LoadConfig != nil {
		loaded, _, err := d.actions.LoadConfig(game.AppID)
		if err != nil {
			d.toast("Failed to load config for " + game.Name + ": " + err.Error())
		} else {
			cfg = loaded
		}
	}
	d.currentCfg = cfg

	d.renderHero(entry)
	d.controls.populate(cfg, analysis, entry.RenoDX)
	d.updateHookStatus()
	d.modOps.loadForGame(game.AppID)
	d.refreshPreview()
	d.preview.renderInspection(entry)

	if d.scroll != nil {
		if vadj := d.scroll.GetVadjustment(); vadj != nil {
			vadj.SetValue(0)
		}
	}
	if d.stack != nil {
		d.stack.SetVisibleChildName("game")
	}
}

func (d *Detail) handleControlsChanged() {
	if !d.hasCurrent {
		return
	}
	cfg := d.controls.readConfig(d.current.Game.AppID, d.currentCfg, d.current.Analysis, d.current.RenoDX)
	d.currentCfg = cfg

	d.scheduleSave(cfg)
	d.refreshPreview()
}

func (d *Detail) scheduleSave(cfg config.GameConfig) {
	if d.actions.SaveConfig == nil {
		return
	}
	d.pendingSaveCfg = cfg
	d.hasPendingSave = true
	if d.saveTimer != 0 {
		glib.SourceRemove(d.saveTimer)
		d.saveTimer = 0
	}
	d.saveTimer = glib.TimeoutAdd(saveDebounceMs, &d.onSaveTimer, 0)
}

func (d *Detail) cancelPendingSave() {
	if d.saveTimer != 0 {
		glib.SourceRemove(d.saveTimer)
		d.saveTimer = 0
	}
	d.hasPendingSave = false
}

// FlushPendingSave commits any debounced config write immediately.
func (d *Detail) FlushPendingSave() {
	if d.hasCurrent && d.controls != nil {
		d.controls.commitPendingEntries()
	}
	if d.saveTimer != 0 {
		glib.SourceRemove(d.saveTimer)
		d.saveTimer = 0
	}
	if !d.hasPendingSave {
		return
	}
	cfg := d.pendingSaveCfg
	d.hasPendingSave = false
	if d.actions.SaveConfig != nil {
		if err := d.actions.SaveConfig(cfg); err != nil {
			d.toast("Failed to save config: " + err.Error())
		}
	}
}

func (d *Detail) SetCatalog(idx catalog.Index) {
	d.catalogIdx = idx
	if d.controls != nil {
		d.controls.setCatalog(idx)
		if d.hasCurrent {
			d.controls.updateRenoDX(d.currentCfg.Mods.RenoDX, d.currentCfg.Mods.RenoDXAddon, d.current.RenoDX)
		}
	}
}

func (d *Detail) SetInstalledShaders(packs []fetch.InstalledShaderPack) {
	if d.controls != nil {
		d.controls.setInstalledShaders(packs)
	}
}

func (d *Detail) RefreshCatalogMatch(idx catalog.Index) {
	if !d.hasCurrent {
		return
	}
	g := d.current.Game
	d.UpdateRenoDX(idx.MatchGame(g.AppID, g.Name, g.InstallDir, d.current.Analysis))
}

func (d *Detail) UpdateRenoDX(match *catalog.RenoDXMatch) {
	if !d.hasCurrent {
		return
	}
	d.current.RenoDX = match
	d.populateHeroBadges(d.current)
	d.controls.updateRenoDX(d.currentCfg.Mods.RenoDX, d.currentCfg.Mods.RenoDXAddon, match)
	d.preview.renderInspection(d.current)
	d.refreshPreview()
}

func (d *Detail) refreshPreview() {
	if !d.hasCurrent {
		return
	}
	effectiveCfg := d.currentCfg
	if d.current.RenoDX != nil {
		effectiveCfg = effectiveCfg.WithRenoDXFallback(d.current.RenoDX.AddonName)
	}
	plan := planner.Build(effectiveCfg, d.current.Analysis)
	d.preview.renderPlan(plan)

	if d.btnReset != nil {
		busy := d.modOps != nil && d.modOps.busy
		d.btnReset.SetSensitive(!d.currentCfg.IsDefault() && !busy)
	}
	if d.modOps != nil {
		d.modOps.syncState(plan)
	}
	d.updateHookStatus()
}

func (d *Detail) handleModBusyChanged(_ bool) {
	if d.btnReset != nil && d.hasCurrent {
		busy := d.modOps != nil && d.modOps.busy
		d.btnReset.SetSensitive(!d.currentCfg.IsDefault() && !busy)
	}
}

func (d *Detail) handleModsRestored(appID string) {
	clearMods := func(cfg *config.GameConfig) {
		cfg.Mods.ReShade = config.ReShadeOff
		cfg.Mods.RenoDX = false
		cfg.Mods.OptiScaler = false
		cfg.Mods.ProxyDLL = ""
		cfg.Mods.ProxyDLLAuto = false
		cfg.Normalize()
	}
	if d.hasCurrent && d.current.Game.AppID == appID {
		clearMods(&d.currentCfg)
		d.controls.populate(d.currentCfg, d.current.Analysis, d.current.RenoDX)
		d.scheduleSave(d.currentCfg)
		d.FlushPendingSave()
		d.refreshPreview()
		return
	}
	if d.actions.LoadConfig != nil && d.actions.SaveConfig != nil {
		if cfg, exists, err := d.actions.LoadConfig(appID); err == nil && exists {
			clearMods(&cfg)
			_ = d.actions.SaveConfig(cfg)
		}
	}
}

func (d *Detail) currentState() (GameEntry, config.GameConfig, bool) {
	if d.hasCurrent && d.controls != nil {
		d.controls.commitPendingEntries()
	}
	d.FlushPendingSave()
	if !d.hasCurrent {
		return GameEntry{}, config.GameConfig{}, false
	}
	return d.current, d.currentCfg, true
}

func (d *Detail) handleAnalysisRefreshed(appID string, analysis inspect.Analysis) {
	if d.onAnalysisUpdated != nil {
		d.onAnalysisUpdated(appID, analysis)
	}
	if !d.hasCurrent || d.current.Game.AppID != appID {
		return
	}
	d.current.Analysis = analysis
	d.preview.renderInspection(d.current)
	d.refreshPreview()
}

func (d *Detail) updateHookStatus() {
	if !d.hasCurrent {
		return
	}
	hasOverrides := !d.currentCfg.IsDefault()
	d.preview.renderHookStatus(d.current.Game.LaunchOptions, hasOverrides)

	if d.btnAutoHook != nil {
		canAutoHook := !d.hookBusy &&
			(d.current.Game.LocalConfigPath != "" || d.current.Game.SteamRoot != "") &&
			!steam.IsHooked(d.current.Game.LaunchOptions)
		d.btnAutoHook.SetSensitive(canAutoHook)
	}
}
