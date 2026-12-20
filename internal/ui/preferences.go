package ui

import (
	"context"
	"log/slog"
	"strings"

	"codeberg.org/puregotk/puregotk/v4/adw"
	"codeberg.org/puregotk/puregotk/v4/gobject"
	"codeberg.org/puregotk/puregotk/v4/gtk"
	"github.com/phergul/solas/internal/catalog"
	"github.com/phergul/solas/internal/config"
	"github.com/phergul/solas/internal/fetch"
)

type catalogRefreshResult struct {
	idx    catalog.Index
	err    error
	notify bool
}

type cacheOpResult struct {
	wasClear bool
	removed  int
	summary  fetch.CacheSummary
	hasSum   bool
	err      error
}

type prefsOpenResult struct {
	pageName         string
	prefs            config.Preferences
	hasPrefs         bool
	catalog          catalog.Index
	hasCatalog       bool
	cache            fetch.CacheSummary
	hasCache         bool
	shadersDir       string
	installedShaders []fetch.InstalledShaderPack
	hasShaders       bool
}

// PreferencesDialog owns the Preferences modal for appearance, mod versions, and cache management.
type PreferencesDialog struct {
	parentWindow         *adw.ApplicationWindow
	dialog               *adw.PreferencesDialog
	appCtx               context.Context
	actions              Actions
	notifyToast          func(string)
	showErrorOn          func(parent *gtk.Widget, heading, summary, details string)
	onPreferencesChanged func(config.Preferences)
	onCatalogUpdated     func(catalog.Index)
	onShadersChanged     func([]fetch.InstalledShaderPack)

	rowWindowControls    *adw.SwitchRow
	rowReShadeVersion    *adw.ComboRow
	rowOptiScalerVersion *adw.ComboRow
	rowSpecialKVersion   *adw.ComboRow
	btnRefreshCatalog    *gtk.Button
	refreshCatalogStack  *gtk.Stack
	btnClearCache        *gtk.Button
	btnOpenCacheDir      *gtk.Button
	rowCacheSummary      *adw.ActionRow
	rowCacheFiles        *adw.ExpanderRow

	rowShadersLocation  *adw.ActionRow
	btnOpenShadersDir   *gtk.Button
	btnUpdateShaders    *gtk.Button
	btnRefreshShaders   *gtk.Button
	refreshShadersStack *gtk.Stack
	shadersSearch       *gtk.SearchEntry
	shadersStack        *gtk.Stack
	shadersList         *gtk.ListBox
	shadersEmpty        *adw.StatusPage
	shaderProgress      *progressView

	populating       bool
	current          config.Preferences
	currentCatalog   catalog.Index
	currentCache     fetch.CacheSummary
	cacheDir         string
	shadersDir       string
	installedShaders []fetch.InstalledShaderPack
	shaderItems      []shaderDisplayItem
	shaderRows       []shaderRowWidget
	reshadeValues    []string
	optiValues       []string
	specialKValues   []string
	cacheRows        []*adw.ActionRow

	openLoading        bool
	dirtySinceOpen     bool
	everOpened         bool
	openSlot           asyncSlot[prefsOpenResult]
	refreshing         bool
	refreshSlot        asyncSlot[catalogRefreshResult]
	cacheBusy          bool
	cacheSlot          asyncSlot[cacheOpResult]
	shaderBusy         bool
	shaderBusyPackID   string
	shaderOpSlot       asyncSlot[shaderOpResult]
	shaderProgressSlot asyncSlot[fetch.Progress]

	// Retained GTK/GObject callbacks and confirmation dialogs.
	cbRefreshClicked          func(gtk.Button)
	cbClearClicked            func(gtk.Button)
	cbOpenCacheClicked        func(gtk.Button)
	notifyCallbacks           []*func(gobject.Object, uintptr)
	cbOpenShadersClicked      func(gtk.Button)
	cbUpdateShadersClicked    func(gtk.Button)
	cbRefreshShadersClicked   func(gtk.Button)
	cbShadersSearchChanged    func(gtk.SearchEntry)
	shaderRowActions          map[uintptr]shaderRowAction
	shaderRowButtons          map[string]*gtk.Button
	cbShaderRowClicked        func(gtk.Button)
	cbRemoveRequiredResponse  func(adw.AlertDialog, string)
	removeRequiredDialog      *adw.AlertDialog
	pendingRemoveRequiredPack catalog.ShaderPack
}

