package ui

import (
	"fmt"
	"path"
	"slices"
	"strings"

	"codeberg.org/puregotk/puregotk/v4/adw"
	"codeberg.org/puregotk/puregotk/v4/gtk"
	"github.com/phergul/solas/internal/catalog"
	"github.com/phergul/solas/internal/inspect"
	"github.com/phergul/solas/internal/planner"
	"github.com/phergul/solas/internal/steam"
)

// detailPreview owns the live launch preview rows, warning banners, and Game Info dialog.
type detailPreview struct {
	infoDialog  *adw.PreferencesDialog
	warningsBar *gtk.Box
	warningsBox *gtk.Box

	lblHookBadge        *gtk.Label
	btnExistingOpts     *gtk.MenuButton
	lblExistingOpts     *gtk.Label
	btnCopyExistingOpts *gtk.Button
	rowLaunchPreview    *adw.ExpanderRow
	rowPreviewDLLChain  *adw.ActionRow
	rowPreviewCommand   *adw.ActionRow

	rowExecutable   *adw.ActionRow
	rowExecutables  *adw.ExpanderRow
	exeDetailRows   []*adw.ActionRow
	rowTargetDir    *adw.ActionRow
	rowAPIs         *adw.ActionRow
	rowEngine       *adw.ActionRow
	rowUpscalers    *adw.ActionRow
	rowAntiCheat    *adw.ActionRow
	rowRenoDXMatch  *adw.ActionRow
	rowAppID        *adw.ActionRow
	rowInstallDir   *adw.ActionRow
	rowPrefix       *adw.ActionRow
	rowProton       *adw.ActionRow
	rowExistingMods *adw.ActionRow

	btnOpenTargetDir  *gtk.Button
	btnOpenInstallDir *gtk.Button
	btnOpenPrefix     *gtk.Button

	openPath           func(string) error
	notifyToast        func(string)
	existingLaunchOpts string
	targetDir          string
	installDir         string
	prefixPath         string
	lastWarnings       []planner.Warning

	// Retained GTK signal closures.
	cbCopyExistingOpts func(gtk.Button)
	cbOpenTargetDir    func(gtk.Button)
	cbOpenInstallDir   func(gtk.Button)
	cbOpenPrefix       func(gtk.Button)
}

func newDetailPreview(builder *gtk.Builder, openPath func(string) error, notifyToast func(string)) *detailPreview {
	p := &detailPreview{
		openPath:    openPath,
		notifyToast: notifyToast,
	}

	if obj := builder.GetObject("info_dialog"); obj != nil {
		p.infoDialog = adw.PreferencesDialogNewFromInternalPtr(obj.GoPointer())
	}
	if obj := builder.GetObject("plan_warnings_bar"); obj != nil {
		p.warningsBar = gtk.BoxNewFromInternalPtr(obj.GoPointer())
	}
	if obj := builder.GetObject("plan_warnings_box"); obj != nil {
		p.warningsBox = gtk.BoxNewFromInternalPtr(obj.GoPointer())
	}

	if obj := builder.GetObject("lbl_hook_badge"); obj != nil {
		p.lblHookBadge = gtk.LabelNewFromInternalPtr(obj.GoPointer())
	}
	if obj := builder.GetObject("btn_existing_launch_opts"); obj != nil {
		p.btnExistingOpts = gtk.MenuButtonNewFromInternalPtr(obj.GoPointer())
	}
	if obj := builder.GetObject("lbl_existing_launch_opts"); obj != nil {
		p.lblExistingOpts = gtk.LabelNewFromInternalPtr(obj.GoPointer())
	}
	p.btnCopyExistingOpts = getButton(builder, "btn_copy_existing_launch_opts")
	p.rowLaunchPreview = getExpanderRow(builder, "row_launch_preview")
	p.rowPreviewDLLChain = getActionRow(builder, "row_preview_dll_chain")
	p.rowPreviewCommand = getActionRow(builder, "row_preview_command")

	p.rowExecutable = getActionRow(builder, "row_executable")
	p.rowExecutables = getExpanderRow(builder, "row_executables")
	p.rowTargetDir = getActionRow(builder, "row_target_dir")
	p.rowAPIs = getActionRow(builder, "row_apis")
	p.rowEngine = getActionRow(builder, "row_engine")
	p.rowUpscalers = getActionRow(builder, "row_upscalers")
	p.rowAntiCheat = getActionRow(builder, "row_anticheat")
	p.rowRenoDXMatch = getActionRow(builder, "row_renodx_match")
	p.rowAppID = getActionRow(builder, "row_appid")
	p.rowInstallDir = getActionRow(builder, "row_install_dir")
	p.rowPrefix = getActionRow(builder, "row_prefix")
	p.rowProton = getActionRow(builder, "row_proton")
	p.rowExistingMods = getActionRow(builder, "row_existing_mods")

	p.btnOpenTargetDir = getButton(builder, "btn_open_target_dir")
	p.btnOpenInstallDir = getButton(builder, "btn_open_install_dir")
	p.btnOpenPrefix = getButton(builder, "btn_open_prefix")

	if p.btnCopyExistingOpts != nil {
		p.cbCopyExistingOpts = func(_ gtk.Button) {
			if p.existingLaunchOpts == "" {
				return
			}
			if p.btnExistingOpts != nil {
				p.btnExistingOpts.Popdown()
			}
			if copyToClipboard(p.existingLaunchOpts) && p.notifyToast != nil {
				p.notifyToast("Copied existing Steam launch options")
			}
		}
		p.btnCopyExistingOpts.ConnectClicked(&p.cbCopyExistingOpts)
	}
	if p.btnOpenTargetDir != nil {
		p.cbOpenTargetDir = func(_ gtk.Button) { p.openDirectory(p.targetDir) }
		p.btnOpenTargetDir.ConnectClicked(&p.cbOpenTargetDir)
	}
	if p.btnOpenInstallDir != nil {
		p.cbOpenInstallDir = func(_ gtk.Button) { p.openDirectory(p.installDir) }
		p.btnOpenInstallDir.ConnectClicked(&p.cbOpenInstallDir)
	}
	if p.btnOpenPrefix != nil {
		p.cbOpenPrefix = func(_ gtk.Button) { p.openDirectory(p.prefixPath) }
		p.btnOpenPrefix.ConnectClicked(&p.cbOpenPrefix)
	}

	return p
}

