package ui

import (
	"context"
	"fmt"
	"slices"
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
	btnRefreshCatalog    *gtk.Button
	btnClearCache        *gtk.Button
	btnOpenCacheDir      *gtk.Button
	rowCacheSummary      *adw.ActionRow
	rowCacheFiles        *adw.ExpanderRow

	rowShadersLocation *adw.ActionRow
	btnOpenShadersDir  *gtk.Button
	btnUpdateShaders   *gtk.Button
	btnRefreshShaders  *gtk.Button
	shadersSearch      *gtk.SearchEntry
	shadersStack       *gtk.Stack
	shadersList        *gtk.ListBox
	shadersEmpty       *adw.StatusPage

	populating       bool
	current          config.Preferences
	currentCatalog   catalog.Index
	currentCache     fetch.CacheSummary
	cacheDir         string
	shadersDir       string
	installedShaders []fetch.InstalledShaderPack
	shaderItems      []shaderDisplayItem
	shaderRows       []*adw.ActionRow
	reshadeValues    []string
	optiValues       []string
	cacheRows        []*adw.ActionRow

	refreshing       bool
	refreshSlot      asyncSlot[catalogRefreshResult]
	cacheBusy        bool
	cacheSlot        asyncSlot[cacheOpResult]
	shaderBusy       bool
	shaderBusyPackID string
	shaderOpSlot     asyncSlot[shaderOpResult]

	// Retained GTK/GObject callbacks and confirmation dialogs.
	cbRefreshClicked          func(gtk.Button)
	cbClearClicked            func(gtk.Button)
	cbOpenCacheClicked        func(gtk.Button)
	cbWindowControlsNotify    func(gobject.Object, uintptr)
	cbReShadeNotify           func(gobject.Object, uintptr)
	cbOptiNotify              func(gobject.Object, uintptr)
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
	p.btnRefreshCatalog = getButton(builder, "btn_refresh_catalog")
	p.btnClearCache = getButton(builder, "btn_clear_cache")
	p.btnOpenCacheDir = getButton(builder, "btn_open_cache_dir")
	p.rowCacheSummary = getActionRow(builder, "row_cache_summary")
	p.rowCacheFiles = getExpanderRow(builder, "row_cache_files")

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
		p.cbWindowControlsNotify = func(_ gobject.Object, pspecPtr uintptr) {
			if p.populating || pspecPtr == 0 {
				return
			}
			pspec := gobject.ParamSpecNewFromInternalPtr(pspecPtr)
			if pspec == nil || pspec.GetName() != "active" {
				return
			}
			p.saveSelection()
		}
		p.rowWindowControls.ConnectNotify(&p.cbWindowControlsNotify)
	}

	if p.rowReShadeVersion != nil {
		p.cbReShadeNotify = func(_ gobject.Object, pspecPtr uintptr) {
			if p.populating || pspecPtr == 0 {
				return
			}
			pspec := gobject.ParamSpecNewFromInternalPtr(pspecPtr)
			if pspec == nil || pspec.GetName() != "selected" {
				return
			}
			p.saveSelection()
		}
		p.rowReShadeVersion.ConnectNotify(&p.cbReShadeNotify)
	}

	if p.rowOptiScalerVersion != nil {
		p.cbOptiNotify = func(_ gobject.Object, pspecPtr uintptr) {
			if p.populating || pspecPtr == 0 {
				return
			}
			pspec := gobject.ParamSpecNewFromInternalPtr(pspecPtr)
			if pspec == nil || pspec.GetName() != "selected" {
				return
			}
			p.saveSelection()
		}
		p.rowOptiScalerVersion.ConnectNotify(&p.cbOptiNotify)
	}
}

func (p *PreferencesDialog) Present() {
	p.PresentPage("general")
}

func (p *PreferencesDialog) PresentPage(pageName string) {
	if p.dialog == nil || p.parentWindow == nil {
		return
	}

	if p.actions.LoadPreferences != nil {
		if cfg, err := p.actions.LoadPreferences(); err == nil {
			p.current = cfg
		}
	}
	if p.actions.LoadCatalog != nil {
		if idx, err := p.actions.LoadCatalog(); err == nil {
			p.currentCatalog = idx
		}
	}
	p.reloadCacheAndVersions()
	p.reloadShaders()
	if pageName != "" {
		p.dialog.SetVisiblePageName(pageName)
	}
	if !isDialogPresented(&p.dialog.Widget) {
		p.dialog.Present(&p.parentWindow.Widget)
	}

	needRefresh := len(p.currentCatalog.ReShade) == 0 && len(p.currentCatalog.OptiScaler) == 0 && !p.currentCatalog.HasRenoDXData()
	if pageName == "shaders" && !p.currentCatalog.HasShaderPacksData() {
		needRefresh = true
	}
	if needRefresh {
		p.startCatalogRefresh(false)
	}
}

