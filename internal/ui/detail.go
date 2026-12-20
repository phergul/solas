package ui

import (
	"context"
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
	entry     GameEntry
	res       steam.HookResult
	err       error
	wasUnhook bool
}

type configLoadResult struct {
	appID  string
	cfg    config.GameConfig
	exists bool
	err    error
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
	btnUnhook     *gtk.Button

	stack          *gtk.Stack
	emptyPage      *adw.StatusPage
	btnEmptyRescan *gtk.Button
	scroll         *gtk.ScrolledWindow

	heroPicture    *gtk.Picture
	heroLogoWrap   *gtk.Overlay
	heroLogoSpacer *gtk.Box
	heroLogo       *gtk.Picture
	heroTitle      *gtk.Label
	heroBadges     *adw.WrapBox
	logos          *fifoCache[cachedLogo]
	heroes         *fifoCache[cachedTexture]

	artCancelMu sync.Mutex
	artCancel   context.CancelFunc
	artSlot     asyncSlot[heroArtResult]

	controls *detailControls
	preview  *detailPreview
	modOps   *detailModOps

	hostInfo          host.Info
	actions           Actions
	notifyToast       func(string)
	notifyToastAction func(title, buttonLabel, actionName string)
	showError         errorDialogPresenter
	onEntryUpdated      func(GameEntry)
	onAnalysisUpdated   func(appID string, analysis inspect.Analysis)
	onModStateUpdated   func(appID string, applied, drifted bool, summary string)
	onConfiguredUpdated func(appID string, configured bool)
	onRescan            func()

	hasCurrent bool
	current    GameEntry
	currentCfg config.GameConfig
	cfgCache   map[string]config.GameConfig
	cfgSlot    asyncSlot[configLoadResult]
	cfgLoading bool
	catalogIdx catalog.Index

	hookBusy         bool
	hookBusyGameName string
	hookSlot         asyncSlot[autoHookResult]
	saveTimer      uint32
	hasPendingSave bool
	pendingSaveCfg config.GameConfig
	flushingSave   bool

	playWarnDialog    *adw.AlertDialog
	resetDialog       *adw.AlertDialog
	replaceHookDialog *adw.AlertDialog

	// Retained GTK/GLib signal closures.
	cbInfoClicked         func(gtk.Button)
	cbEmptyRescanClicked  func(gtk.Button)
	cbPlayClicked         func(gtk.Button)
	cbResetClicked        func(gtk.Button)
	cbCopyHookClicked     func(gtk.Button)
	cbAutoHookClicked     func(gtk.Button)
	cbUnhookClicked       func(gtk.Button)
	cbPlayWarnResponse    func(adw.AlertDialog, string)
	cbResetResponse       func(adw.AlertDialog, string)
	cbReplaceHookResponse func(adw.AlertDialog, string)
	onSaveTimer           glib.SourceFunc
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
	onModStateUpdated func(appID string, applied, drifted bool, summary string),
	onConfiguredUpdated func(appID string, configured bool),
	onOpenShaders func(),
	onRescan func(),
) *Detail {
	d := &Detail{
		parentWindow:        parentWindow,
		appCtx:              appCtx,
		logos:               newLogoCache(maxCachedLogos),
		heroes:              newTextureCache(maxCachedHeroes),
		hostInfo:            hostInfo,
		actions:             actions,
		notifyToast:         notifyToast,
		notifyToastAction:   notifyToastAction,
		showError:           showError,
		onEntryUpdated:      onEntryUpdated,
		onAnalysisUpdated:   onAnalysisUpdated,
		onModStateUpdated:   onModStateUpdated,
		onConfiguredUpdated: onConfiguredUpdated,
		onRescan:            onRescan,
		cfgCache:            make(map[string]config.GameConfig),
	}
	d.artSlot.init(d.applyPendingHeroArt)
	d.cfgSlot.init(d.handlePendingConfigLoad)
	d.onSaveTimer = func(_ uintptr) bool {
		d.saveTimer = 0
		d.writePendingSave()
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
	d.btnUnhook = getButton(builder, "btn_unhook")
	if obj := builder.GetObject("detail_stack"); obj != nil {
		d.stack = gtk.StackNewFromInternalPtr(obj.GoPointer())
	}
	if obj := builder.GetObject("detail_empty"); obj != nil {
		d.emptyPage = adw.StatusPageNewFromInternalPtr(obj.GoPointer())
	}
	d.btnEmptyRescan = getButton(builder, "btn_empty_rescan")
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
	d.preview = newDetailPreview(builder, actions.OpenPath, notifyToast)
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
		d.handleModStateChanged,
	)
	d.wireActionButtons()

	return d
}

