package ui

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"codeberg.org/puregotk/puregotk/v4/adw"
	"codeberg.org/puregotk/puregotk/v4/gdk"
	"codeberg.org/puregotk/puregotk/v4/glib"
	"codeberg.org/puregotk/puregotk/v4/gtk"
	"github.com/phergul/solas/internal/catalog"
	"github.com/phergul/solas/internal/config"
	"github.com/phergul/solas/internal/host"
	"github.com/phergul/solas/internal/inspect"
	"github.com/phergul/solas/internal/planner"
	"github.com/phergul/solas/internal/steam"
)

type heroArtResult struct {
	gen      uint64
	appID    string
	heroPath string
	heroImg  decodedRGBA
	logoPath string
	logoImg  decodedRGBA
}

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
	pendingArt *heroArtResult

	controls *detailControls
	preview  *detailPreview
	modOps   *detailModOps

	hostInfo          host.Info
	actions           Actions
	notifyToast       func(string)
	onEntryUpdated    func(GameEntry)
	onAnalysisUpdated func(appID string, analysis inspect.Analysis)

	hasCurrent bool
	current    GameEntry
	currentCfg config.GameConfig
	catalogIdx catalog.Index

	// Retained GTK/GLib signal closures.
	cbInfoClicked     func(gtk.Button)
	cbPlayClicked     func(gtk.Button)
	cbResetClicked    func(gtk.Button)
	cbCopyHookClicked func(gtk.Button)
	cbAutoHookClicked func(gtk.Button)
	onHeroArtReady    glib.SourceFunc
}

