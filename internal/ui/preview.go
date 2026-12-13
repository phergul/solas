package ui

import (
	"fmt"
	"strings"

	"codeberg.org/puregotk/puregotk/v4/adw"
	"codeberg.org/puregotk/puregotk/v4/gtk"
	"github.com/phergul/solas/internal/inspect"
	"github.com/phergul/solas/internal/planner"
	"github.com/phergul/solas/internal/steam"
)

// detailPreview owns the live launch preview rows, warning banners, and Game Info dialog.
type detailPreview struct {
	infoDialog  *adw.PreferencesDialog
	warningsBox *gtk.Box

	rowHookStatus       *adw.ActionRow
	rowPreviewDLLChain  *adw.ActionRow
	rowPreviewOverrides *adw.ActionRow
	rowPreviewCommand   *adw.ActionRow

	rowExecutable   *adw.ActionRow
	rowTargetDir    *adw.ActionRow
	rowAPIs         *adw.ActionRow
	rowEngine       *adw.ActionRow
	rowUpscalers    *adw.ActionRow
	rowAntiCheat    *adw.ActionRow
	rowAppID        *adw.ActionRow
	rowInstallDir   *adw.ActionRow
	rowPrefix       *adw.ActionRow
	rowProton       *adw.ActionRow
	rowExistingMods *adw.ActionRow

	btnOpenTargetDir  *gtk.Button
	btnOpenInstallDir *gtk.Button
	btnOpenPrefix     *gtk.Button

	openPath   func(string) error
	targetDir  string
	installDir string
	prefixPath string

	// Retained GTK signal closures.
	cbOpenTargetDir  func(gtk.Button)
	cbOpenInstallDir func(gtk.Button)
	cbOpenPrefix     func(gtk.Button)
}

func newDetailPreview(builder *gtk.Builder, openPath func(string) error) *detailPreview {
	p := &detailPreview{
		openPath: openPath,
	}

	if obj := builder.GetObject("info_dialog"); obj != nil {
		p.infoDialog = adw.PreferencesDialogNewFromInternalPtr(obj.GoPointer())
	}
	if obj := builder.GetObject("plan_warnings_box"); obj != nil {
		p.warningsBox = gtk.BoxNewFromInternalPtr(obj.GoPointer())
	}

	p.rowHookStatus = getActionRow(builder, "row_hook_status")
	p.rowPreviewDLLChain = getActionRow(builder, "row_preview_dll_chain")
	p.rowPreviewOverrides = getActionRow(builder, "row_preview_overrides")
	p.rowPreviewCommand = getActionRow(builder, "row_preview_command")

	p.rowExecutable = getActionRow(builder, "row_executable")
	p.rowTargetDir = getActionRow(builder, "row_target_dir")
	p.rowAPIs = getActionRow(builder, "row_apis")
	p.rowEngine = getActionRow(builder, "row_engine")
	p.rowUpscalers = getActionRow(builder, "row_upscalers")
	p.rowAntiCheat = getActionRow(builder, "row_anticheat")
	p.rowAppID = getActionRow(builder, "row_appid")
	p.rowInstallDir = getActionRow(builder, "row_install_dir")
	p.rowPrefix = getActionRow(builder, "row_prefix")
	p.rowProton = getActionRow(builder, "row_proton")
	p.rowExistingMods = getActionRow(builder, "row_existing_mods")

	p.btnOpenTargetDir = getButton(builder, "btn_open_target_dir")
	p.btnOpenInstallDir = getButton(builder, "btn_open_install_dir")
	p.btnOpenPrefix = getButton(builder, "btn_open_prefix")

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
	p.infoDialog.Present(&parent.Widget)
}

func (p *detailPreview) renderPlan(plan planner.Plan) {
	setRowSubtitle(p.rowPreviewDLLChain, plan.DLLChainSummary())
	if plan.WineDLLOverrides != "" {
		setRowSubtitle(p.rowPreviewOverrides, plan.WineDLLOverrides)
	} else {
		setRowSubtitle(p.rowPreviewOverrides, "None")
	}
	setRowSubtitle(p.rowPreviewCommand, plan.CommandPreview())
	p.renderWarnings(plan.Warnings)
}

func (p *detailPreview) renderHookStatus(launchOptions string) {
	opts := strings.TrimSpace(launchOptions)
	switch {
	case steam.IsHooked(opts):
		setRowSubtitle(p.rowHookStatus, "Configured: "+opts)
	case opts != "":
		setRowSubtitle(p.rowHookStatus, "Not linked (current: "+opts+")")
	default:
		setRowSubtitle(p.rowHookStatus, "Not configured")
	}
}

