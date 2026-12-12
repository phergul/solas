package ui

import (
	"fmt"
	"strings"

	"codeberg.org/puregotk/puregotk/v4/adw"
	"codeberg.org/puregotk/puregotk/v4/gtk"
	"github.com/phergul/solas/internal/inspect"
)

// Detail owns the read-only hero banner and inspection metadata pane.
type Detail struct {
	headerTitle *adw.WindowTitle
	stack       *gtk.Stack
	emptyPage   *adw.StatusPage

	heroPicture    *gtk.Picture
	heroLogoWrap   *gtk.Overlay
	heroLogoSpacer *gtk.Box
	heroLogo       *gtk.Picture
	heroTitle      *gtk.Label
	heroBadges     *gtk.Box
	logos          logoCache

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
}

func newDetail(builder *gtk.Builder) *Detail {
	d := &Detail{
		logos: make(logoCache),
	}

	if obj := builder.GetObject("detail_title"); obj != nil {
		d.headerTitle = adw.WindowTitleNewFromInternalPtr(obj.GoPointer())
	}
	if obj := builder.GetObject("detail_stack"); obj != nil {
		d.stack = gtk.StackNewFromInternalPtr(obj.GoPointer())
	}
	if obj := builder.GetObject("detail_empty"); obj != nil {
		d.emptyPage = adw.StatusPageNewFromInternalPtr(obj.GoPointer())
	}
	if obj := builder.GetObject("hero_picture"); obj != nil {
		d.heroPicture = gtk.PictureNewFromInternalPtr(obj.GoPointer())
	}
	if obj := builder.GetObject("hero_logo_wrap"); obj != nil {
		d.heroLogoWrap = gtk.OverlayNewFromInternalPtr(obj.GoPointer())
	}
	if obj := builder.GetObject("hero_logo_spacer"); obj != nil {
		d.heroLogoSpacer = gtk.BoxNewFromInternalPtr(obj.GoPointer())
	}
	if obj := builder.GetObject("hero_logo"); obj != nil {
		d.heroLogo = gtk.PictureNewFromInternalPtr(obj.GoPointer())
	}
	if obj := builder.GetObject("hero_title"); obj != nil {
		d.heroTitle = gtk.LabelNewFromInternalPtr(obj.GoPointer())
	}
	if obj := builder.GetObject("hero_badges_box"); obj != nil {
		d.heroBadges = gtk.BoxNewFromInternalPtr(obj.GoPointer())
	}

	d.rowExecutable = getActionRow(builder, "row_executable")
	d.rowTargetDir = getActionRow(builder, "row_target_dir")
	d.rowAPIs = getActionRow(builder, "row_apis")
	d.rowEngine = getActionRow(builder, "row_engine")
	d.rowUpscalers = getActionRow(builder, "row_upscalers")
	d.rowAntiCheat = getActionRow(builder, "row_anticheat")
	d.rowAppID = getActionRow(builder, "row_appid")
	d.rowInstallDir = getActionRow(builder, "row_install_dir")
	d.rowPrefix = getActionRow(builder, "row_prefix")
	d.rowProton = getActionRow(builder, "row_proton")
	d.rowExistingMods = getActionRow(builder, "row_existing_mods")

	return d
}

func (d *Detail) ShowEmpty(title, description string) {
	if d.headerTitle != nil {
		d.headerTitle.SetTitle("")
		d.headerTitle.SetSubtitle("")
	}
	if d.emptyPage != nil {
		if title != "" {
			d.emptyPage.SetTitle(title)
		}
		if description != "" {
			d.emptyPage.SetDescription(description)
		}
	}
	if d.stack != nil {
		d.stack.SetVisibleChildName("empty")
	}
}

