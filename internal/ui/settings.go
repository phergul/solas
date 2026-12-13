package ui

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"

	"codeberg.org/puregotk/puregotk/v4/adw"
	"codeberg.org/puregotk/puregotk/v4/glib"
	"codeberg.org/puregotk/puregotk/v4/gobject"
	"codeberg.org/puregotk/puregotk/v4/gtk"
	"github.com/phergul/solas/internal/catalog"
	"github.com/phergul/solas/internal/config"
	"github.com/phergul/solas/internal/fetch"
)

type catalogRefreshResult struct {
	gen    uint64
	idx    catalog.Index
	err    error
	notify bool
}

// SettingsDialog owns the Preferences modal for mod version selection and cache management.
type SettingsDialog struct {
	parentWindow     *adw.ApplicationWindow
	dialog           *adw.PreferencesDialog
	appCtx           context.Context
	actions          Actions
	notifyToast      func(string)
	onCatalogUpdated func(catalog.Index)

	rowReShadeVersion    *adw.ComboRow
	rowOptiScalerVersion *adw.ComboRow
	btnRefreshCatalog    *gtk.Button
	btnClearCache        *gtk.Button
	btnOpenCacheDir      *gtk.Button
	rowCacheSummary      *adw.ActionRow
	rowCacheFiles        *adw.ExpanderRow

	populating     bool
	current        config.AppSettings
	currentCatalog catalog.Index
	currentCache   fetch.CacheSummary
	cacheDir       string
	reshadeValues  []string
	optiValues     []string
	cacheRows      []*adw.ActionRow

	refreshMu      sync.Mutex
	refreshGen     uint64
	refreshing     bool
	pendingRefresh *catalogRefreshResult

	// Retained GTK/GObject/GLib callbacks.
	cbRefreshClicked   func(gtk.Button)
	cbClearClicked     func(gtk.Button)
	cbOpenCacheClicked func(gtk.Button)
	cbReShadeNotify    func(gobject.Object, uintptr)
	cbOptiNotify       func(gobject.Object, uintptr)
	onRefreshFinished  glib.SourceFunc
}

func newSettingsDialog(
	builder *gtk.Builder,
	parentWindow *adw.ApplicationWindow,
	appCtx context.Context,
	actions Actions,
	notifyToast func(string),
	onCatalogUpdated func(catalog.Index),
) *SettingsDialog {
	s := &SettingsDialog{
		parentWindow:     parentWindow,
		appCtx:           appCtx,
		actions:          actions,
		notifyToast:      notifyToast,
		onCatalogUpdated: onCatalogUpdated,
	}

	if obj := builder.GetObject("settings_dialog"); obj != nil {
		s.dialog = adw.PreferencesDialogNewFromInternalPtr(obj.GoPointer())
	}
	s.rowReShadeVersion = getComboRow(builder, "row_settings_reshade_version")
	s.rowOptiScalerVersion = getComboRow(builder, "row_settings_optiscaler_version")
	s.btnRefreshCatalog = getButton(builder, "btn_refresh_catalog")
	s.btnClearCache = getButton(builder, "btn_clear_cache")
	s.btnOpenCacheDir = getButton(builder, "btn_open_cache_dir")
	s.rowCacheSummary = getActionRow(builder, "row_cache_summary")
	s.rowCacheFiles = getExpanderRow(builder, "row_cache_files")

	s.onRefreshFinished = func(_ uintptr) bool {
		s.handlePendingRefresh()
		return glib.SOURCE_REMOVE
	}

	s.wireSignals()
	return s
}