func (p *PreferencesDialog) reloadCacheAndVersions() {
	p.renderControls()
	p.renderCache()
	p.startInspectCache()
}

func (p *PreferencesDialog) startInspectCache() {
	if p.cacheBusy || p.actions.InspectCache == nil {
		return
	}
	gen := p.cacheSlot.nextGen()
	ctx := p.appCtx
	if ctx == nil {
		ctx = context.Background()
	}
	go func() {
		summary, err := p.actions.InspectCache()
		if ctx.Err() != nil {
			return
		}
		p.cacheSlot.deliver(gen, cacheOpResult{
			wasClear: false,
			summary:  summary,
			hasSum:   err == nil,
			err:      err,
		})
	}()
}

func (p *PreferencesDialog) startClearCache() {
	if p.cacheBusy || p.actions.ClearCache == nil {
		return
	}
	p.cacheBusy = true
	if p.btnClearCache != nil {
		p.btnClearCache.SetSensitive(false)
	}
	gen := p.cacheSlot.nextGen()
	ctx := p.appCtx
	if ctx == nil {
		ctx = context.Background()
	}
	go func() {
		removed, err := p.actions.ClearCache()
		if ctx.Err() != nil {
			return
		}
		var (
			summary fetch.CacheSummary
			hasSum  bool
		)
		if err == nil && p.actions.InspectCache != nil {
			if s, iErr := p.actions.InspectCache(); iErr == nil {
				summary = s
				hasSum = true
			}
		}
		p.cacheSlot.deliver(gen, cacheOpResult{
			wasClear: true,
			removed:  removed,
			summary:  summary,
			hasSum:   hasSum,
			err:      err,
		})
	}()
}

func (p *PreferencesDialog) handlePendingCacheOp(res cacheOpResult) {
	if res.wasClear {
		p.cacheBusy = false
	}
	if res.err != nil {
		if res.wasClear {
			p.toast("Failed to clear cache: " + res.err.Error())
		}
		p.renderCache()
		return
	}
	if res.hasSum {
		p.currentCache = res.summary
		p.renderControls()
		p.renderCache()
	}
	if res.wasClear {
		if res.removed == 0 {
			p.toast("Download cache is already empty")
		} else if res.removed == 1 {
			p.toast("Cleared 1 cached download")
		} else {
			p.toast(fmt.Sprintf("Cleared %d cached downloads", res.removed))
		}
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
		p.rowReShadeVersion.SetModel(gtk.NewStringList(rsLabels))
		p.rowReShadeVersion.SetSelected(findVersionIndex(rsVals, p.current.ReShadeVersion))
	}

	optiLabels, optiVals := buildVersionOptions(p.currentCatalog.OptiScaler, p.currentCache.OptiScalerVersions, p.current.OptiScalerVersion)
	p.optiValues = optiVals
	if p.rowOptiScalerVersion != nil {
		p.rowOptiScalerVersion.SetModel(gtk.NewStringList(optiLabels))
		p.rowOptiScalerVersion.SetSelected(findVersionIndex(optiVals, p.current.OptiScalerVersion))
	}
}

func (p *PreferencesDialog) renderCache() {
	summary := p.currentCache

	if p.btnClearCache != nil {
		p.btnClearCache.SetSensitive(!p.cacheBusy && len(summary.Files) > 0 && p.actions.ClearCache != nil)
	}

	p.cacheDir = strings.TrimSpace(summary.Dir)
	if p.btnOpenCacheDir != nil {
		p.btnOpenCacheDir.SetSensitive(p.actions.OpenPath != nil && p.cacheDir != "")
	}

	if p.rowCacheSummary != nil {
		dir := p.cacheDir
		if dir == "" {
			dir = "~/.cache/solas/downloads"
		}
		p.rowCacheSummary.SetSubtitle(dir)
	}

	if p.rowCacheFiles == nil {
		return
	}

	for _, r := range p.cacheRows {
		p.rowCacheFiles.Remove(&r.Widget)
	}
	p.cacheRows = p.cacheRows[:0]

	if len(summary.Files) == 0 {
		p.rowCacheFiles.SetSubtitle("No cached downloads")
		p.rowCacheFiles.SetSensitive(false)
		p.rowCacheFiles.SetExpanded(false)
		return
	}

	p.rowCacheFiles.SetSensitive(true)
	if len(summary.Files) == 1 {
		p.rowCacheFiles.SetSubtitle(fmt.Sprintf("1 cached file (%s)", formatBytes(summary.TotalBytes)))
	} else {
		p.rowCacheFiles.SetSubtitle(fmt.Sprintf("%d cached files (%s)", len(summary.Files), formatBytes(summary.TotalBytes)))
	}

	for _, f := range summary.Files {
		row := adw.NewActionRow()
		row.SetUseMarkup(false)
		row.SetTitle(f.Name)
		sub := formatBytes(f.Size)
		if f.Kind != "" && f.Kind != "Other" {
			sub = fmt.Sprintf("%s (%s)", f.Kind, sub)
		}
		row.SetSubtitle(sub)
		p.rowCacheFiles.AddRow(&row.Widget)
		p.cacheRows = append(p.cacheRows, row)
	}
}