func newPreferencesDialog(
	builder *gtk.Builder,
	parentWindow *adw.ApplicationWindow,
	appCtx context.Context,
	actions Actions,
	notifyToast func(string),
	showErrorOn func(parent *gtk.Widget, heading, summary, details string),
	onPreferencesChanged func(config.Preferences),
	onCatalogUpdated func(catalog.Index),
	onShadersChanged func([]fetch.InstalledShaderPack),
) *PreferencesDialog {
	p := &PreferencesDialog{
		parentWindow:         parentWindow,
		appCtx:               appCtx,
		actions:              actions,
		notifyToast:          notifyToast,
		showErrorOn:          showErrorOn,
		onPreferencesChanged: onPreferencesChanged,
		onCatalogUpdated:     onCatalogUpdated,
		onShadersChanged:     onShadersChanged,
	}

	if obj := builder.GetObject("preferences_dialog"); obj != nil {
		p.dialog = adw.PreferencesDialogNewFromInternalPtr(obj.GoPointer())
	}
	p.rowWindowControls = getSwitchRow(builder, "row_preferences_window_controls")
	p.rowReShadeVersion = getComboRow(builder, "row_preferences_reshade_version")
	p.rowOptiScalerVersion = getComboRow(builder, "row_preferences_optiscaler_version")
	p.rowSpecialKVersion = getComboRow(builder, "row_preferences_specialk_version")
	p.btnRefreshCatalog = getButton(builder, "btn_refresh_catalog")
	if obj := builder.GetObject("refresh_catalog_stack"); obj != nil {
		p.refreshCatalogStack = gtk.StackNewFromInternalPtr(obj.GoPointer())
	}
	p.btnClearCache = getButton(builder, "btn_clear_cache")
	p.btnOpenCacheDir = getButton(builder, "btn_open_cache_dir")
	p.rowCacheSummary = getActionRow(builder, "row_cache_summary")
	p.rowCacheFiles = getExpanderRow(builder, "row_cache_files")

	p.openSlot.init(p.handlePendingOpen)
	p.refreshSlot.init(p.handlePendingRefresh)
	p.cacheSlot.init(p.handlePendingCacheOp)
	p.initShadersTab(builder)

	p.wireSignals()
	p.wireShaderSignals()
	return p
}

func (p *PreferencesDialog) wireSignals() {
	if p.btnRefreshCatalog != nil {
		p.cbRefreshClicked = func(_ gtk.Button) {
			p.startCatalogRefresh(true)
		}
		p.btnRefreshCatalog.ConnectClicked(&p.cbRefreshClicked)
	}

	if p.btnClearCache != nil {
		p.cbClearClicked = func(_ gtk.Button) {
			p.startClearCache()
		}
		p.btnClearCache.ConnectClicked(&p.cbClearClicked)
	}

	if p.btnOpenCacheDir != nil {
		p.cbOpenCacheClicked = func(_ gtk.Button) {
			if p.actions.OpenPath == nil || p.cacheDir == "" {
				return
			}
			if err := p.actions.OpenPath(p.cacheDir); err != nil {
				p.toast("Failed to open folder: " + err.Error())
			}
		}
		p.btnOpenCacheDir.ConnectClicked(&p.cbOpenCacheClicked)
	}

	if p.rowWindowControls != nil {
		p.notifyCallbacks = append(p.notifyCallbacks, connectPropNotify(&p.rowWindowControls.Object, "active", &p.populating, p.saveSelection))
	}
	if p.rowReShadeVersion != nil {
		p.notifyCallbacks = append(p.notifyCallbacks, connectPropNotify(&p.rowReShadeVersion.Object, "selected", &p.populating, p.saveSelection))
	}
	if p.rowOptiScalerVersion != nil {
		p.notifyCallbacks = append(p.notifyCallbacks, connectPropNotify(&p.rowOptiScalerVersion.Object, "selected", &p.populating, p.saveSelection))
	}
	if p.rowSpecialKVersion != nil {
		p.notifyCallbacks = append(p.notifyCallbacks, connectPropNotify(&p.rowSpecialKVersion.Object, "selected", &p.populating, p.saveSelection))
	}
}

func (p *PreferencesDialog) seedStartupState(msg startupStateMsg) {
	if p.everOpened || p.dirtySinceOpen {
		return
	}
	if msg.hasPrefs {
		p.current = msg.prefs
	}
	if msg.hasCatalog {
		p.currentCatalog = msg.catalog
	}
	if msg.hasShaders {
		p.installedShaders = msg.shaders
	}
}

func (p *PreferencesDialog) Present() {
	p.PresentPage("general")
}

func (p *PreferencesDialog) PresentPage(pageName string) {
	if p.dialog == nil || p.parentWindow == nil {
		return
	}

	p.everOpened = true
	p.dirtySinceOpen = false
	p.openLoading = true

	if pageName != "" {
		p.dialog.SetVisiblePageName(pageName)
	}
	if !isDialogPresented(&p.dialog.Widget) {
		p.dialog.Present(&p.parentWindow.Widget)
	}

	inspectCache := !p.cacheBusy && p.actions.InspectCache != nil
	listShaders := !p.shaderBusy && p.actions.ListInstalledShaders != nil
	gen := p.openSlot.nextGen()
	ctx := p.appCtx
	if ctx == nil {
		ctx = context.Background()
	}

	go func() {
		res := prefsOpenResult{pageName: pageName}
		if p.actions.LoadPreferences != nil {
			if cfg, err := p.actions.LoadPreferences(); err != nil {
				slog.Warn("failed to load preferences", "err", err)
			} else {
				res.prefs = cfg
				res.hasPrefs = true
			}
		}
		if ctx.Err() != nil {
			return
		}
		if p.actions.LoadCatalog != nil {
			if idx, err := p.actions.LoadCatalog(); err != nil {
				slog.Warn("failed to load catalog", "err", err)
			} else {
				res.catalog = idx
				res.hasCatalog = true
			}
		}
		if ctx.Err() != nil {
			return
		}
		if inspectCache {
			if summary, err := p.actions.InspectCache(); err != nil {
				slog.Warn("failed to inspect download cache", "err", err)
			} else {
				res.cache = summary
				res.hasCache = true
			}
		}
		if ctx.Err() != nil {
			return
		}
		if p.actions.ShadersDir != nil {
			res.shadersDir = strings.TrimSpace(p.actions.ShadersDir())
		}
		if listShaders {
			if installed, err := p.actions.ListInstalledShaders(); err != nil {
				slog.Warn("failed to list installed shader packs", "err", err)
			} else {
				res.installedShaders = installed
				res.hasShaders = true
			}
		}
		if ctx.Err() != nil {
			return
		}
		p.openSlot.deliver(gen, res)
	}()
}

