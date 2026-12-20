package ui

import (
	"codeberg.org/puregotk/puregotk/v4/glib"
	"github.com/phergul/solas/internal/config"
	"github.com/phergul/solas/internal/inspect"
	"github.com/phergul/solas/internal/planner"
	"github.com/phergul/solas/internal/steam"
)

func (d *Detail) rematchCurrentCatalog() {
	g := d.current.Game
	if d.catalogIdx.HasRenoDXData() {
		d.current.RenoDX = d.catalogIdx.MatchGame(g.AppID, g.Name, g.InstallDir, d.current.Analysis)
	}
	if d.catalogIdx.HasLumaData() {
		d.current.Luma = d.catalogIdx.MatchLumaGame(g.AppID, g.Name, g.InstallDir, d.current.Analysis)
	}
}

func (d *Detail) resolveCurrentTargetExe(targetExe string) bool {
	analysis := d.current.Analysis
	resolved, _ := analysis.ResolveTarget(targetExe)
	if resolved.PrimaryRelExe == analysis.PrimaryRelExe && resolved.Arch == analysis.Arch {
		return false
	}
	d.current.Analysis = resolved
	d.rematchCurrentCatalog()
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
		d.rematchCurrentCatalog()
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

func (d *Detail) handleModsRestored(appID string, updatedCfg *config.GameConfig) {
	if d.hasCurrent && d.current.Game.AppID == appID {
		if updatedCfg != nil {
			d.currentCfg = *updatedCfg
		} else {
			d.currentCfg.ClearMods()
		}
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
		if updatedCfg == nil {
			d.scheduleSave(d.currentCfg)
			d.FlushPendingSave()
		}
		d.refreshPreview()
		return
	}
	if updatedCfg != nil {
		if d.cfgCache == nil {
			d.cfgCache = make(map[string]config.GameConfig)
		}
		d.cfgCache[appID] = *updatedCfg
		if d.onConfiguredUpdated != nil {
			d.onConfiguredUpdated(appID, !updatedCfg.IsDefault())
		}
		return
	}
	delete(d.cfgCache, appID)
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
	d.rematchCurrentCatalog()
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
