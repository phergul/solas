package ui

import (
	"slices"
	"strings"

	"codeberg.org/puregotk/puregotk/v4/adw"
	"codeberg.org/puregotk/puregotk/v4/gtk"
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
	rowLumaMatch    *adw.ActionRow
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

	p.warningsBar = getWidget(builder, "plan_warnings_bar", gtk.BoxNewFromInternalPtr)
	p.warningsBox = getWidget(builder, "plan_warnings_box", gtk.BoxNewFromInternalPtr)

	p.lblHookBadge = getWidget(builder, "lbl_hook_badge", gtk.LabelNewFromInternalPtr)
	p.btnExistingOpts = getWidget(builder, "btn_existing_launch_opts", gtk.MenuButtonNewFromInternalPtr)
	p.lblExistingOpts = getWidget(builder, "lbl_existing_launch_opts", gtk.LabelNewFromInternalPtr)
	p.btnCopyExistingOpts = getButton(builder, "btn_copy_existing_launch_opts")
	p.rowLaunchPreview = getExpanderRow(builder, "row_launch_preview")
	p.rowPreviewDLLChain = getActionRow(builder, "row_preview_dll_chain")
	p.rowPreviewCommand = getActionRow(builder, "row_preview_command")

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

	p.initInfoDialog(builder)
	return p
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

func setRowSubtitle(row *adw.ActionRow, text string) {
	if row != nil {
		row.SetSubtitle(text)
	}
}
