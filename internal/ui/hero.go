package ui

import (
	"context"
	"fmt"
	"strings"

	"codeberg.org/puregotk/puregotk/v4/gdk"
	"codeberg.org/puregotk/puregotk/v4/gtk"
	"github.com/phergul/solas/internal/inspect"
)

const (
	heroHeightCompact = 132
	heroHeightArtwork = 220
)

type heroArtResult struct {
	appID    string
	heroPath string
	heroImg  decodedRGBA
	logoPath string
	logoImg  decodedRGBA
}

func (d *Detail) renderHero(entry GameEntry) {
	game := entry.Game

	heroPath := game.Artwork.Hero
	if heroPath == "" {
		heroPath = game.Artwork.Capsule
	}
	logoPath := game.Artwork.Logo

	needHeroAsync := false
	hasHeroArt := false
	if d.heroPicture != nil {
		d.heroPicture.SetAlternativeText(game.Name + " artwork")
		if heroPath == "" {
			d.heroPicture.SetPaintable((*gdk.PaintableBase)(nil))
		} else if cached, ok := d.heroes.get(heroPath); ok {
			if cached.texture != nil {
				d.heroPicture.SetPaintable(cached.texture)
				hasHeroArt = true
			} else {
				d.heroPicture.SetPaintable((*gdk.PaintableBase)(nil))
			}
		} else {
			d.heroPicture.SetPaintable((*gdk.PaintableBase)(nil))
			needHeroAsync = true
		}
	}
	d.setHeroBackdropHeight(hasHeroArt)

	needLogoAsync := false
	if logoPath != "" && d.heroLogo != nil && d.heroLogoWrap != nil {
		d.heroLogo.SetAlternativeText(game.Name)
		if cached, ok := d.logos.get(logoPath); ok {
			d.applyCachedLogo(cached)
		} else {
			d.heroLogo.SetPaintable((*gdk.PaintableBase)(nil))
			d.heroLogoWrap.SetVisible(false)
			if d.heroTitle != nil {
				d.heroTitle.SetText(game.Name)
				d.heroTitle.SetVisible(true)
			}
			needLogoAsync = true
		}
	} else {
		if d.heroLogo != nil {
			d.heroLogo.SetPaintable((*gdk.PaintableBase)(nil))
		}
		if d.heroLogoWrap != nil {
			d.heroLogoWrap.SetVisible(false)
		}
		if d.heroTitle != nil {
			d.heroTitle.SetText(game.Name)
			d.heroTitle.SetVisible(true)
		}
	}

	d.artCancelMu.Lock()
	if d.artCancel != nil {
		d.artCancel()
		d.artCancel = nil
	}
	var reqCtx context.Context
	if needHeroAsync || needLogoAsync {
		parentCtx := d.appCtx
		if parentCtx == nil {
			parentCtx = context.Background()
		}
		reqCtx, d.artCancel = context.WithCancel(parentCtx)
	}
	d.artCancelMu.Unlock()

	gen := d.artSlot.nextGen()
	if needHeroAsync || needLogoAsync {
		appID := game.AppID
		go func() {
			var res heroArtResult
			res.appID = appID
			if needHeroAsync && reqCtx.Err() == nil {
				res.heroPath = heroPath
				res.heroImg = decodeImageRGBA(heroPath)
			}
			if needLogoAsync && reqCtx.Err() == nil {
				res.logoPath = logoPath
				res.logoImg = decodeTrimmedLogo(logoPath)
			}
			if reqCtx.Err() != nil {
				return
			}
			d.artSlot.deliver(gen, res)
		}()
	}

	d.populateHeroBadges(entry)
}

func (d *Detail) cancelHeroArt() {
	d.artCancelMu.Lock()
	if d.artCancel != nil {
		d.artCancel()
		d.artCancel = nil
	}
	d.artCancelMu.Unlock()
	d.artSlot.invalidate()
}

func (d *Detail) applyCachedLogo(cached cachedLogo) {
	if cached.texture != nil {
		if d.heroLogoSpacer != nil {
			d.heroLogoSpacer.SetSizeRequest(min(cached.dispW, 260), cached.dispH)
		}
		d.heroLogo.SetPaintable(cached.texture)
		d.heroLogoWrap.SetVisible(true)
		if d.heroTitle != nil {
			d.heroTitle.SetVisible(false)
		}
		return
	}
	d.heroLogo.SetPaintable((*gdk.PaintableBase)(nil))
	d.heroLogoWrap.SetVisible(false)
	if d.heroTitle != nil {
		d.heroTitle.SetText(d.current.Game.Name)
		d.heroTitle.SetVisible(true)
	}
}

