package ui

import (
	"fmt"
	"path"
	"strings"

	"codeberg.org/puregotk/puregotk/v4/adw"
	"codeberg.org/puregotk/puregotk/v4/gtk"
	"github.com/phergul/solas/internal/catalog"
	"github.com/phergul/solas/internal/inspect"
)

func (p *detailPreview) initInfoDialog(builder *gtk.Builder) {
	p.infoDialog = getWidget(builder, "info_dialog", adw.PreferencesDialogNewFromInternalPtr)
	p.rowExecutable = getActionRow(builder, "row_executable")
	p.rowExecutables = getExpanderRow(builder, "row_executables")
	p.rowTargetDir = getActionRow(builder, "row_target_dir")
	p.rowAPIs = getActionRow(builder, "row_apis")
	p.rowEngine = getActionRow(builder, "row_engine")
	p.rowUpscalers = getActionRow(builder, "row_upscalers")
	p.rowAntiCheat = getActionRow(builder, "row_anticheat")
	p.rowRenoDXMatch = getActionRow(builder, "row_renodx_match")
	p.rowLumaMatch = getActionRow(builder, "row_luma_match")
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
	if entry.Luma != nil {
		matchText := entry.Luma.AssetName
		if entry.Luma.Generic {
			matchText = fmt.Sprintf("%s (Generic %s fallback)", matchText, entry.Luma.EngineLabel())
		}
		setRowSubtitle(p.rowLumaMatch, matchText)
	} else {
		setRowSubtitle(p.rowLumaMatch, "None")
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