func (s *SettingsDialog) wireSignals() {
	if s.btnRefreshCatalog != nil {
		s.cbRefreshClicked = func(_ gtk.Button) {
			s.startCatalogRefresh(true)
		}
		s.btnRefreshCatalog.ConnectClicked(&s.cbRefreshClicked)
	}

	if s.btnClearCache != nil {
		s.cbClearClicked = func(_ gtk.Button) {
			if s.actions.ClearCache == nil {
				return
			}
			removed, err := s.actions.ClearCache()
			if err != nil {
				s.toast("Failed to clear cache: " + err.Error())
				return
			}
			s.reloadCacheAndVersions()
			if removed == 0 {
				s.toast("Download cache is already empty")
			} else if removed == 1 {
				s.toast("Cleared 1 cached download")
			} else {
				s.toast(fmt.Sprintf("Cleared %d cached downloads", removed))
			}
		}
		s.btnClearCache.ConnectClicked(&s.cbClearClicked)
	}

	if s.btnOpenCacheDir != nil {
		s.cbOpenCacheClicked = func(_ gtk.Button) {
			if s.actions.OpenPath == nil || s.cacheDir == "" {
				return
			}
			if err := s.actions.OpenPath(s.cacheDir); err != nil {
				if s.dialog != nil {
					s.dialog.AddToast(adw.NewToast("Failed to open folder: " + err.Error()))
				} else {
					s.toast("Failed to open folder: " + err.Error())
				}
			}
		}
		s.btnOpenCacheDir.ConnectClicked(&s.cbOpenCacheClicked)
	}

	if s.rowReShadeVersion != nil {
		s.cbReShadeNotify = func(_ gobject.Object, pspecPtr uintptr) {
			if s.populating || pspecPtr == 0 {
				return
			}
			pspec := gobject.ParamSpecNewFromInternalPtr(pspecPtr)
			if pspec == nil || pspec.GetName() != "selected" {
				return
			}
			s.saveSelection()
		}
		s.rowReShadeVersion.ConnectNotify(&s.cbReShadeNotify)
	}

	if s.rowOptiScalerVersion != nil {
		s.cbOptiNotify = func(_ gobject.Object, pspecPtr uintptr) {
			if s.populating || pspecPtr == 0 {
				return
			}
			pspec := gobject.ParamSpecNewFromInternalPtr(pspecPtr)
			if pspec == nil || pspec.GetName() != "selected" {
				return
			}
			s.saveSelection()
		}
		s.rowOptiScalerVersion.ConnectNotify(&s.cbOptiNotify)
	}
}

func (s *SettingsDialog) Present() {
	if s.dialog == nil || s.parentWindow == nil {
		return
	}

	if s.actions.LoadSettings != nil {
		if cfg, err := s.actions.LoadSettings(); err == nil {
			s.current = cfg
		}
	}
	if s.actions.LoadCatalog != nil {
		if idx, err := s.actions.LoadCatalog(); err == nil {
			s.currentCatalog = idx
		}
	}
	s.reloadCacheAndVersions()
	s.dialog.Present(&s.parentWindow.Widget)

	if len(s.currentCatalog.ReShade) == 0 && len(s.currentCatalog.OptiScaler) == 0 && !s.currentCatalog.HasRenoDXData() {
		s.startCatalogRefresh(false)
	}
}

func (s *SettingsDialog) reloadCacheAndVersions() {
	if s.actions.InspectCache != nil {
		if summary, err := s.actions.InspectCache(); err == nil {
			s.currentCache = summary
		}
	}
	s.renderVersions()
	s.renderCache()
}

func (s *SettingsDialog) renderVersions() {
	s.populating = true
	defer func() { s.populating = false }()

	rsLabels, rsVals := buildVersionOptions(s.currentCatalog.ReShade, s.currentCache.ReShadeVersions, s.current.ReShadeVersion)
	s.reshadeValues = rsVals
	if s.rowReShadeVersion != nil {
		s.rowReShadeVersion.SetModel(gtk.NewStringList(rsLabels))
		s.rowReShadeVersion.SetSelected(findVersionIndex(rsVals, s.current.ReShadeVersion))
	}

	optiLabels, optiVals := buildVersionOptions(s.currentCatalog.OptiScaler, s.currentCache.OptiScalerVersions, s.current.OptiScalerVersion)
	s.optiValues = optiVals
	if s.rowOptiScalerVersion != nil {
		s.rowOptiScalerVersion.SetModel(gtk.NewStringList(optiLabels))
		s.rowOptiScalerVersion.SetSelected(findVersionIndex(optiVals, s.current.OptiScalerVersion))
	}
}

