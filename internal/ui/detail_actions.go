package ui

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"codeberg.org/puregotk/puregotk/v4/adw"
	"codeberg.org/puregotk/puregotk/v4/gtk"
	"codeberg.org/puregotk/puregotk/v4/pango"
	"github.com/phergul/solas/internal/config"
	"github.com/phergul/solas/internal/steam"
)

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

	if d.btnEmptyRescan != nil {
		d.cbEmptyRescanClicked = func(_ gtk.Button) {
			if d.onRescan != nil {
				d.onRescan()
			}
		}
		d.btnEmptyRescan.ConnectClicked(&d.cbEmptyRescanClicked)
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
	d.cbReplaceHookResponse = func(_ adw.AlertDialog, response string) {
		d.replaceHookDialog = nil
		if response == "replace" {
			d.startAutoHook()
		}
	}

	if d.btnPlay != nil {
		d.cbPlayClicked = func(_ gtk.Button) {
			if !d.hasCurrent || d.cfgLoading || d.actions.PlayGame == nil {
				return
			}
			d.controls.commitPendingEntries()
			d.FlushPendingSave()

			hasPendingMods := d.modOps != nil && d.modOps.hasPendingChanges()
			hasDrift := d.modOps != nil && d.modOps.hasDrift()
			needsSteamLink := !d.currentCfg.IsDefault() && !steam.IsHooked(d.current.Game.LaunchOptions)
			if (hasPendingMods || hasDrift || needsSteamLink) && d.parentWindow != nil {
				d.confirmPlayWithWarnings(hasPendingMods, hasDrift, needsSteamLink)
				return
			}
			d.launchCurrentGame()
		}
		d.btnPlay.ConnectClicked(&d.cbPlayClicked)
	}

	if d.btnReset != nil {
		d.cbResetClicked = func(_ gtk.Button) {
			if !d.hasCurrent || d.cfgLoading || (d.modOps != nil && d.modOps.busy) {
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
			opts := strings.TrimSpace(d.current.Game.LaunchOptions)
			if opts != "" && !steam.IsHooked(opts) && d.parentWindow != nil {
				d.confirmReplaceHook(opts)
				return
			}
			d.startAutoHook()
		}
		d.btnAutoHook.ConnectClicked(&d.cbAutoHookClicked)
	}

	if d.btnUnhook != nil {
		d.cbUnhookClicked = func(_ gtk.Button) {
			d.startAutoUnhook()
		}
		d.btnUnhook.ConnectClicked(&d.cbUnhookClicked)
	}
}

func (d *Detail) startAutoHook() {
	if !d.hasCurrent || d.hookBusy || d.actions.AutoHook == nil {
		return
	}
	entry := d.current
	d.hookBusy = true
	d.hookBusyGameName = entry.Game.Name
	d.updateHookStatus()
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

func (d *Detail) startAutoUnhook() {
	if !d.hasCurrent || d.hookBusy || d.actions.AutoUnhook == nil {
		return
	}
	entry := d.current
	d.hookBusy = true
	d.hookBusyGameName = entry.Game.Name
	d.updateHookStatus()
	gen := d.hookSlot.nextGen()
	ctx := d.appCtx
	if ctx == nil {
		ctx = context.Background()
	}
	go func() {
		res, err := d.actions.AutoUnhook(entry)
		if ctx.Err() != nil {
			return
		}
		d.hookSlot.deliver(gen, autoHookResult{
			entry:     entry,
			res:       res,
			err:       err,
			wasUnhook: true,
		})
	}()
}

func (d *Detail) confirmReplaceHook(existingOpts string) {
	if d.replaceHookDialog != nil || !d.hasCurrent {
		return
	}
	hookCmd := "solas run -- %command%"
	if d.actions.HookCommand != nil {
		hookCmd = d.actions.HookCommand()
	}
	body := fmt.Sprintf(
		"%s currently has custom Steam launch options. A backup of localconfig.vdf will be created first.",
		d.current.Game.Name,
	)
	dlg := adw.NewAlertDialog("Replace Steam Launch Options?", body)

	extraBox := gtk.NewBox(gtk.OrientationVerticalValue, 8)
	addCmdBlock := func(heading, cmd string) {
		lbl := gtk.NewLabel(heading)
		lbl.SetXalign(0)
		lbl.AddCssClass("caption-heading")
		lbl.AddCssClass("dimmed")
		extraBox.Append(&lbl.Widget)

		codeBox := gtk.NewBox(gtk.OrientationVerticalValue, 0)
		codeBox.AddCssClass("existing-opts-code")

		codeLbl := gtk.NewLabel(cmd)
		codeLbl.SetXalign(0)
		codeLbl.SetWrap(true)
		codeLbl.SetWrapMode(pango.WrapWordCharValue)
		codeLbl.SetMaxWidthChars(44)
		codeLbl.AddCssClass("monospace")
		codeBox.Append(&codeLbl.Widget)
		extraBox.Append(&codeBox.Widget)
	}
	addCmdBlock("Current Options", existingOpts)
	addCmdBlock("Replacement", hookCmd)
	dlg.SetExtraChild(&extraBox.Widget)

	dlg.AddResponse("cancel", "Cancel")
	dlg.AddResponse("replace", "Replace")
	dlg.SetResponseAppearance("replace", adw.ResponseDestructiveValue)
	dlg.SetDefaultResponse("cancel")
	dlg.SetCloseResponse("cancel")

	d.replaceHookDialog = dlg
	dlg.ConnectResponse(&d.cbReplaceHookResponse)
	dlg.Present(&d.parentWindow.Widget)
}

func (d *Detail) handlePendingAutoHook(out autoHookResult) {
	d.hookBusy = false
	d.hookBusyGameName = ""
	if out.err != nil {
		d.updateHookStatus()
		if errors.Is(out.err, steam.ErrSteamRunning) {
			if !out.wasUnhook && d.notifyToastAction != nil {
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
	switch {
	case out.wasUnhook && !out.res.Changed:
		d.toast("Steam launch options were not linked to Solas")
	case out.wasUnhook && strings.TrimSpace(out.res.NewOptions) != "":
		d.toast("Unlinked Steam launch options (restored previous options)")
	case out.wasUnhook:
		d.toast("Unlinked Steam launch options (backup created)")
	case !out.res.Changed:
		d.toast("Steam launch options already configured")
	default:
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

func (d *Detail) confirmPlayWithWarnings(hasPendingMods, hasDrift, needsSteamLink bool) {
	if d.playWarnDialog != nil {
		return
	}
	var heading, body string
	switch {
	case hasDrift && needsSteamLink:
		heading = "Mod Files Drifted and Steam Not Linked"
		body = fmt.Sprintf(
			"Applied mod files for %s changed on disk and Steam launch options are not linked to Solas. Re-apply mods and link Steam before launching so all settings take effect.",
			d.current.Game.Name,
		)
	case hasPendingMods && needsSteamLink:
		heading = "Unapplied Changes and Steam Not Linked"
		body = fmt.Sprintf(
			"%s has unapplied mod changes and Steam launch options are not linked to Solas. Your mod and runtime settings will not take effect until you apply mods and link Steam.",
			d.current.Game.Name,
		)
	case hasDrift:
		heading = "Mod Files Drifted"
		body = fmt.Sprintf(
			"Applied mod files for %s were modified or removed (likely by a Steam update). Launch anyway without re-applying?",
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
			"Reset all HDR, runtime, and mod toggles for %s back to defaults? Applied mod files on disk will remain until you click Restore.",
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
	if !d.hasCurrent || d.cfgLoading {
		return
	}
	d.cfgSlot.invalidate()
	d.cancelPendingSave()
	if d.actions.ResetConfig != nil {
		if err := d.actions.ResetConfig(d.current.Game.AppID); err != nil {
			d.toast("Reset failed: " + err.Error())
			return
		}
	}
	d.currentCfg = config.DefaultGameConfig(d.current.Game.AppID)
	if d.cfgCache == nil {
		d.cfgCache = make(map[string]config.GameConfig)
	}
	d.cfgCache[d.current.Game.AppID] = d.currentCfg
	resolved, _ := d.current.Analysis.ResolveTarget("")
	if resolved.PrimaryRelExe != d.current.Analysis.PrimaryRelExe || resolved.Arch != d.current.Analysis.Arch {
		d.current.Analysis = resolved
		if d.catalogIdx.HasRenoDXData() {
			g := d.current.Game
			d.current.RenoDX = d.catalogIdx.MatchGame(g.AppID, g.Name, g.InstallDir, resolved)
		}
		if d.catalogIdx.HasLumaData() {
			g := d.current.Game
			d.current.Luma = d.catalogIdx.MatchLumaGame(g.AppID, g.Name, g.InstallDir, resolved)
		}
		if d.onAnalysisUpdated != nil {
			d.onAnalysisUpdated(d.current.Game.AppID, resolved)
		}
		d.populateHeroBadges(d.current)
	}
	if d.current.Configured {
		d.current.Configured = false
		if d.onConfiguredUpdated != nil {
			d.onConfiguredUpdated(d.current.Game.AppID, false)
		}
	}
	d.controls.populate(d.currentCfg, d.current.Analysis, d.current.RenoDX, d.current.Luma)
	d.preview.renderInspection(d.current, d.currentCfg.TargetExe)
	d.refreshPreview()
	d.toast("Reset preferences for " + d.current.Game.Name)
}