func (d *Detail) toast(msg string) {
	if d.notifyToast != nil {
		d.notifyToast(msg)
	}
}

func (d *Detail) ShowEmpty(title, description string, showRescan bool) {
	d.FlushPendingSave()
	d.cfgSlot.invalidate()
	d.cfgLoading = false
	d.cancelHeroArt()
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
	if d.modOps != nil {
		d.modOps.cancelStatusLoad()
		d.modOps.popdownDrift()
	}
	if d.emptyPage != nil {
		if title != "" {
			d.emptyPage.SetTitle(title)
		}
		if description != "" {
			d.emptyPage.SetDescription(description)
		}
	}
	if d.btnEmptyRescan != nil {
		d.btnEmptyRescan.SetVisible(showRescan && d.onRescan != nil)
	}
	if d.stack != nil {
		d.stack.SetVisibleChildName("empty")
	}
}

func (d *Detail) ClearCaches() {
	clear(d.cfgCache)
	if d.modOps != nil {
		d.modOps.clearStatusCache()
	}
}

func (d *Detail) isAsyncLoading() bool {
	return d.cfgLoading || (d.modOps != nil && d.modOps.statusLoading)
}

func (d *Detail) ShowGame(entry GameEntry) {
	d.FlushPendingSave()
	d.cfgSlot.invalidate()
	d.cfgLoading = false

	d.hasCurrent = true
	d.current = entry
	game := entry.Game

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

	cfg := config.DefaultGameConfig(game.AppID)
	needAsyncConfig := false
	if cached, ok := d.cfgCache[game.AppID]; ok {
		cfg = cached
	} else if d.actions.LoadConfig != nil {
		needAsyncConfig = true
		if entry.Configured {
			d.cfgLoading = true
		}
	}
	d.currentCfg = cfg
	d.resolveCurrentTargetExe(cfg.TargetExe)

	d.renderHero(d.current)
	d.controls.populate(cfg, d.current.Analysis, d.current.RenoDX, d.current.Luma)
	d.modOps.loadForGame(d.current)
	d.refreshPreview()
	d.preview.renderInspection(d.current, cfg.TargetExe)

	if needAsyncConfig {
		gen := d.cfgSlot.nextGen()
		appID := game.AppID
		ctx := d.appCtx
		if ctx == nil {
			ctx = context.Background()
		}
		go func() {
			loaded, exists, err := d.actions.LoadConfig(appID)
			if ctx.Err() != nil {
				return
			}
			d.cfgSlot.deliver(gen, configLoadResult{
				appID:  appID,
				cfg:    loaded,
				exists: exists,
				err:    err,
			})
		}()
	}

	if d.scroll != nil {
		if vadj := d.scroll.GetVadjustment(); vadj != nil {
			vadj.SetValue(0)
		}
	}
	if d.stack != nil {
		d.stack.SetVisibleChildName("game")
	}
}

func (d *Detail) resolveCurrentTargetExe(targetExe string) bool {
	analysis := d.current.Analysis
	resolved, _ := analysis.ResolveTarget(targetExe)
	if resolved.PrimaryRelExe == analysis.PrimaryRelExe && resolved.Arch == analysis.Arch {
		return false
	}
	d.current.Analysis = resolved
	g := d.current.Game
	if d.catalogIdx.HasRenoDXData() {
		d.current.RenoDX = d.catalogIdx.MatchGame(g.AppID, g.Name, g.InstallDir, resolved)
	}
	if d.catalogIdx.HasLumaData() {
		d.current.Luma = d.catalogIdx.MatchLumaGame(g.AppID, g.Name, g.InstallDir, resolved)
	}
	return true
}

func (d *Detail) handlePendingConfigLoad(res configLoadResult) {
	if !d.hasCurrent || d.current.Game.AppID != res.appID {
		return
	}
	d.cfgLoading = false
	if res.err != nil {
		d.toast("Failed to load config for " + d.current.Game.Name + ": " + res.err.Error())
		return
	}
	if d.hasPendingSave {
		return
	}
	if d.cfgCache == nil {
		d.cfgCache = make(map[string]config.GameConfig)
	}
	d.cfgCache[res.appID] = res.cfg
	if !res.exists && res.cfg.IsDefault() && d.currentCfg.IsDefault() {
		return
	}

	d.currentCfg = res.cfg
	if d.resolveCurrentTargetExe(res.cfg.TargetExe) {
		d.populateHeroBadges(d.current)
	}
	d.controls.populate(res.cfg, d.current.Analysis, d.current.RenoDX, d.current.Luma)
	d.refreshPreview()
	d.preview.renderInspection(d.current, res.cfg.TargetExe)
}