func (s *SettingsDialog) renderCache() {
	summary := s.currentCache

	if s.btnClearCache != nil {
		s.btnClearCache.SetSensitive(len(summary.Files) > 0 && s.actions.ClearCache != nil)
	}

	s.cacheDir = strings.TrimSpace(summary.Dir)
	if s.btnOpenCacheDir != nil {
		s.btnOpenCacheDir.SetSensitive(s.actions.OpenPath != nil && s.cacheDir != "")
	}

	if s.rowCacheSummary != nil {
		dir := s.cacheDir
		if dir == "" {
			dir = "~/.cache/solas/downloads"
		}
		s.rowCacheSummary.SetSubtitle(dir)
	}

	if s.rowCacheFiles == nil {
		return
	}

	for _, r := range s.cacheRows {
		s.rowCacheFiles.Remove(&r.Widget)
	}
	s.cacheRows = s.cacheRows[:0]

	if len(summary.Files) == 0 {
		s.rowCacheFiles.SetSubtitle("No cached downloads")
		s.rowCacheFiles.SetSensitive(false)
		s.rowCacheFiles.SetExpanded(false)
		return
	}

	s.rowCacheFiles.SetSensitive(true)
	if len(summary.Files) == 1 {
		s.rowCacheFiles.SetSubtitle(fmt.Sprintf("1 cached file (%s)", formatBytes(summary.TotalBytes)))
	} else {
		s.rowCacheFiles.SetSubtitle(fmt.Sprintf("%d cached files (%s)", len(summary.Files), formatBytes(summary.TotalBytes)))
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
		s.rowCacheFiles.AddRow(&row.Widget)
		s.cacheRows = append(s.cacheRows, row)
	}
}

func (s *SettingsDialog) saveSelection() {
	if s.rowReShadeVersion != nil {
		idx := int(s.rowReShadeVersion.GetSelected())
		if idx >= 0 && idx < len(s.reshadeValues) {
			s.current.ReShadeVersion = s.reshadeValues[idx]
		}
	}
	if s.rowOptiScalerVersion != nil {
		idx := int(s.rowOptiScalerVersion.GetSelected())
		if idx >= 0 && idx < len(s.optiValues) {
			s.current.OptiScalerVersion = s.optiValues[idx]
		}
	}
	if s.actions.SaveSettings != nil {
		if err := s.actions.SaveSettings(s.current); err != nil {
			s.toast("Failed to save preferences: " + err.Error())
		}
	}
}

func (s *SettingsDialog) startCatalogRefresh(notify bool) {
	if s.actions.RefreshCatalog == nil {
		return
	}

	s.refreshMu.Lock()
	if s.refreshing {
		s.refreshMu.Unlock()
		return
	}
	s.refreshing = true
	s.refreshGen++
	gen := s.refreshGen
	s.refreshMu.Unlock()

	if s.btnRefreshCatalog != nil {
		s.btnRefreshCatalog.SetSensitive(false)
		s.btnRefreshCatalog.SetLabel("Checking…")
	}

	ctx := s.appCtx
	if ctx == nil {
		ctx = context.Background()
	}

	go func() {
		idx, err := s.actions.RefreshCatalog(ctx)
		if ctx.Err() != nil {
			return
		}

		s.refreshMu.Lock()
		if gen != s.refreshGen {
			s.refreshMu.Unlock()
			return
		}
		s.pendingRefresh = &catalogRefreshResult{
			gen:    gen,
			idx:    idx,
			err:    err,
			notify: notify,
		}
		s.refreshMu.Unlock()

		glib.IdleAdd(&s.onRefreshFinished, 0)
	}()
}

func (s *SettingsDialog) handlePendingRefresh() {
	s.refreshMu.Lock()
	res := s.pendingRefresh
	s.pendingRefresh = nil
	curGen := s.refreshGen
	s.refreshing = false
	s.refreshMu.Unlock()

	if s.btnRefreshCatalog != nil {
		s.btnRefreshCatalog.SetSensitive(true)
		s.btnRefreshCatalog.SetLabel("Check for Updates")
	}

	if res == nil || res.gen != curGen {
		return
	}

	if len(res.idx.ReShade) > 0 || len(res.idx.OptiScaler) > 0 || res.idx.HasRenoDXData() {
		s.currentCatalog = res.idx
		s.renderVersions()
		if s.onCatalogUpdated != nil {
			s.onCatalogUpdated(res.idx)
		}
	}

	if res.err != nil {
		if res.notify {
			s.toast("Update check failed: " + res.err.Error())
		}
	} else if res.notify {
		s.toast("Release list updated")
	}
}

func (s *SettingsDialog) toast(msg string) {
	if msg == "" {
		return
	}
	if s.dialog != nil {
		s.dialog.AddToast(adw.NewToast(msg))
		return
	}
	if s.notifyToast != nil {
		s.notifyToast(msg)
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
