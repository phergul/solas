package ui

import (
	"codeberg.org/puregotk/puregotk/v4/gdk"
	"codeberg.org/puregotk/puregotk/v4/gtk"
	"codeberg.org/puregotk/puregotk/v4/pango"
)

func (s *Sidebar) setupListView() {
	s.model = gtk.NewStringList(nil)
	s.selection = gtk.NewSingleSelection(s.model)
	s.selection.SetAutoselect(true)
	s.selection.SetCanUnselect(false)

	s.factory = gtk.NewSignalListItemFactory()
	s.cbFactorySetup = func(_ gtk.SignalListItemFactory, itemPtr uintptr) {
		if itemPtr == 0 {
			return
		}
		li := gtk.ListItemNewFromInternalPtr(itemPtr)
		outer, rw := buildSidebarRowWidgets()
		li.SetChild(&outer.Widget)
		s.rowWidgets[itemPtr] = rw
	}
	s.factory.ConnectSetup(&s.cbFactorySetup)

	s.cbFactoryBind = func(_ gtk.SignalListItemFactory, itemPtr uintptr) {
		if itemPtr == 0 {
			return
		}
		rw := s.rowWidgets[itemPtr]
		if rw == nil {
			return
		}
		li := gtk.ListItemNewFromInternalPtr(itemPtr)
		obj := li.GetItem()
		if obj == nil {
			return
		}
		defer obj.Unref()
		appID := gtk.StringObjectNewFromInternalPtr(obj.GoPointer()).GetString()
		s.bindRowWidgets(rw, appID)
	}
	s.factory.ConnectBind(&s.cbFactoryBind)

	s.cbFactoryUnbind = func(_ gtk.SignalListItemFactory, itemPtr uintptr) {
		if itemPtr == 0 {
			return
		}
		rw := s.rowWidgets[itemPtr]
		if rw == nil {
			return
		}
		if rw.appID != "" && s.boundByAppID[rw.appID] == rw {
			delete(s.boundByAppID, rw.appID)
		}
		rw.appID = ""
		rw.capsule = ""
		rw.pic.SetPaintable((*gdk.PaintableBase)(nil))
	}
	s.factory.ConnectUnbind(&s.cbFactoryUnbind)

	s.cbFactoryTeardown = func(_ gtk.SignalListItemFactory, itemPtr uintptr) {
		if itemPtr == 0 {
			return
		}
		if rw := s.rowWidgets[itemPtr]; rw != nil {
			if rw.appID != "" && s.boundByAppID[rw.appID] == rw {
				delete(s.boundByAppID, rw.appID)
			}
			delete(s.rowWidgets, itemPtr)
		}
	}
	s.factory.ConnectTeardown(&s.cbFactoryTeardown)

	s.listView.SetModel(s.selection)
	s.listView.SetFactory(&s.factory.ListItemFactory)

	s.cbSelectionNotify = connectPropNotify(&s.selection.Object, "selected-item", &s.suppressSelection, func() {
		s.handleSelectionChanged()
	})

	s.cbListActivate = func(_ gtk.ListView, pos uint32) {
		if int(pos) >= len(s.visibleIDs) {
			return
		}
		appID := s.visibleIDs[pos]
		entry, ok := s.entriesByID[appID]
		if !ok {
			return
		}
		if s.selectedID != entry.Game.AppID {
			s.selectedID = entry.Game.AppID
			if s.onSelect != nil {
				s.onSelect(entry)
			}
		}
		if s.onActivate != nil {
			s.onActivate(entry)
		}
	}
	s.listView.ConnectActivate(&s.cbListActivate)
}

func (s *Sidebar) handleSelectionChanged() {
	if s.selection == nil {
		return
	}
	pos := s.selection.GetSelected()
	if pos == gtk.INVALID_LIST_POSITION || int(pos) >= len(s.visibleIDs) {
		return
	}
	appID := s.visibleIDs[pos]
	entry, ok := s.entriesByID[appID]
	if !ok {
		return
	}
	if !s.forceNotify && s.selectedID == entry.Game.AppID {
		return
	}
	s.forceNotify = false
	s.selectedID = entry.Game.AppID
	if s.onSelect != nil {
		s.onSelect(entry)
	}
}