func (p *detailPreview) openDirectory(dir string) {
	if p.openPath == nil || dir == "" {
		return
	}
	if err := p.openPath(dir); err != nil && p.infoDialog != nil {
		p.infoDialog.AddToast(adw.NewToast("Failed to open folder: " + err.Error()))
	}
}

func (p *detailPreview) presentInfo(parent *adw.ApplicationWindow, title string) {
	if p.infoDialog == nil || parent == nil {
		return
	}
	p.infoDialog.SetTitle(title)
	if isDialogPresented(&p.infoDialog.Widget) {
		return
	}
	p.infoDialog.Present(&parent.Widget)
}

func (p *detailPreview) renderPlan(plan planner.Plan) {
	if p.rowLaunchPreview != nil {
		p.rowLaunchPreview.SetSubtitle(plan.Summary())
	}
	setRowSubtitle(p.rowPreviewCommand, plan.CommandPreview())
	setRowSubtitle(p.rowPreviewDLLChain, plan.DLLChainSummary())
	p.renderWarnings(plan.Warnings)
}

func (p *detailPreview) renderHookStatus(launchOptions string, hasOverrides bool) {
	opts := strings.TrimSpace(launchOptions)
	hooked := steam.IsHooked(opts)

	if p.lblHookBadge != nil {
		p.lblHookBadge.RemoveCssClass("status-pill-pending")
		p.lblHookBadge.RemoveCssClass("status-pill-applied")
		switch {
		case hooked:
			p.lblHookBadge.SetText("Linked")
			p.lblHookBadge.AddCssClass("status-pill-applied")
			p.lblHookBadge.SetTooltipText("Steam launch options set to: " + opts)
		case hasOverrides:
			p.lblHookBadge.SetText("Action Needed")
			p.lblHookBadge.AddCssClass("status-pill-pending")
			p.lblHookBadge.SetTooltipText("Link Steam so HDR and runtime overrides take effect")
		default:
			p.lblHookBadge.SetText("Not Linked")
			if opts != "" {
				p.lblHookBadge.SetTooltipText("Steam currently has custom launch options")
			} else {
				p.lblHookBadge.SetTooltipText("Steam launches this game directly")
			}
		}
		p.lblHookBadge.SetVisible(true)
	}

	hasCustom := !hooked && opts != ""
	p.existingLaunchOpts = ""
	if hasCustom {
		p.existingLaunchOpts = opts
	}
	if p.lblExistingOpts != nil {
		p.lblExistingOpts.SetText(p.existingLaunchOpts)
	}
	if p.btnExistingOpts != nil {
		if !hasCustom {
			p.btnExistingOpts.Popdown()
		} else {
			p.btnExistingOpts.SetTooltipText("Existing Steam launch options: " + opts)
		}
		p.btnExistingOpts.SetVisible(hasCustom)
	}
}

