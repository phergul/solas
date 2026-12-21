package ui

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"codeberg.org/puregotk/puregotk/v4/adw"
	"codeberg.org/puregotk/puregotk/v4/gtk"
	"github.com/phergul/solas/internal/catalog"
	"github.com/phergul/solas/internal/fetch"
)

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

func (p *PreferencesDialog) setCacheControlsBusy(busy bool) {
	p.cacheBusy = busy
	if p.btnClearCache != nil {
		p.btnClearCache.SetSensitive(!busy && len(p.currentCache.Files) > 0 && p.actions.ClearCache != nil)
	}
	for _, r := range p.cacheRows {
		if r.btn != nil {
			r.btn.SetSensitive(!busy && p.actions.DeleteCacheFile != nil)
		}
	}
}

func (p *PreferencesDialog) startClearCache() {
	if p.cacheBusy || p.actions.ClearCache == nil {
		return
	}
	p.setCacheControlsBusy(true)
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

func (p *PreferencesDialog) startDeleteCacheFile(name string) {
	if p.cacheBusy || p.actions.DeleteCacheFile == nil || strings.TrimSpace(name) == "" {
		return
	}
	p.setCacheControlsBusy(true)
	gen := p.cacheSlot.nextGen()
	ctx := p.appCtx
	if ctx == nil {
		ctx = context.Background()
	}
	go func() {
		err := p.actions.DeleteCacheFile(name)
		if ctx.Err() != nil {
			return
		}
		var (
			summary fetch.CacheSummary
			hasSum  bool
		)
		if p.actions.InspectCache != nil {
			if s, iErr := p.actions.InspectCache(); iErr == nil {
				summary = s
				hasSum = true
			}
		}
		p.cacheSlot.deliver(gen, cacheOpResult{
			deletedName: name,
			summary:     summary,
			hasSum:      hasSum,
			err:         err,
		})
	}()
}

func (p *PreferencesDialog) handlePendingCacheOp(res cacheOpResult) {
	p.cacheBusy = false
	if res.err != nil {
		switch {
		case res.wasClear:
			p.toast("Failed to clear cache: " + res.err.Error())
		case res.deletedName != "":
			p.toast("Failed to remove " + res.deletedName + ": " + res.err.Error())
		}
		if res.hasSum {
			p.currentCache = res.summary
			p.renderControls()
		}
		p.renderCache()
		return
	}
	if res.hasSum {
		p.currentCache = res.summary
		p.renderControls()
		p.renderCache()
	} else {
		p.setCacheControlsBusy(false)
	}
	switch {
	case res.wasClear:
		if res.removed == 0 {
			p.toast("Download cache is already empty")
		} else if res.removed == 1 {
			p.toast("Cleared 1 cached download")
		} else {
			p.toast(fmt.Sprintf("Cleared %d cached downloads", res.removed))
		}
	case res.deletedName != "":
		p.toast("Removed " + res.deletedName + " from cache")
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
			if p.openLoading {
				dir = "Loading…"
			} else {
				dir = "Unavailable"
			}
		}
		p.rowCacheSummary.SetSubtitle(dir)
	}

	if p.rowCacheFiles == nil {
		return
	}

	for _, r := range p.cacheRows {
		p.rowCacheFiles.Remove(&r.row.Widget)
	}
	p.cacheRows = p.cacheRows[:0]
	clear(p.cacheRowFiles)

	if len(summary.Files) == 0 {
		p.rowCacheFiles.SetSubtitle("No cached downloads")
		p.rowCacheFiles.SetSensitive(false)
		p.rowCacheFiles.SetExpanded(false)
		return
	}

	p.rowCacheFiles.SetSensitive(true)
	if len(summary.Files) == 1 {
		p.rowCacheFiles.SetSubtitle(fmt.Sprintf("1 download (%s)", formatBytes(summary.TotalBytes)))
	} else {
		p.rowCacheFiles.SetSubtitle(fmt.Sprintf("%d downloads (%s)", len(summary.Files), formatBytes(summary.TotalBytes)))
	}

	if p.cacheRowFiles == nil {
		p.cacheRowFiles = make(map[uintptr]string, len(summary.Files))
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

		btn := gtk.NewButtonFromIconName("user-trash-symbolic")
		btn.SetValign(gtk.AlignCenterValue)
		btn.AddCssClass("flat")
		btn.SetTooltipText("Remove " + f.Name + " from cache")
		setAccessibleLabel(&btn.Widget, "Remove "+f.Name+" from cache")
		btn.SetSensitive(!p.cacheBusy && p.actions.DeleteCacheFile != nil)
		btn.ConnectClicked(&p.cbCacheFileDelete)
		p.cacheRowFiles[btn.GoPointer()] = f.Name
		row.AddSuffix(&btn.Widget)

		p.rowCacheFiles.AddRow(&row.Widget)
		p.cacheRows = append(p.cacheRows, cacheRowWidget{
			name: f.Name,
			row:  row,
			btn:  btn,
		})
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
	}
	if p.refreshCatalogStack != nil {
		p.refreshCatalogStack.SetVisibleChildName("busy")
	}
	if p.btnRefreshShaders != nil {
		p.btnRefreshShaders.SetSensitive(false)
	}
	if p.refreshShadersStack != nil {
		p.refreshShadersStack.SetVisibleChildName("spinner")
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
	}
	if p.refreshCatalogStack != nil {
		p.refreshCatalogStack.SetVisibleChildName("idle")
	}
	if p.btnRefreshShaders != nil {
		p.btnRefreshShaders.SetSensitive(true)
	}
	if p.refreshShadersStack != nil {
		p.refreshShadersStack.SetVisibleChildName("icon")
	}

	if len(res.idx.ReShade) > 0 || len(res.idx.OptiScaler) > 0 || len(res.idx.SpecialK) > 0 || res.idx.HasRenoDXData() || res.idx.HasLumaData() || res.idx.HasShaderPacksData() {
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

func buildVersionOptions(releases []catalog.Release, cached []string, selected string) (labels []string, values []string) {
	latestLabel := "Latest"
	if len(releases) > 0 {
		latestLabel = fmt.Sprintf("Latest (%s)", releases[0].Version)
	} else if len(cached) > 0 {
		latestLabel = fmt.Sprintf("Latest (%s)", cached[0])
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
		return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KiB", float64(n)/(1<<10))
	default:
		return fmt.Sprintf("%d B", n)
	}
}