func newDetail(
	builder *gtk.Builder,
	parentWindow *adw.ApplicationWindow,
	appCtx context.Context,
	hostInfo host.Info,
	actions Actions,
	notifyToast func(string),
	onEntryUpdated func(GameEntry),
	onAnalysisUpdated func(appID string, analysis inspect.Analysis),
) *Detail {
	d := &Detail{
		parentWindow:      parentWindow,
		appCtx:            appCtx,
		logos:             newLogoCache(maxCachedLogos),
		heroes:            newTextureCache(maxCachedHeroes),
		hostInfo:          hostInfo,
		actions:           actions,
		notifyToast:       notifyToast,
		onEntryUpdated:    onEntryUpdated,
		onAnalysisUpdated: onAnalysisUpdated,
	}
	d.onHeroArtReady = func(_ uintptr) bool {
		d.applyPendingHeroArt()
		return glib.SOURCE_REMOVE
	}

	if obj := builder.GetObject("detail_title_button"); obj != nil {
		d.titleButton = gtk.ButtonNewFromInternalPtr(obj.GoPointer())
	}
	if obj := builder.GetObject("detail_title_label"); obj != nil {
		d.titleLabel = gtk.LabelNewFromInternalPtr(obj.GoPointer())
	}
	if obj := builder.GetObject("detail_header_actions"); obj != nil {
		d.headerActions = gtk.BoxNewFromInternalPtr(obj.GoPointer())
	}
	if obj := builder.GetObject("btn_play"); obj != nil {
		d.btnPlay = gtk.ButtonNewFromInternalPtr(obj.GoPointer())
	}
	if obj := builder.GetObject("btn_reset"); obj != nil {
		d.btnReset = gtk.ButtonNewFromInternalPtr(obj.GoPointer())
	}
	if obj := builder.GetObject("btn_copy_hook"); obj != nil {
		d.btnCopyHook = gtk.ButtonNewFromInternalPtr(obj.GoPointer())
	}
	if obj := builder.GetObject("btn_auto_hook"); obj != nil {
		d.btnAutoHook = gtk.ButtonNewFromInternalPtr(obj.GoPointer())
	}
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

	d.controls = newDetailControls(builder, parentWindow, hostInfo, d.handleControlsChanged)
	d.preview = newDetailPreview(builder, actions.OpenPath)
	d.modOps = newDetailModOps(
		builder,
		parentWindow,
		appCtx,
		actions,
		notifyToast,
		d.currentState,
		d.handleAnalysisRefreshed,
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

	if d.btnPlay != nil {
		d.cbPlayClicked = func(_ gtk.Button) {
			if !d.hasCurrent || d.actions.PlayGame == nil {
				return
			}
			if err := d.actions.PlayGame(d.current.Game.AppID); err != nil {
				d.toast("Failed to launch game: " + err.Error())
				return
			}
			d.toast("Launching " + d.current.Game.Name + " via Steam")
		}
		d.btnPlay.ConnectClicked(&d.cbPlayClicked)
	}

	if d.btnReset != nil {
		d.cbResetClicked = func(_ gtk.Button) {
			if !d.hasCurrent {
				return
			}
			if d.actions.ResetConfig != nil {
				if err := d.actions.ResetConfig(d.current.Game.AppID); err != nil {
					d.toast("Reset failed: " + err.Error())
					return
				}
			}
			d.currentCfg = config.DefaultGameConfig(d.current.Game.AppID)
			d.controls.populate(d.currentCfg, d.current.Analysis, d.current.RenoDX)
			d.refreshPreview()
			d.toast("Reset settings for " + d.current.Game.Name)
		}
		d.btnReset.ConnectClicked(&d.cbResetClicked)
	}

	if d.btnCopyHook != nil {
		if d.actions.HookCommand != nil {
			d.btnCopyHook.SetTooltipText(fmt.Sprintf("Copy '%s' to clipboard", d.actions.HookCommand()))
		}
		d.cbCopyHookClicked = func(_ gtk.Button) {
			hookCmd := "solas run -- %command%"
			if d.actions.HookCommand != nil {
				hookCmd = d.actions.HookCommand()
			}
			if display := gdk.DisplayGetDefault(); display != nil {
				if clip := display.GetClipboard(); clip != nil {
					clip.SetText(hookCmd)
					d.toast("Copied launch option to clipboard")
					return
				}
			}
			d.toast("Launch option: " + hookCmd)
		}
		d.btnCopyHook.ConnectClicked(&d.cbCopyHookClicked)
	}

	if d.btnAutoHook != nil {
		d.cbAutoHookClicked = func(_ gtk.Button) {
			if !d.hasCurrent || d.actions.AutoHook == nil {
				return
			}
			res, err := d.actions.AutoHook(d.current)
			if err != nil {
				if errors.Is(err, steam.ErrSteamRunning) {
					d.toast("Close Steam before updating Steam launch options")
				} else {
					d.toast("Failed to update Steam launch options: " + err.Error())
				}
				return
			}
			d.current.Game.LaunchOptions = res.NewOptions
			if res.VDFPath != "" {
				d.current.Game.LocalConfigPath = res.VDFPath
			}
			if d.onEntryUpdated != nil {
				d.onEntryUpdated(d.current)
			}
			d.updateHookStatus()
			if !res.Changed {
				d.toast("Steam launch options already configured")
			} else {
				d.toast("Updated Steam launch options (backup created)")
			}
		}
		d.btnAutoHook.ConnectClicked(&d.cbAutoHookClicked)
	}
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
	d.hasCurrent = true
	d.current = entry
	game := entry.Game
	analysis := entry.Analysis

	if d.titleLabel != nil {
		d.titleLabel.SetText(game.Name)
	}
	if d.titleButton != nil {
		d.titleButton.SetVisible(true)
	}
	if d.headerActions != nil {
		d.headerActions.SetVisible(true)
	}

	// Load per-game config (or default when unconfigured).
	cfg := config.DefaultGameConfig(game.AppID)
	if d.actions.LoadConfig != nil {
		if loaded, _, err := d.actions.LoadConfig(game.AppID); err == nil {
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

	if d.actions.SaveConfig != nil {
		if err := d.actions.SaveConfig(cfg); err != nil {
			d.toast("Failed to save config: " + err.Error())
		}
	}
	d.refreshPreview()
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
	if effectiveCfg.Mods.RenoDX && effectiveCfg.Mods.RenoDXAddon == "" && d.current.RenoDX != nil {
		effectiveCfg.Mods.RenoDXAddon = d.current.RenoDX.AddonName
	}
	plan := planner.Build(effectiveCfg, d.current.Analysis)
	d.preview.renderPlan(plan)

	if d.btnReset != nil {
		d.btnReset.SetSensitive(!d.currentCfg.IsDefault())
	}
	if d.modOps != nil {
		d.modOps.syncState(plan)
	}
}

func (d *Detail) currentState() (GameEntry, config.GameConfig, bool) {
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
	d.preview.renderHookStatus(d.current.Game.LaunchOptions)

	if d.btnAutoHook != nil {
		canAutoHook := (d.current.Game.LocalConfigPath != "" || d.current.Game.SteamRoot != "") &&
			!steam.IsHooked(d.current.Game.LaunchOptions)
		d.btnAutoHook.SetSensitive(canAutoHook)
	}
}

func (d *Detail) renderHero(entry GameEntry) {
	game := entry.Game

	heroPath := game.Artwork.Hero
	if heroPath == "" {
		heroPath = game.Artwork.Capsule
	}
	logoPath := game.Artwork.Logo

	needHeroAsync := false
	if d.heroPicture != nil {
		d.heroPicture.SetAlternativeText(game.Name + " artwork")
		if heroPath == "" {
			d.heroPicture.SetPaintable((*gdk.PaintableBase)(nil))
		} else if cached, ok := d.heroes.get(heroPath); ok {
			if cached.texture != nil {
				d.heroPicture.SetPaintable(cached.texture)
			} else {
				d.heroPicture.SetFilename(heroPath)
			}
		} else {
			d.heroPicture.SetPaintable((*gdk.PaintableBase)(nil))
			needHeroAsync = true
		}
	}

	needLogoAsync := false
	if logoPath != "" && d.heroLogo != nil && d.heroLogoWrap != nil {
		d.heroLogo.SetAlternativeText(game.Name + " logo")
		if cached, ok := d.logos.get(logoPath); ok {
			d.applyCachedLogo(logoPath, cached)
		} else {
			d.heroLogo.SetPaintable((*gdk.PaintableBase)(nil))
			d.heroLogoWrap.SetVisible(false)
			if d.heroTitle != nil {
				d.heroTitle.SetText(game.Name)
				d.heroTitle.SetVisible(true)
			}
			needLogoAsync = true
		}
	} else {
		if d.heroLogo != nil {
			d.heroLogo.SetPaintable((*gdk.PaintableBase)(nil))
		}
		if d.heroLogoWrap != nil {
			d.heroLogoWrap.SetVisible(false)
		}
		if d.heroTitle != nil {
			d.heroTitle.SetText(game.Name)
			d.heroTitle.SetVisible(true)
		}
	}

	d.artMu.Lock()
	d.artGen++
	gen := d.artGen
	d.pendingArt = nil
	d.artMu.Unlock()

	if needHeroAsync || needLogoAsync {
		appID := game.AppID
		ctx := d.appCtx
		if ctx == nil {
			ctx = context.Background()
		}
		go func() {
			var res heroArtResult
			res.gen = gen
			res.appID = appID
			if needHeroAsync && ctx.Err() == nil {
				res.heroPath = heroPath
				res.heroImg = decodeImageRGBA(heroPath)
			}
			if needLogoAsync && ctx.Err() == nil {
				res.logoPath = logoPath
				res.logoImg = decodeTrimmedLogo(logoPath)
			}
			if ctx.Err() != nil {
				return
			}
			d.artMu.Lock()
			if gen != d.artGen {
				d.artMu.Unlock()
				return
			}
			d.pendingArt = &res
			d.artMu.Unlock()
			glib.IdleAdd(&d.onHeroArtReady, 0)
		}()
	}

	d.populateHeroBadges(entry)
}

func (d *Detail) applyCachedLogo(logoPath string, cached cachedLogo) {
	if cached.texture != nil {
		if d.heroLogoSpacer != nil {
			d.heroLogoSpacer.SetSizeRequest(cached.dispW, cached.dispH)
		}
		d.heroLogo.SetPaintable(cached.texture)
	} else {
		if d.heroLogoSpacer != nil {
			d.heroLogoSpacer.SetSizeRequest(heroLogoMaxWidth, heroLogoMaxHeight)
		}
		d.heroLogo.SetFilename(logoPath)
	}
	d.heroLogoWrap.SetVisible(true)
	if d.heroTitle != nil {
		d.heroTitle.SetVisible(false)
	}
}

func (d *Detail) applyPendingHeroArt() {
	d.artMu.Lock()
	res := d.pendingArt
	d.pendingArt = nil
	curGen := d.artGen
	d.artMu.Unlock()

	if res == nil || res.gen != curGen || !d.hasCurrent || d.current.Game.AppID != res.appID {
		return
	}

	if res.heroPath != "" && d.heroPicture != nil {
		if tex := buildMemoryTexture(res.heroImg); tex != nil {
			d.heroes.put(res.heroPath, cachedTexture{texture: tex})
			d.heroPicture.SetPaintable(tex)
		} else {
			d.heroes.put(res.heroPath, cachedTexture{failed: true})
			d.heroPicture.SetFilename(res.heroPath)
		}
	}

	if res.logoPath != "" && d.heroLogo != nil && d.heroLogoWrap != nil {
		if tex := buildMemoryTexture(res.logoImg); tex != nil {
			entry := cachedLogo{
				texture: tex,
				dispW:   res.logoImg.dispW,
				dispH:   res.logoImg.dispH,
			}
			d.logos.put(res.logoPath, entry)
			d.applyCachedLogo(res.logoPath, entry)
		} else {
			entry := cachedLogo{failed: true}
			d.logos.put(res.logoPath, entry)
			d.applyCachedLogo(res.logoPath, entry)
		}
	}
}

func (d *Detail) populateHeroBadges(entry GameEntry) {
	if d.heroBadges == nil {
		return
	}
	d.heroBadges.RemoveAll()

	addPill := func(text string) {
		lbl := gtk.NewLabel(text)
		lbl.AddCssClass("caption")
		lbl.AddCssClass("hero-pill")
		d.heroBadges.Append(&lbl.Widget)
	}

	if entry.Analysis.IsNativeLinux {
		addPill("Native Linux")
	} else if entry.Analysis.Arch != "" && entry.Analysis.Arch != inspect.ArchUnknown {
		addPill(string(entry.Analysis.Arch))
	}

	if len(entry.Analysis.GraphicsAPIs) > 0 {
		lbl := gtk.NewLabel(string(entry.Analysis.GraphicsAPIs[0]))
		lbl.AddCssClass("caption")
		lbl.AddCssClass("hero-pill")
		if len(entry.Analysis.GraphicsAPIs) > 1 {
			lbl.SetTooltipText("Detected APIs: " + joinAPINames(entry.Analysis.GraphicsAPIs))
		}
		d.heroBadges.Append(&lbl.Widget)
	}

	if entry.Analysis.Engine != "" && entry.Analysis.Engine != inspect.EngineUnknown {
		addPill(string(entry.Analysis.Engine))
	}

	if entry.Game.ProtonVersion != "" {
		addPill("Proton " + entry.Game.ProtonVersion)
	}

	if entry.RenoDX != nil {
		pillText := "RenoDX"
		tooltip := "RenoDX addon available: " + entry.RenoDX.AddonName
		if entry.RenoDX.Generic {
			pillText = "RenoDX (Generic)"
			engineLabel := entry.RenoDX.GameName
			if engineLabel == "" {
				engineLabel = "Engine"
			}
			tooltip = fmt.Sprintf("Generic %s fallback: %s", engineLabel, entry.RenoDX.AddonName)
		}
		lbl := gtk.NewLabel(pillText)
		lbl.AddCssClass("caption")
		lbl.AddCssClass("hero-pill-accent")
		lbl.SetTooltipText(tooltip)
		d.heroBadges.Append(&lbl.Widget)
	}

	for _, ac := range entry.Analysis.AntiCheat {
		pill := gtk.NewBox(gtk.OrientationHorizontalValue, 5)
		pill.SetValign(gtk.AlignCenterValue)
		pill.AddCssClass("hero-pill-warning")
		pill.SetTooltipText(fmt.Sprintf(
			"Anti-cheat detected (%s): DLL injection may be blocked or trigger bans",
			ac,
		))

		icon := gtk.NewImageFromIconName("dialog-warning-symbolic")
		icon.SetPixelSize(13)
		icon.SetValign(gtk.AlignCenterValue)
		pill.Append(&icon.Widget)

		lbl := gtk.NewLabel(string(ac))
		lbl.AddCssClass("caption")
		pill.Append(&lbl.Widget)

		d.heroBadges.Append(&pill.Widget)
	}
}

func clearBoxChildren(box *gtk.Box) {
	for {
		child := box.GetFirstChild()
		if child == nil {
			break
		}
		box.Remove(child)
	}
}