func (p *PreferencesDialog) handlePendingOpen(res prefsOpenResult) {
	p.openLoading = false
	if res.hasPrefs && !p.dirtySinceOpen {
		p.current = res.prefs
	}
	if res.hasCatalog && !p.refreshing {
		p.currentCatalog = res.catalog
	}
	if res.hasCache && !p.cacheBusy {
		p.currentCache = res.cache
	}
	if res.shadersDir != "" {
		p.shadersDir = res.shadersDir
	}
	if res.hasShaders && !p.shaderBusy {
		p.installedShaders = res.installedShaders
	}

	p.renderControls()
	p.renderCache()
	p.renderShaders()

	needRefresh := len(p.currentCatalog.ReShade) == 0 && len(p.currentCatalog.OptiScaler) == 0 && len(p.currentCatalog.SpecialK) == 0 && !p.currentCatalog.HasRenoDXData() && !p.currentCatalog.HasLumaData()
	if res.pageName == "shaders" && !p.currentCatalog.HasShaderPacksData() {
		needRefresh = true
	}
	if needRefresh {
		p.startCatalogRefresh(false)
	}
}

func (p *PreferencesDialog) renderControls() {
	p.populating = true
	defer func() { p.populating = false }()

	if p.rowWindowControls != nil {
		p.rowWindowControls.SetActive(!p.current.HideWindowControls)
	}

	rsLabels, rsVals := buildVersionOptions(p.currentCatalog.ReShade, p.currentCache.ReShadeVersions, p.current.ReShadeVersion)
	p.reshadeValues = rsVals
	if p.rowReShadeVersion != nil {
		setComboStringList(p.rowReShadeVersion, rsLabels)
		p.rowReShadeVersion.SetSelected(findVersionIndex(rsVals, p.current.ReShadeVersion))
	}

	optiLabels, optiVals := buildVersionOptions(p.currentCatalog.OptiScaler, p.currentCache.OptiScalerVersions, p.current.OptiScalerVersion)
	p.optiValues = optiVals
	if p.rowOptiScalerVersion != nil {
		setComboStringList(p.rowOptiScalerVersion, optiLabels)
		p.rowOptiScalerVersion.SetSelected(findVersionIndex(optiVals, p.current.OptiScalerVersion))
	}

	skLabels, skVals := buildVersionOptions(p.currentCatalog.SpecialK, p.currentCache.SpecialKVersions, p.current.SpecialKVersion)
	p.specialKValues = skVals
	if p.rowSpecialKVersion != nil {
		setComboStringList(p.rowSpecialKVersion, skLabels)
		p.rowSpecialKVersion.SetSelected(findVersionIndex(skVals, p.current.SpecialKVersion))
	}
}

func (p *PreferencesDialog) saveSelection() {
	p.dirtySinceOpen = true
	if p.rowWindowControls != nil {
		p.current.HideWindowControls = !p.rowWindowControls.GetActive()
	}
	if p.rowReShadeVersion != nil {
		idx := int(p.rowReShadeVersion.GetSelected())
		if idx >= 0 && idx < len(p.reshadeValues) {
			p.current.ReShadeVersion = p.reshadeValues[idx]
		}
	}
	if p.rowOptiScalerVersion != nil {
		idx := int(p.rowOptiScalerVersion.GetSelected())
		if idx >= 0 && idx < len(p.optiValues) {
			p.current.OptiScalerVersion = p.optiValues[idx]
		}
	}
	if p.rowSpecialKVersion != nil {
		idx := int(p.rowSpecialKVersion.GetSelected())
		if idx >= 0 && idx < len(p.specialKValues) {
			p.current.SpecialKVersion = p.specialKValues[idx]
		}
	}
	if p.onPreferencesChanged != nil {
		p.onPreferencesChanged(p.current)
	}
	if p.actions.SavePreferences != nil {
		if err := p.actions.SavePreferences(p.current); err != nil {
			p.toast("Failed to save preferences: " + err.Error())
		}
	}
}

func (p *PreferencesDialog) toast(msg string) {
	if msg == "" {
		return
	}
	if p.dialog != nil {
		p.dialog.AddToast(adw.NewToast(msg))
		return
	}
	if p.notifyToast != nil {
		p.notifyToast(msg)
	}
}