func (s *Sidebar) bindRowWidgets(rw *sidebarRowWidgets, appID string) {
	if rw.appID != "" && rw.appID != appID && s.boundByAppID[rw.appID] == rw {
		delete(s.boundByAppID, rw.appID)
	}
	entry, ok := s.entriesByID[appID]
	if !ok {
		rw.appID = ""
		rw.capsule = ""
		rw.nameLbl.SetText("")
		rw.badgesBox.SetVisible(false)
		rw.badgeConfigured.SetVisible(false)
		rw.badgeModded.SetVisible(false)
		rw.badgeDrifted.SetVisible(false)
		rw.badgeRenoDX.SetVisible(false)
		rw.badgeLuma.SetVisible(false)
		rw.driftIcon.SetVisible(false)
		rw.driftIcon.SetTooltipText("")
		rw.pic.SetPaintable((*gdk.PaintableBase)(nil))
		rw.pic.SetVisible(false)
		rw.fallbackIcon.SetVisible(true)
		return
	}

	rw.appID = appID
	rw.capsule = entry.Game.Artwork.Capsule
	s.boundByAppID[appID] = rw

	rw.nameLbl.SetText(entry.Game.Name)

	showDrifted := entry.Applied && entry.Drifted
	showModded := entry.Applied && !entry.Drifted
	showConfigured := entry.Configured && !entry.Applied
	showRenoDX := entry.RenoDX != nil
	showLuma := entry.Luma != nil
	rw.badgeConfigured.SetVisible(showConfigured)
	rw.badgeModded.SetVisible(showModded)
	rw.badgeDrifted.SetVisible(showDrifted)
	if showDrifted {
		tip := "Applied graphics mod files changed on disk. Select game to re-apply."
		if entry.DriftSummary != "" {
			tip = "Applied graphics mod files changed on disk (" + entry.DriftSummary + "). Select game to re-apply."
		}
		rw.badgeDrifted.SetTooltipText(tip)
	} else {
		rw.badgeDrifted.SetTooltipText("")
	}
	rw.badgeRenoDX.SetVisible(showRenoDX)
	if showRenoDX {
		tip := "RenoDX addon: " + entry.RenoDX.AddonName
		if entry.RenoDX.Generic {
			tip += " (generic fallback)"
		}
		rw.badgeRenoDX.SetTooltipText(tip)
	} else {
		rw.badgeRenoDX.SetTooltipText("")
	}
	rw.badgeLuma.SetVisible(showLuma)
	if showLuma {
		tip := "Luma release: " + entry.Luma.AssetName
		if entry.Luma.Generic {
			tip += " (generic fallback)"
		}
		rw.badgeLuma.SetTooltipText(tip)
	} else {
		rw.badgeLuma.SetTooltipText("")
	}
	rw.badgesBox.SetVisible(showConfigured || showModded || showDrifted || showRenoDX || showLuma)

	if entry.Drifted {
		tip := "Applied graphics mod files changed on disk. Select game to re-apply."
		if entry.DriftSummary != "" {
			tip = "Applied graphics mod files changed on disk (" + entry.DriftSummary + "). Select game to re-apply."
		}
		rw.driftIcon.SetTooltipText(tip)
		rw.driftIcon.SetVisible(true)
	} else {
		rw.driftIcon.SetVisible(false)
		rw.driftIcon.SetTooltipText("")
	}

	if rw.capsule == "" {
		rw.pic.SetPaintable((*gdk.PaintableBase)(nil))
		rw.pic.SetVisible(false)
		rw.fallbackIcon.SetVisible(true)
		return
	}

	if cached, hit := s.capsules.get(rw.capsule); hit {
		if cached.texture != nil {
			rw.fallbackIcon.SetVisible(false)
			rw.pic.SetVisible(true)
			rw.pic.SetPaintable(cached.texture)
		} else {
			rw.pic.SetPaintable((*gdk.PaintableBase)(nil))
			rw.pic.SetVisible(false)
			rw.fallbackIcon.SetVisible(true)
		}
		return
	}
	rw.fallbackIcon.SetVisible(false)
	rw.pic.SetVisible(true)
	rw.pic.SetPaintable((*gdk.PaintableBase)(nil))
}