func (p *detailPreview) renderWarnings(warnings []planner.Warning) {
	if p.warningsBox == nil {
		return
	}
	clearBoxChildren(p.warningsBox)

	if len(warnings) == 0 {
		p.warningsBox.SetVisible(false)
		return
	}

	for _, w := range warnings {
		card := gtk.NewBox(gtk.OrientationHorizontalValue, 10)
		card.AddCssClass("plan-warning-card")
		iconName := "dialog-warning-symbolic"
		switch w.Severity {
		case planner.SeverityDanger:
			card.AddCssClass("plan-warning-danger")
			iconName = "dialog-error-symbolic"
		case planner.SeverityInfo:
			card.AddCssClass("plan-warning-info")
			iconName = "dialog-information-symbolic"
		}

		icon := gtk.NewImageFromIconName(iconName)
		icon.SetPixelSize(18)
		icon.SetValign(gtk.AlignCenterValue)
		card.Append(&icon.Widget)

		lbl := gtk.NewLabel(w.Message)
		lbl.SetXalign(0)
		lbl.SetWrap(true)
		lbl.SetHexpand(true)
		card.Append(&lbl.Widget)

		p.warningsBox.Append(&card.Widget)
	}
	p.warningsBox.SetVisible(true)
}

func (p *detailPreview) renderInspection(entry GameEntry) {
	game := entry.Game
	analysis := entry.Analysis

	exeText := "Not detected"
	if analysis.PrimaryRelExe != "" {
		archLabel := string(analysis.Arch)
		if analysis.IsNativeLinux {
			archLabel = "Native Linux"
		}
		if archLabel != "" && archLabel != string(inspect.ArchUnknown) {
			exeText = fmt.Sprintf("%s (%s)", analysis.PrimaryRelExe, archLabel)
		} else {
			exeText = analysis.PrimaryRelExe
		}
	}
	setRowSubtitle(p.rowExecutable, exeText)
	setRowSubtitle(p.rowTargetDir, fallbackDash(analysis.TargetDir))
	setRowSubtitle(p.rowAPIs, joinAPINames(analysis.GraphicsAPIs))
	setRowSubtitle(p.rowEngine, fallbackUnknown(string(analysis.Engine)))
	setRowSubtitle(p.rowUpscalers, joinUpscalerNames(analysis.Upscalers))
	if analysis.HasAntiCheat() {
		setRowSubtitle(p.rowAntiCheat, joinAntiCheatNames(analysis.AntiCheat))
	} else {
		setRowSubtitle(p.rowAntiCheat, "None detected")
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

func getButton(builder *gtk.Builder, id string) *gtk.Button {
	obj := builder.GetObject(id)
	if obj == nil {
		return nil
	}
	return gtk.ButtonNewFromInternalPtr(obj.GoPointer())
}

func getActionRow(builder *gtk.Builder, id string) *adw.ActionRow {
	obj := builder.GetObject(id)
	if obj == nil {
		return nil
	}
	return adw.ActionRowNewFromInternalPtr(obj.GoPointer())
}

func setRowSubtitle(row *adw.ActionRow, text string) {
	if row != nil {
		row.SetSubtitle(text)
	}
}

func fallbackDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "—"
	}
	return s
}

func fallbackUnknown(s string) string {
	if strings.TrimSpace(s) == "" {
		return "Unknown"
	}
	return s
}

func joinAPINames(apis []inspect.GraphicsAPI) string {
	if len(apis) == 0 {
		return "Unknown"
	}
	parts := make([]string, len(apis))
	for i, a := range apis {
		parts[i] = string(a)
	}
	return strings.Join(parts, ", ")
}

func joinUpscalerNames(upscalers []inspect.Upscaler) string {
	if len(upscalers) == 0 {
		return "None detected"
	}
	parts := make([]string, len(upscalers))
	for i, u := range upscalers {
		parts[i] = string(u)
	}
	return strings.Join(parts, ", ")
}

func joinAntiCheatNames(acs []inspect.AntiCheat) string {
	if len(acs) == 0 {
		return "None detected"
	}
	parts := make([]string, len(acs))
	for i, ac := range acs {
		parts[i] = string(ac)
	}
	return strings.Join(parts, ", ")
}