func (p *detailPreview) renderWarnings(warnings []planner.Warning) {
	if p.warningsBox == nil {
		return
	}
	if slices.Equal(p.lastWarnings, warnings) {
		return
	}
	p.lastWarnings = slices.Clone(warnings)
	clearBoxChildren(p.warningsBox)

	if len(warnings) == 0 {
		if p.warningsBar != nil {
			p.warningsBar.SetVisible(false)
		} else {
			p.warningsBox.SetVisible(false)
		}
		return
	}

	for _, w := range warnings {
		card := gtk.NewBox(gtk.OrientationHorizontalValue, 10)
		card.AddCssClass("plan-warning-card")
		iconName := "dialog-warning-symbolic"
		severityLabel := "Warning"
		switch w.Severity {
		case planner.SeverityDanger:
			card.AddCssClass("plan-warning-danger")
			iconName = "dialog-error-symbolic"
			severityLabel = "Danger"
		case planner.SeverityInfo:
			card.AddCssClass("plan-warning-info")
			iconName = "dialog-information-symbolic"
			severityLabel = "Information"
		}
		card.SetTooltipText(severityLabel)

		icon := gtk.NewImageFromIconName(iconName)
		icon.SetPixelSize(18)
		icon.SetValign(gtk.AlignCenterValue)
		icon.SetTooltipText(severityLabel)
		card.Append(&icon.Widget)

		lbl := gtk.NewLabel(w.Message)
		lbl.SetXalign(0)
		lbl.SetWrap(true)
		lbl.SetHexpand(true)
		card.Append(&lbl.Widget)

		p.warningsBox.Append(&card.Widget)
	}
	if p.warningsBar != nil {
		p.warningsBar.SetVisible(true)
	}
	p.warningsBox.SetVisible(true)
}

