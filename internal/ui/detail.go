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

	heroBackdrop   *gtk.Box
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

	hostInfo            host.Info
	actions             Actions
	notifyToast         func(string)
	notifyToastAction   func(title, buttonLabel, actionName string)
	showError           errorDialogPresenter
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
	saveTimer        uint32
	hasPendingSave   bool
	pendingSaveCfg   config.GameConfig
	flushingSave     bool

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
	d.titleLabel = getWidget(builder, "detail_title_label", gtk.LabelNewFromInternalPtr)
	d.headerActions = getWidget(builder, "detail_header_actions", gtk.BoxNewFromInternalPtr)
	d.btnPlay = getButton(builder, "btn_play")
	d.btnReset = getButton(builder, "btn_reset")
	d.btnCopyHook = getButton(builder, "btn_copy_hook")
	d.btnAutoHook = getButton(builder, "btn_auto_hook")
	d.btnUnhook = getButton(builder, "btn_unhook")
	d.stack = getWidget(builder, "detail_stack", gtk.StackNewFromInternalPtr)
	d.emptyPage = getWidget(builder, "detail_empty", adw.StatusPageNewFromInternalPtr)
	d.btnEmptyRescan = getButton(builder, "btn_empty_rescan")
	d.scroll = getWidget(builder, "detail_scroll", gtk.ScrolledWindowNewFromInternalPtr)
	d.heroBackdrop = getWidget(builder, "hero_backdrop", gtk.BoxNewFromInternalPtr)
	d.heroPicture = getWidget(builder, "hero_picture", gtk.PictureNewFromInternalPtr)
	d.heroLogoWrap = getWidget(builder, "hero_logo_wrap", gtk.OverlayNewFromInternalPtr)
	d.heroLogoSpacer = getWidget(builder, "hero_logo_spacer", gtk.BoxNewFromInternalPtr)
	d.heroLogo = getWidget(builder, "hero_logo", gtk.PictureNewFromInternalPtr)
	d.heroTitle = getWidget(builder, "hero_title", gtk.LabelNewFromInternalPtr)
	d.heroBadges = getWidget(builder, "hero_badges_box", adw.WrapBoxNewFromInternalPtr)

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