func (d *Detail) handleControlsChanged() {
	if !d.hasCurrent || d.cfgLoading {
		return
	}
	d.cfgSlot.invalidate()
	cfg := d.controls.readConfig(d.current.Game.AppID, d.currentCfg, d.current.Analysis, d.current.RenoDX, d.current.Luma)
	if cfg.TargetExe != d.currentCfg.TargetExe {
		resolved, _ := d.current.Analysis.ResolveTarget(cfg.TargetExe)
		d.current.Analysis = resolved
		if d.catalogIdx.HasRenoDXData() {
			g := d.current.Game
			d.current.RenoDX = d.catalogIdx.MatchGame(g.AppID, g.Name, g.InstallDir, resolved)
		}
		if d.catalogIdx.HasLumaData() {
			g := d.current.Game
			d.current.Luma = d.catalogIdx.MatchLumaGame(g.AppID, g.Name, g.InstallDir, resolved)
		}
		d.controls.updateAnalysis(d.current.Analysis, cfg.TargetExe, d.current.RenoDX, cfg.Mods.RenoDX, d.current.Luma, cfg.Mods.Luma)
		cfg = d.controls.readConfig(d.current.Game.AppID, d.currentCfg, d.current.Analysis, d.current.RenoDX, d.current.Luma)
		d.populateHeroBadges(d.current)
		d.preview.renderInspection(d.current, cfg.TargetExe)
		if d.onAnalysisUpdated != nil {
			d.onAnalysisUpdated(d.current.Game.AppID, d.current.Analysis)
		}
	}
	d.currentCfg = cfg
	if d.cfgCache == nil {
		d.cfgCache = make(map[string]config.GameConfig)
	}
	d.cfgCache[d.current.Game.AppID] = cfg
	configured := !cfg.IsDefault()
	if d.current.Configured != configured {
		d.current.Configured = configured
		if d.onConfiguredUpdated != nil {
			d.onConfiguredUpdated(d.current.Game.AppID, configured)
		}
	}

	if d.flushingSave {
		if d.actions.SaveConfig != nil {
			d.pendingSaveCfg = cfg
			d.hasPendingSave = true
		}
		return
	}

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

// FlushPendingSave commits any pending entry edits and debounced config writes immediately.
func (d *Detail) FlushPendingSave() {
	if d.cfgLoading {
		return
	}
	if d.hasCurrent && d.controls != nil {
		func() {
			d.flushingSave = true
			defer func() { d.flushingSave = false }()
			d.controls.commitPendingEntries()
		}()
	}
	d.writePendingSave()
}

func (d *Detail) writePendingSave() {
	if d.saveTimer != 0 {
		glib.SourceRemove(d.saveTimer)
		d.saveTimer = 0
	}
	if !d.hasPendingSave {
		return
	}
	cfg := d.pendingSaveCfg
	d.hasPendingSave = false
	if d.cfgCache == nil {
		d.cfgCache = make(map[string]config.GameConfig)
	}
	d.cfgCache[cfg.AppID] = cfg
	if d.actions.SaveConfig != nil {
		if err := d.actions.SaveConfig(cfg); err != nil {
			d.toast("Failed to save config: " + err.Error())
		}
	}
}

func (d *Detail) ApplyCatalogUpdate(idx catalog.Index) {
	d.catalogIdx = idx
	if d.controls != nil {
		d.controls.setCatalog(idx)
	}
	if !d.hasCurrent {
		return
	}
	g := d.current.Game
	d.UpdateCatalogMatches(
		idx.MatchGame(g.AppID, g.Name, g.InstallDir, d.current.Analysis),
		idx.MatchLumaGame(g.AppID, g.Name, g.InstallDir, d.current.Analysis),
	)
}

func (d *Detail) SetCatalog(idx catalog.Index) {
	d.catalogIdx = idx
	if d.controls != nil {
		d.controls.setCatalog(idx)
		if d.hasCurrent {
			d.controls.updateRenoDX(d.currentCfg.Mods.RenoDX, d.currentCfg.Mods.RenoDXAddon, d.current.RenoDX)
			d.controls.updateLuma(d.currentCfg.Mods.Luma, d.currentCfg.Mods.LumaMod, d.current.Luma)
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
	d.UpdateCatalogMatches(
		idx.MatchGame(g.AppID, g.Name, g.InstallDir, d.current.Analysis),
		idx.MatchLumaGame(g.AppID, g.Name, g.InstallDir, d.current.Analysis),
	)
}

func (d *Detail) UpdateCatalogMatches(renodx *catalog.RenoDXMatch, luma *catalog.LumaMatch) {
	if !d.hasCurrent {
		return
	}
	d.current.RenoDX = renodx
	d.current.Luma = luma
	d.populateHeroBadges(d.current)
	d.controls.updateRenoDX(d.currentCfg.Mods.RenoDX, d.currentCfg.Mods.RenoDXAddon, renodx)
	d.controls.updateLuma(d.currentCfg.Mods.Luma, d.currentCfg.Mods.LumaMod, luma)
	d.preview.renderInspection(d.current, d.currentCfg.TargetExe)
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
	if d.current.Luma != nil {
		effectiveCfg = effectiveCfg.WithLumaFallback(d.current.Luma.AssetName)
	}
	plan := planner.Build(effectiveCfg, d.current.Analysis)
	d.preview.renderPlan(plan)

	if d.btnReset != nil {
		busy := d.modOps != nil && d.modOps.busy
		d.btnReset.SetSensitive(!d.currentCfg.IsDefault() && !busy)
	}
	if d.modOps != nil {
		d.modOps.syncState(plan, d.current.Analysis.TargetDir)
	}
	d.updateHookStatus()
}

func (d *Detail) handleModBusyChanged(_ bool) {
	if !d.hasCurrent {
		return
	}
	if d.btnReset != nil {
		busy := d.modOps != nil && d.modOps.busy
		d.btnReset.SetSensitive(!d.currentCfg.IsDefault() && !busy)
	}
	d.syncPlayButtonEmphasis()
}

func (d *Detail) handleModsRestored(appID string) {
	clearMods := func(cfg *config.GameConfig) {
		cfg.Mods.ReShade = config.ReShadeOff
		cfg.Mods.RenoDX = false
		cfg.Mods.Luma = false
		cfg.Mods.OptiScaler = false
		cfg.Mods.SpecialK = false
		cfg.Mods.ProxyDLL = ""
		cfg.Mods.ProxyDLLAuto = false
		cfg.Normalize()
	}
	if d.hasCurrent && d.current.Game.AppID == appID {
		clearMods(&d.currentCfg)
		if d.cfgCache == nil {
			d.cfgCache = make(map[string]config.GameConfig)
		}
		d.cfgCache[appID] = d.currentCfg
		d.controls.populate(d.currentCfg, d.current.Analysis, d.current.RenoDX, d.current.Luma)
		configured := !d.currentCfg.IsDefault()
		if d.current.Configured != configured {
			d.current.Configured = configured
			if d.onConfiguredUpdated != nil {
				d.onConfiguredUpdated(appID, configured)
			}
		}
		d.scheduleSave(d.currentCfg)
		d.FlushPendingSave()
		d.refreshPreview()
		return
	}
	delete(d.cfgCache, appID)
	if d.actions.LoadConfig != nil && d.actions.SaveConfig != nil {
		if cfg, exists, err := d.actions.LoadConfig(appID); err == nil && exists {
			clearMods(&cfg)
			_ = d.actions.SaveConfig(cfg)
			if d.cfgCache == nil {
				d.cfgCache = make(map[string]config.GameConfig)
			}
			d.cfgCache[appID] = cfg
			if d.onConfiguredUpdated != nil {
				d.onConfiguredUpdated(appID, !cfg.IsDefault())
			}
		}
	}
}

func (d *Detail) currentState() (GameEntry, config.GameConfig, bool) {
	if !d.hasCurrent || d.cfgLoading {
		return GameEntry{}, config.GameConfig{}, false
	}
	if d.controls != nil {
		d.controls.commitPendingEntries()
	}
	d.FlushPendingSave()
	if !d.hasCurrent {
		return GameEntry{}, config.GameConfig{}, false
	}
	return d.current, d.currentCfg, true
}

func (d *Detail) handleAnalysisRefreshed(appID string, analysis inspect.Analysis) {
	if d.hasCurrent && d.current.Game.AppID == appID {
		analysis, _ = analysis.ResolveTarget(d.currentCfg.TargetExe)
	}
	if d.onAnalysisUpdated != nil {
		d.onAnalysisUpdated(appID, analysis)
	}
	if !d.hasCurrent || d.current.Game.AppID != appID {
		return
	}
	d.current.Analysis = analysis
	if d.catalogIdx.HasRenoDXData() {
		g := d.current.Game
		d.current.RenoDX = d.catalogIdx.MatchGame(g.AppID, g.Name, g.InstallDir, analysis)
	}
	if d.catalogIdx.HasLumaData() {
		g := d.current.Game
		d.current.Luma = d.catalogIdx.MatchLumaGame(g.AppID, g.Name, g.InstallDir, analysis)
	}
	if d.controls != nil {
		d.controls.populateTargetExe(d.currentCfg.TargetExe, analysis, true)
		d.controls.updateAnalysis(analysis, d.currentCfg.TargetExe, d.current.RenoDX, d.currentCfg.Mods.RenoDX, d.current.Luma, d.currentCfg.Mods.Luma)
	}
	d.populateHeroBadges(d.current)
	d.preview.renderInspection(d.current, d.currentCfg.TargetExe)
	d.refreshPreview()
}

func (d *Detail) handleModStateChanged(appID string, applied, drifted bool, summary string) {
	if d.hasCurrent && d.current.Game.AppID == appID {
		d.current.Applied = applied
		d.current.Drifted = drifted
		d.current.DriftSummary = summary
	}
	if d.onModStateUpdated != nil {
		d.onModStateUpdated(appID, applied, drifted, summary)
	}
}

func (d *Detail) updateHookStatus() {
	if !d.hasCurrent {
		return
	}
	hasOverrides := !d.currentCfg.IsDefault()
	hooked := steam.IsHooked(d.current.Game.LaunchOptions)
	d.preview.renderHookStatus(d.current.Game.LaunchOptions, hasOverrides)

	hasLocalConfig := d.current.Game.LocalConfigPath != "" || d.current.Game.SteamRoot != ""
	busyTip := ""
	if d.hookBusy {
		if d.hookBusyGameName != "" {
			busyTip = "Updating Steam launch options for " + d.hookBusyGameName + "…"
		} else {
			busyTip = "Updating Steam launch options…"
		}
	}
	if d.btnAutoHook != nil {
		d.btnAutoHook.SetVisible(!hooked)
		canAutoHook := !d.hookBusy && hasLocalConfig && !hooked && d.actions.AutoHook != nil
		d.btnAutoHook.SetSensitive(canAutoHook)
		if canAutoHook && hasOverrides {
			d.btnAutoHook.AddCssClass("suggested-action")
		} else {
			d.btnAutoHook.RemoveCssClass("suggested-action")
		}
		switch {
		case d.hookBusy:
			d.btnAutoHook.SetTooltipText(busyTip)
		case !hasLocalConfig:
			d.btnAutoHook.SetTooltipText("No Steam localconfig.vdf detected for this game")
		default:
			d.btnAutoHook.SetTooltipText("Write Solas launch command into Steam localconfig.vdf (requires Steam closed)")
		}
	}
	if d.btnUnhook != nil {
		d.btnUnhook.SetVisible(hooked)
		canUnhook := !d.hookBusy && hasLocalConfig && hooked && d.actions.AutoUnhook != nil
		d.btnUnhook.SetSensitive(canUnhook)
		switch {
		case d.hookBusy:
			d.btnUnhook.SetTooltipText(busyTip)
		case !hasLocalConfig:
			d.btnUnhook.SetTooltipText("No Steam localconfig.vdf detected for this game")
		default:
			d.btnUnhook.SetTooltipText("Remove Solas launch command from Steam localconfig.vdf (requires Steam closed)")
		}
	}
	d.syncPlayButtonEmphasis()
}

func (d *Detail) SetProviderVersions(versions map[string]string) {
	if d.modOps != nil {
		d.modOps.setProviderVersions(versions)
	}
	if d.hasCurrent {
		d.refreshPreview()
	}
}

func (d *Detail) syncPlayButtonEmphasis() {
	if d.btnPlay == nil {
		return
	}
	hasPendingMods := d.modOps != nil && d.modOps.canApplyNow()
	needsSteamLink := !d.currentCfg.IsDefault() && !steam.IsHooked(d.current.Game.LaunchOptions)
	if hasPendingMods || needsSteamLink {
		d.btnPlay.RemoveCssClass("suggested-action")
	} else {
		d.btnPlay.AddCssClass("suggested-action")
	}
}