func (d *Detail) ShowGame(entry GameEntry) {
	game := entry.Game
	analysis := entry.Analysis

	if d.headerTitle != nil {
		d.headerTitle.SetTitle(game.Name)
		d.headerTitle.SetSubtitle("App ID " + game.AppID)
	}

	// Hero background: prefer library_hero, fallback to capsule, otherwise gradient backdrop.
	if d.heroPicture != nil {
		heroPath := game.Artwork.Hero
		if heroPath == "" {
			heroPath = game.Artwork.Capsule
		}
		if heroPath != "" {
			d.heroPicture.SetFilename(heroPath)
		} else {
			d.heroPicture.SetPaintable(nil)
		}
	}

	// Hero logo vs text title fallback.
	if game.Artwork.Logo != "" && d.heroLogo != nil && d.heroLogoWrap != nil {
		if logo, ok := d.logos.loadTrimmed(game.Artwork.Logo); ok {
			if d.heroLogoSpacer != nil {
				d.heroLogoSpacer.SetSizeRequest(logo.dispW, logo.dispH)
			}
			d.heroLogo.SetPaintable(logo.texture)
		} else {
			if d.heroLogoSpacer != nil {
				d.heroLogoSpacer.SetSizeRequest(heroLogoMaxWidth, heroLogoMaxHeight)
			}
			d.heroLogo.SetFilename(game.Artwork.Logo)
		}
		d.heroLogoWrap.SetVisible(true)
		if d.heroTitle != nil {
			d.heroTitle.SetVisible(false)
		}
	} else {
		if d.heroLogo != nil {
			d.heroLogo.SetPaintable(nil)
		}
		if d.heroLogoWrap != nil {
			d.heroLogoWrap.SetVisible(false)
		}
		if d.heroTitle != nil {
			d.heroTitle.SetText(game.Name)
			d.heroTitle.SetVisible(true)
		}
	}

	// Hero badge pills.
	d.populateHeroBadges(entry)

	// Binary & Engine rows.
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
	setRowSubtitle(d.rowExecutable, exeText)
	setRowSubtitle(d.rowTargetDir, fallbackDash(analysis.TargetDir))
	setRowSubtitle(d.rowAPIs, joinAPINames(analysis.GraphicsAPIs))
	setRowSubtitle(d.rowEngine, fallbackUnknown(string(analysis.Engine)))
	setRowSubtitle(d.rowUpscalers, joinUpscalerNames(analysis.Upscalers))
	if analysis.HasAntiCheat() {
		setRowSubtitle(d.rowAntiCheat, joinAntiCheatNames(analysis.AntiCheat))
	} else {
		setRowSubtitle(d.rowAntiCheat, "None detected")
	}

	// Steam & Proton rows.
	setRowSubtitle(d.rowAppID, game.AppID)
	setRowSubtitle(d.rowInstallDir, fallbackDash(game.InstallDir))
	if game.PrefixPath != "" {
		setRowSubtitle(d.rowPrefix, game.PrefixPath)
	} else if analysis.IsNativeLinux {
		setRowSubtitle(d.rowPrefix, "Not applicable (Native Linux)")
	} else {
		setRowSubtitle(d.rowPrefix, "Not initialized")
	}
	if game.ProtonVersion != "" {
		setRowSubtitle(d.rowProton, game.ProtonVersion)
	} else if analysis.IsNativeLinux {
		setRowSubtitle(d.rowProton, "Native Linux")
	} else {
		setRowSubtitle(d.rowProton, "Unknown")
	}
	if len(analysis.ExistingModFiles) > 0 {
		setRowSubtitle(d.rowExistingMods, strings.Join(analysis.ExistingModFiles, ", "))
	} else {
		setRowSubtitle(d.rowExistingMods, "None detected")
	}

	if d.stack != nil {
		d.stack.SetVisibleChildName("game")
	}
}

func (d *Detail) populateHeroBadges(entry GameEntry) {
	if d.heroBadges == nil {
		return
	}
	clearBoxChildren(d.heroBadges)

	addPill := func(text string) {
		lbl := gtk.NewLabel(text)
		lbl.AddCssClass("caption")
		lbl.AddCssClass("hero-pill")
		d.heroBadges.Append(&lbl.Widget)
	}

	if entry.Analysis.IsNativeLinux {
		addPill("Native Linux")
	} else if entry.Analysis.Arch != "" && entry.Analysis.Arch != inspect.ArchUnknown {
		addPill(string(entry.Analysis.Arch))
	}

	for _, api := range entry.Analysis.GraphicsAPIs {
		addPill(string(api))
	}

	if entry.Analysis.Engine != "" && entry.Analysis.Engine != inspect.EngineUnknown {
		addPill(string(entry.Analysis.Engine))
	}

	if entry.Game.ProtonVersion != "" {
		addPill("Proton " + entry.Game.ProtonVersion)
	}

	for _, ac := range entry.Analysis.AntiCheat {
		pill := gtk.NewBox(gtk.OrientationHorizontalValue, 5)
		pill.SetValign(gtk.AlignCenterValue)
		pill.AddCssClass("hero-pill-warning")
		pill.SetTooltipText(fmt.Sprintf(
			"Anti-cheat detected (%s) — DLL injection may be blocked or trigger bans",
			ac,
		))

		icon := gtk.NewImageFromIconName("dialog-warning-symbolic")
		icon.SetPixelSize(13)
		icon.SetValign(gtk.AlignCenterValue)
		pill.Append(&icon.Widget)

		lbl := gtk.NewLabel(string(ac))
		lbl.AddCssClass("caption")
		pill.Append(&lbl.Widget)

		d.heroBadges.Append(&pill.Widget)
	}
}

func clearBoxChildren(box *gtk.Box) {
	for {
		child := box.GetFirstChild()
		if child == nil {
			break
		}
		box.Remove(child)
	}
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
