package ui

import (
	"context"
	"fmt"

	"codeberg.org/puregotk/puregotk/v4/gdk"
	"codeberg.org/puregotk/puregotk/v4/glib"
	"codeberg.org/puregotk/puregotk/v4/gtk"
	"github.com/phergul/solas/internal/inspect"
)

type heroArtResult struct {
	gen      uint64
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
	if d.heroPicture != nil {
		d.heroPicture.SetAlternativeText(game.Name + " artwork")
		if heroPath == "" {
			d.heroPicture.SetPaintable((*gdk.PaintableBase)(nil))
		} else if cached, ok := d.heroes.get(heroPath); ok {
			if cached.texture != nil {
				d.heroPicture.SetPaintable(cached.texture)
			} else {
				d.heroPicture.SetFilename(heroPath)
			}
		} else {
			d.heroPicture.SetPaintable((*gdk.PaintableBase)(nil))
			needHeroAsync = true
		}
	}

	needLogoAsync := false
	if logoPath != "" && d.heroLogo != nil && d.heroLogoWrap != nil {
		d.heroLogo.SetAlternativeText(game.Name + " logo")
		if cached, ok := d.logos.get(logoPath); ok {
			d.applyCachedLogo(logoPath, cached)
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

	d.artMu.Lock()
	if d.artCancel != nil {
		d.artCancel()
		d.artCancel = nil
	}
	d.artGen++
	gen := d.artGen
	d.pendingArt = nil
	var reqCtx context.Context
	if needHeroAsync || needLogoAsync {
		parentCtx := d.appCtx
		if parentCtx == nil {
			parentCtx = context.Background()
		}
		reqCtx, d.artCancel = context.WithCancel(parentCtx)
	}
	d.artMu.Unlock()

	if needHeroAsync || needLogoAsync {
		appID := game.AppID
		go func() {
			var res heroArtResult
			res.gen = gen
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
			d.artMu.Lock()
			if gen != d.artGen {
				d.artMu.Unlock()
				return
			}
			d.pendingArt = &res
			d.artMu.Unlock()
			glib.IdleAdd(&d.onHeroArtReady, 0)
		}()
	}

	d.populateHeroBadges(entry)
}

func (d *Detail) cancelHeroArt() {
	d.artMu.Lock()
	if d.artCancel != nil {
		d.artCancel()
		d.artCancel = nil
	}
	d.artGen++
	d.pendingArt = nil
	d.artMu.Unlock()
}

func (d *Detail) applyCachedLogo(logoPath string, cached cachedLogo) {
	if cached.texture != nil {
		if d.heroLogoSpacer != nil {
			d.heroLogoSpacer.SetSizeRequest(min(cached.dispW, 260), cached.dispH)
		}
		d.heroLogo.SetPaintable(cached.texture)
	} else {
		if d.heroLogoSpacer != nil {
			d.heroLogoSpacer.SetSizeRequest(min(heroLogoMaxWidth, 260), heroLogoMaxHeight)
		}
		d.heroLogo.SetFilename(logoPath)
	}
	d.heroLogoWrap.SetVisible(true)
	if d.heroTitle != nil {
		d.heroTitle.SetVisible(false)
	}
}

func (d *Detail) applyPendingHeroArt() {
	d.artMu.Lock()
	res := d.pendingArt
	d.pendingArt = nil
	curGen := d.artGen
	d.artMu.Unlock()

	if res == nil || res.gen != curGen || !d.hasCurrent || d.current.Game.AppID != res.appID {
		return
	}

	if res.heroPath != "" && d.heroPicture != nil {
		if tex := buildMemoryTexture(res.heroImg); tex != nil {
			d.heroes.put(res.heroPath, cachedTexture{texture: tex})
			d.heroPicture.SetPaintable(tex)
		} else {
			d.heroes.put(res.heroPath, cachedTexture{failed: true})
			d.heroPicture.SetFilename(res.heroPath)
		}
	}

	if res.logoPath != "" && d.heroLogo != nil && d.heroLogoWrap != nil {
		if tex := buildMemoryTexture(res.logoImg); tex != nil {
			entry := cachedLogo{
				texture: tex,
				dispW:   res.logoImg.dispW,
				dispH:   res.logoImg.dispH,
			}
			d.logos.put(res.logoPath, entry)
			d.applyCachedLogo(res.logoPath, entry)
		} else {
			entry := cachedLogo{failed: true}
			d.logos.put(res.logoPath, entry)
			d.applyCachedLogo(res.logoPath, entry)
		}
	}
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
		addPill("Proton " + entry.Game.ProtonVersion)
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