func (p *detailPreview) renderInspection(entry GameEntry, targetExeOverride string) {
	game := entry.Game
	analysis := entry.Analysis

	exeText := "Not detected"
	overrideMatched := false
	if analysis.PrimaryRelExe != "" {
		var meta []string
		if analysis.IsNativeLinux {
			meta = append(meta, "Native Linux")
		} else if analysis.Arch != "" && analysis.Arch != inspect.ArchUnknown {
			meta = append(meta, string(analysis.Arch))
		}
		if strings.TrimSpace(targetExeOverride) != "" {
			if _, ok := analysis.ResolveTarget(targetExeOverride); ok {
				overrideMatched = true
				meta = append(meta, "Manual override")
			} else {
				meta = append(meta, "Fallback")
			}
		}
		if len(meta) > 0 {
			exeText = fmt.Sprintf("%s (%s)", analysis.PrimaryRelExe, strings.Join(meta, ", "))
		} else {
			exeText = analysis.PrimaryRelExe
		}
	}
	p.renderExecutablesInspection(analysis, exeText, overrideMatched)
	setRowSubtitle(p.rowTargetDir, fallbackDash(analysis.TargetDir))
	setRowSubtitle(p.rowAPIs, joinStringTypes(analysis.GraphicsAPIs, "Unknown"))
	setRowSubtitle(p.rowEngine, fallbackUnknown(string(analysis.Engine)))
	setRowSubtitle(p.rowUpscalers, joinStringTypes(analysis.Upscalers, "None detected"))
	if analysis.HasAntiCheat() {
		setRowSubtitle(p.rowAntiCheat, joinStringTypes(analysis.AntiCheat, "None detected"))
	} else {
		setRowSubtitle(p.rowAntiCheat, "None detected")
	}
	if entry.RenoDX != nil {
		matchText := entry.RenoDX.AddonName
		if entry.RenoDX.Generic {
			matchText = fmt.Sprintf("%s (Generic %s fallback)", matchText, entry.RenoDX.EngineLabel())
		} else if status := catalog.NormalizeRenoDXStatus(entry.RenoDX.Status); status != "" {
			matchText = fmt.Sprintf("%s (%s)", matchText, status)
		}
		setRowSubtitle(p.rowRenoDXMatch, matchText)
	} else {
		setRowSubtitle(p.rowRenoDXMatch, "None")
	}

	setRowSubtitle(p.rowAppID, game.AppID)
	setRowSubtitle(p.rowInstallDir, fallbackDash(game.InstallDir))
	if game.PrefixPath != "" {
		setRowSubtitle(p.rowPrefix, game.PrefixPath)
	} else if analysis.IsNativeLinux {
		setRowSubtitle(p.rowPrefix, "Not applicable (Native Linux)")
	} else {
		setRowSubtitle(p.rowPrefix, "Not initialized")
	}
	if game.ProtonVersion != "" {
		setRowSubtitle(p.rowProton, game.ProtonVersion)
	} else if analysis.IsNativeLinux {
		setRowSubtitle(p.rowProton, "Native Linux")
	} else {
		setRowSubtitle(p.rowProton, "Unknown")
	}
	if len(analysis.ExistingModFiles) > 0 {
		setRowSubtitle(p.rowExistingMods, strings.Join(analysis.ExistingModFiles, ", "))
	} else {
		setRowSubtitle(p.rowExistingMods, "None detected")
	}

	p.targetDir = strings.TrimSpace(analysis.TargetDir)
	p.installDir = strings.TrimSpace(game.InstallDir)
	p.prefixPath = strings.TrimSpace(game.PrefixPath)
	if p.btnCopyExistingOpts != nil {
		p.cbCopyExistingOpts = func(_ gtk.Button) {
			if p.existingLaunchOpts == "" {
				return
			}
			if p.btnExistingOpts != nil {
				p.btnExistingOpts.Popdown()
			}
			if copyToClipboard(p.existingLaunchOpts) && p.notifyToast != nil {
				p.notifyToast("Copied existing Steam launch options")
			}
		}
		p.btnCopyExistingOpts.ConnectClicked(&p.cbCopyExistingOpts)
	}
	if p.btnOpenTargetDir != nil {
		p.btnOpenTargetDir.SetSensitive(p.openPath != nil && p.targetDir != "")
	}
	if p.btnOpenInstallDir != nil {
		p.btnOpenInstallDir.SetSensitive(p.openPath != nil && p.installDir != "")
	}
	if p.btnOpenPrefix != nil {
		p.btnOpenPrefix.SetSensitive(p.openPath != nil && p.prefixPath != "")
	}
}

func (p *detailPreview) renderExecutablesInspection(analysis inspect.Analysis, exeText string, overrideMatched bool) {
	if p.rowExecutables != nil {
		for _, row := range p.exeDetailRows {
			p.rowExecutables.Remove(&row.Widget)
		}
		p.exeDetailRows = nil
	}

	if p.rowExecutables != nil && len(analysis.Candidates) > 1 {
		if p.rowExecutable != nil {
			p.rowExecutable.SetVisible(false)
		}
		p.rowExecutables.SetTitle("Executables")
		p.rowExecutables.SetSubtitle(exeText)
		p.rowExecutables.SetExpanded(false)
		p.rowExecutables.SetVisible(true)

		for _, cand := range analysis.Candidates {
			row := adw.NewActionRow()
			row.SetUseMarkup(false)
			row.SetTitle(path.Base(cand.RelPath))
			row.SetSubtitle(formatCandidateDirAndMeta(cand, true))
			row.SetSubtitleSelectable(true)

			if cand.RelPath == analysis.PrimaryRelExe {
				badgeText := "Primary"
				if overrideMatched {
					badgeText = "Active"
				}
				badge := gtk.NewLabel(badgeText)
				badge.SetValign(gtk.AlignCenterValue)
				badge.AddCssClass("caption")
				badge.AddCssClass("status-pill")
				row.AddSuffix(&badge.Widget)
			}

			p.rowExecutables.AddRow(&row.Widget)
			p.exeDetailRows = append(p.exeDetailRows, row)
		}
		return
	}

	if p.rowExecutables != nil {
		p.rowExecutables.SetVisible(false)
	}
	if p.rowExecutable != nil {
		p.rowExecutable.SetVisible(true)
		p.rowExecutable.SetSubtitle(exeText)
	}
}

func setRowSubtitle(row *adw.ActionRow, text string) {
	if row != nil {
		row.SetSubtitle(text)
	}
}

func fallbackDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "-"
	}
	return s
}

func fallbackUnknown(s string) string {
	if strings.TrimSpace(s) == "" {
		return "Unknown"
	}
	return s
}