func (p *PreferencesDialog) saveSelection() {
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
	if p.onPreferencesChanged != nil {
		p.onPreferencesChanged(p.current)
	}
	if p.actions.SavePreferences != nil {
		if err := p.actions.SavePreferences(p.current); err != nil {
			p.toast("Failed to save preferences: " + err.Error())
		}
	}
}

func (p *PreferencesDialog) startCatalogRefresh(notify bool) {
	if p.actions.RefreshCatalog == nil {
		return
	}

	if p.refreshing {
		return
	}
	p.refreshing = true
	gen := p.refreshSlot.nextGen()

	if p.btnRefreshCatalog != nil {
		p.btnRefreshCatalog.SetSensitive(false)
		p.btnRefreshCatalog.SetLabel("Checking…")
	}
	if p.btnRefreshShaders != nil {
		p.btnRefreshShaders.SetSensitive(false)
	}
	p.applyShaderFilter()

	ctx := p.appCtx
	if ctx == nil {
		ctx = context.Background()
	}

	go func() {
		idx, err := p.actions.RefreshCatalog(ctx)
		if ctx.Err() != nil {
			return
		}

		p.refreshSlot.deliver(gen, catalogRefreshResult{
			idx:    idx,
			err:    err,
			notify: notify,
		})
	}()
}

func (p *PreferencesDialog) handlePendingRefresh(res catalogRefreshResult) {
	p.refreshing = false

	if p.btnRefreshCatalog != nil {
		p.btnRefreshCatalog.SetSensitive(true)
		p.btnRefreshCatalog.SetLabel("Check for _Updates")
	}
	if p.btnRefreshShaders != nil {
		p.btnRefreshShaders.SetSensitive(true)
	}

	if len(res.idx.ReShade) > 0 || len(res.idx.OptiScaler) > 0 || res.idx.HasRenoDXData() || res.idx.HasShaderPacksData() {
		p.currentCatalog = res.idx
		p.renderControls()
		p.renderShaders()
		if p.onCatalogUpdated != nil {
			p.onCatalogUpdated(res.idx)
		}
	} else {
		p.applyShaderFilter()
	}

	if res.err != nil {
		if res.notify {
			if p.showErrorOn != nil && p.dialog != nil {
				p.showErrorOn(&p.dialog.Widget, "Update Check Failed", "Could not refresh release information.", res.err.Error())
			} else {
				p.toast("Update check failed: " + res.err.Error())
			}
		}
	} else if res.notify {
		p.toast("Release list updated")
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

func buildVersionOptions(releases []catalog.Release, cached []string, selected string) (labels []string, values []string) {
	latestLabel := "Latest"
	if len(releases) > 0 {
		latestLabel = fmt.Sprintf("Latest (%s)", releases[0].Version)
	} else if len(cached) > 0 {
		latestLabel = fmt.Sprintf("Latest (cached %s)", cached[0])
	}

	labels = append(labels, latestLabel)
	values = append(values, "")

	seen := make(map[string]struct{})
	addVersion := func(v string, prerelease bool) {
		if v == "" {
			return
		}
		if _, dup := seen[v]; dup {
			return
		}
		seen[v] = struct{}{}

		lbl := v
		if prerelease {
			lbl += " (pre)"
		}
		if slices.Contains(cached, v) {
			lbl += " (cached)"
		}
		labels = append(labels, lbl)
		values = append(values, v)
	}

	for _, r := range releases {
		addVersion(r.Version, r.Prerelease)
	}
	for _, v := range cached {
		addVersion(v, false)
	}
	if selected != "" {
		addVersion(selected, false)
	}
	return labels, values
}

func findVersionIndex(values []string, target string) uint32 {
	for i, v := range values {
		if v == target {
			return uint32(i)
		}
	}
	return 0
}

func formatBytes(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	default:
		return fmt.Sprintf("%d B", n)
	}
}