func (s *Sidebar) refreshBoundRows() {
	for appID, rw := range s.boundByAppID {
		s.bindRowWidgets(rw, appID)
	}
}

func buildSidebarRowWidgets() (*gtk.Box, *sidebarRowWidgets) {
	outer := gtk.NewBox(gtk.OrientationHorizontalValue, 10)
	outer.AddCssClass("sidebar-row")
	outer.SetValign(gtk.AlignCenterValue)

	// Capsule thumbnail (2:3 ratio) using Overlay so image crops cleanly without stretching row.
	thumbWrap := gtk.NewOverlay()
	thumbWrap.SetOverflow(gtk.OverflowHiddenValue)
	thumbWrap.AddCssClass("sidebar-capsule")
	thumbWrap.SetValign(gtk.AlignCenterValue)

	spacer := gtk.NewBox(gtk.OrientationVerticalValue, 0)
	spacer.SetSizeRequest(34, 50)
	thumbWrap.SetChild(&spacer.Widget)

	pic := gtk.NewPicture()
	pic.SetContentFit(gtk.ContentFitCoverValue)
	pic.SetCanShrink(true)
	pic.SetVisible(false)
	thumbWrap.AddOverlay(&pic.Widget)

	fallbackIcon := gtk.NewImageFromIconName("applications-games-symbolic")
	fallbackIcon.SetPixelSize(18)
	fallbackIcon.SetHalign(gtk.AlignCenterValue)
	fallbackIcon.SetValign(gtk.AlignCenterValue)
	fallbackIcon.AddCssClass("dimmed")
	thumbWrap.AddOverlay(&fallbackIcon.Widget)

	outer.Append(&thumbWrap.Widget)

	textBox := gtk.NewBox(gtk.OrientationVerticalValue, 2)
	textBox.SetHexpand(true)
	textBox.SetValign(gtk.AlignCenterValue)

	nameLbl := gtk.NewLabel("")
	nameLbl.SetXalign(0)
	nameLbl.SetEllipsize(pango.EllipsizeEndValue)
	nameLbl.AddCssClass("sidebar-row-title")
	textBox.Append(&nameLbl.Widget)

	badgesBox := gtk.NewBox(gtk.OrientationHorizontalValue, 4)
	badgesBox.AddCssClass("sidebar-badges")
	badgesBox.SetVisible(false)

	makeBadge := func(label, cssClass, tooltip string) *gtk.Label {
		lbl := gtk.NewLabel(label)
		lbl.AddCssClass("sidebar-badge")
		lbl.AddCssClass(cssClass)
		if tooltip != "" {
			lbl.SetTooltipText(tooltip)
		}
		lbl.SetVisible(false)
		badgesBox.Append(&lbl.Widget)
		return lbl
	}
	badgeConfigured := makeBadge("Configured", "sidebar-badge-configured", "Has Solas tweaks or overrides")
	badgeModded := makeBadge("Modded", "sidebar-badge-applied", "Graphics mods are applied")
	badgeDrifted := makeBadge("Drifted", "sidebar-badge-drifted", "Applied graphics mod files changed on disk")
	badgeRenoDX := makeBadge("RenoDX", "sidebar-badge-renodx", "")
	badgeLuma := makeBadge("Luma", "sidebar-badge-luma", "")
	textBox.Append(&badgesBox.Widget)

	outer.Append(&textBox.Widget)

	driftIcon := gtk.NewImageFromIconName("dialog-warning-symbolic")
	driftIcon.SetPixelSize(16)
	driftIcon.SetValign(gtk.AlignCenterValue)
	driftIcon.AddCssClass("sidebar-drift-icon")
	driftIcon.SetVisible(false)
	outer.Append(&driftIcon.Widget)

	return outer, &sidebarRowWidgets{
		pic:             pic,
		fallbackIcon:    fallbackIcon,
		nameLbl:         nameLbl,
		badgesBox:       badgesBox,
		badgeConfigured: badgeConfigured,
		badgeModded:     badgeModded,
		badgeDrifted:    badgeDrifted,
		badgeRenoDX:     badgeRenoDX,
		badgeLuma:       badgeLuma,
		driftIcon:       driftIcon,
	}
}
