package ui

import (
	"fmt"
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
	warningsBox *gtk.Box

	rowHookStatus      *adw.ActionRow
	rowLaunchPreview   *adw.ExpanderRow
	rowPreviewDLLChain *adw.ActionRow
	rowPreviewCommand  *adw.ActionRow

	rowExecutable   *adw.ActionRow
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

	openPath     func(string) error
	targetDir    string
	installDir   string
	prefixPath   string
	lastWarnings []planner.Warning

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
	p.rowLaunchPreview = getExpanderRow(builder, "row_launch_preview")
	p.rowPreviewDLLChain = getActionRow(builder, "row_preview_dll_chain")
	p.rowPreviewCommand = getActionRow(builder, "row_preview_command")

	p.rowExecutable = getActionRow(builder, "row_executable")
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
	if p.rowLaunchPreview != nil {
		p.rowLaunchPreview.SetSubtitle(summarizePlan(plan))
	}
	setRowSubtitle(p.rowPreviewCommand, plan.CommandPreview())
	if p.rowPreviewDLLChain != nil {
		hasChain := plan.PrimaryProxy.Filename != ""
		p.rowPreviewDLLChain.SetVisible(hasChain)
		if hasChain {
			p.rowPreviewDLLChain.SetSubtitle(plan.DLLChainSummary())
		}
	}
	p.renderWarnings(plan.Warnings)
}

func (p *detailPreview) renderHookStatus(launchOptions string) {
	opts := strings.TrimSpace(launchOptions)
	switch {
	case steam.IsHooked(opts):
		setRowSubtitle(p.rowHookStatus, "Linked: "+opts)
	case opts != "":
		setRowSubtitle(p.rowHookStatus, "Not linked (current: "+opts+")")
	default:
		setRowSubtitle(p.rowHookStatus, "Not linked")
	}
}

func summarizePlan(plan planner.Plan) string {
	var parts []string

	envCount := len(plan.Env)
	if plan.PrimaryProxy.Filename != "" && plan.WineDLLOverrides != "" {
		if _, ok := plan.Env["WINEDLLOVERRIDES"]; ok {
			envCount--
		}
	}
	switch envCount {
	case 0:
	case 1:
		parts = append(parts, "1 env var")
	default:
		parts = append(parts, fmt.Sprintf("%d env vars", envCount))
	}

	for _, w := range extractWrapperNames(plan.Wrappers) {
		parts = append(parts, w)
	}

	if plan.PrimaryProxy.Filename != "" {
		providers := []string{plan.PrimaryProxy.Provider}
		for _, f := range plan.ChainedFiles {
			if f.Role != "dependency" && f.Provider != "" {
				providers = append(providers, f.Provider)
			}
		}
		parts = append(parts, fmt.Sprintf("%s (%s)", plan.PrimaryProxy.Filename, strings.Join(providers, " + ")))
	}

	switch len(plan.ExtraArgs) {
	case 0:
	case 1:
		parts = append(parts, "1 game arg")
	default:
		parts = append(parts, fmt.Sprintf("%d game args", len(plan.ExtraArgs)))
	}

	if len(parts) == 0 {
		return "No launch overrides configured"
	}
	return strings.Join(parts, ", ")
}

func extractWrapperNames(wrappers []string) []string {
	var names []string
	for _, tok := range wrappers {
		switch tok {
		case "gamescope", "gamemoderun", "mangohud":
			names = append(names, tok)
		}
	}
	return names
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
		p.warningsBox.SetVisible(false)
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
	if entry.RenoDX != nil {
		matchText := entry.RenoDX.AddonName
		if entry.RenoDX.Generic {
			engineLabel := entry.RenoDX.GameName
			if engineLabel == "" {
				engineLabel = "Engine"
			}
			matchText = fmt.Sprintf("%s (Generic %s fallback)", matchText, engineLabel)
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