func (d *Detail) applyPendingHeroArt(res heroArtResult) {
	if !d.hasCurrent || d.current.Game.AppID != res.appID {
		return
	}

	if res.heroPath != "" && d.heroPicture != nil {
		if tex := buildTexture(res.heroImg); tex != nil {
			d.heroes.put(res.heroPath, cachedTexture{texture: tex})
			d.heroPicture.SetPaintable(tex)
			d.setHeroBackdropHeight(true)
		} else {
			d.heroes.put(res.heroPath, cachedTexture{failed: true})
			d.heroPicture.SetPaintable((*gdk.PaintableBase)(nil))
			d.setHeroBackdropHeight(false)
		}
	}

	if res.logoPath != "" && d.heroLogo != nil && d.heroLogoWrap != nil {
		if tex := buildTexture(res.logoImg); tex != nil {
			dispW, dispH := res.logoImg.dispW, res.logoImg.dispH
			if !res.logoImg.ok {
				dispW, dispH = fitLogoSize(int(tex.GetWidth()), int(tex.GetHeight()))
			}
			entry := cachedLogo{
				texture: tex,
				dispW:   dispW,
				dispH:   dispH,
			}
			d.logos.put(res.logoPath, entry)
			d.applyCachedLogo(entry)
		} else {
			entry := cachedLogo{failed: true}
			d.logos.put(res.logoPath, entry)
			d.applyCachedLogo(entry)
		}
	}
}

func (d *Detail) setHeroBackdropHeight(hasArtwork bool) {
	if d.heroBackdrop == nil {
		return
	}
	if hasArtwork {
		d.heroBackdrop.SetSizeRequest(-1, heroHeightArtwork)
		return
	}
	d.heroBackdrop.SetSizeRequest(-1, heroHeightCompact)
}

func (d *Detail) populateHeroBadges(entry GameEntry) {
	if d.heroBadges == nil {
		return
	}
	d.heroBadges.RemoveAll()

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

	if len(entry.Analysis.GraphicsAPIs) > 0 {
		lbl := gtk.NewLabel(string(entry.Analysis.GraphicsAPIs[0]))
		lbl.AddCssClass("caption")
		lbl.AddCssClass("hero-pill")
		if len(entry.Analysis.GraphicsAPIs) > 1 {
			lbl.SetTooltipText("Detected APIs: " + joinStringTypes(entry.Analysis.GraphicsAPIs, "Unknown"))
		}
		d.heroBadges.Append(&lbl.Widget)
	}

	if entry.Analysis.Engine != "" && entry.Analysis.Engine != inspect.EngineUnknown {
		addPill(string(entry.Analysis.Engine))
	}

	if entry.Game.ProtonVersion != "" {
		addPill(formatProtonLabel(entry.Game.ProtonVersion))
	}

	if entry.RenoDX != nil {
		pillText := "RenoDX"
		tooltip := "RenoDX addon available: " + entry.RenoDX.AddonName
		if entry.RenoDX.Generic {
			pillText = "RenoDX (Generic)"
			tooltip = fmt.Sprintf("Generic %s fallback: %s", entry.RenoDX.EngineLabel(), entry.RenoDX.AddonName)
		}
		lbl := gtk.NewLabel(pillText)
		lbl.AddCssClass("caption")
		lbl.AddCssClass("hero-pill-accent")
		lbl.SetTooltipText(tooltip)
		d.heroBadges.Append(&lbl.Widget)
	}

	if entry.Luma != nil {
		pillText := "Luma"
		tooltip := "Luma release available: " + entry.Luma.AssetName
		if entry.Luma.Generic {
			pillText = "Luma (Generic)"
			tooltip = fmt.Sprintf("Generic %s fallback: %s", entry.Luma.EngineLabel(), entry.Luma.AssetName)
		}
		lbl := gtk.NewLabel(pillText)
		lbl.AddCssClass("caption")
		lbl.AddCssClass("hero-pill-accent")
		lbl.SetTooltipText(tooltip)
		d.heroBadges.Append(&lbl.Widget)
	}

	for _, ac := range entry.Analysis.AntiCheat {
		pill := gtk.NewBox(gtk.OrientationHorizontalValue, 5)
		pill.SetValign(gtk.AlignCenterValue)
		pill.AddCssClass("hero-pill-warning")
		pill.SetTooltipText(fmt.Sprintf(
			"Anti-cheat detected (%s): DLL injection may be blocked or trigger bans",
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

func formatProtonLabel(version string) string {
	v := strings.TrimSpace(version)
	if v == "" {
		return ""
	}
	if strings.Contains(strings.ToLower(v), "proton") {
		return v
	}
	return "Proton " + v
}
