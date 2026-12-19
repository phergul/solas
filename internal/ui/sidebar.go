package ui

import (
	"context"
	"slices"
	"strings"
	"sync"

	"codeberg.org/puregotk/puregotk/v4/adw"
	"codeberg.org/puregotk/puregotk/v4/gdk"
	"codeberg.org/puregotk/puregotk/v4/glib"
	"codeberg.org/puregotk/puregotk/v4/gobject"
	"codeberg.org/puregotk/puregotk/v4/gtk"
	"codeberg.org/puregotk/puregotk/v4/pango"
	"github.com/phergul/solas/internal/catalog"
	"github.com/phergul/solas/internal/inspect"
)

const (
	rescanSpinnerDelayMs = 150

	sidebarFilterAll        = "all"
	sidebarFilterConfigured = "configured"
	sidebarFilterRenoDX     = "renodx"
)

type sidebarSearchMeta struct {
	lowerName  string
	lowerAppID string
}

type sidebarRowWidgets struct {
	pic             *gtk.Picture
	fallbackIcon    *gtk.Image
	nameLbl         *gtk.Label
	subLbl          *gtk.Label
	badgesBox       *gtk.Box
	badgeConfigured *gtk.Label
	badgeModded     *gtk.Label
	badgeRenoDX     *gtk.Label
	driftIcon       *gtk.Image
	appID           string
	capsule         string
}

// Sidebar owns the searchable read-only Steam game list and retains its GTK signal callbacks.
type Sidebar struct {
	appCtx       context.Context
	rescanButton *gtk.Button
	rescanStack  *gtk.Stack
	searchEntry  *gtk.SearchEntry
	filterTabs   *adw.ToggleGroup
	stack        *gtk.Stack
	emptyPage    *adw.StatusPage
	listView     *gtk.ListView

	model             *gtk.StringList
	selection         *gtk.SingleSelection
	factory           *gtk.SignalListItemFactory
	allEntries        []GameEntry
	entriesByID       map[string]GameEntry
	searchMeta        map[string]sidebarSearchMeta
	visibleIDs        []string
	rowWidgets        map[uintptr]*sidebarRowWidgets
	boundByAppID      map[string]*sidebarRowWidgets
	selectedID        string
	forceNotify       bool
	suppressSelection bool
	capsules          *fifoCache[cachedTexture]

	rescanTimerID uint32

	thumbMu      sync.Mutex
	thumbGen     uint64
	thumbCancel  context.CancelFunc
	thumbPending []capsuleDecodeResult
	thumbIdle    bool

	onSelect   func(GameEntry)
	onActivate func(GameEntry)
	onEmpty    func(hasGames bool)
	onRescan   func()

	// Retained GTK/GLib signal closures.
	cbFactorySetup       func(gtk.SignalListItemFactory, uintptr)
	cbFactoryBind        func(gtk.SignalListItemFactory, uintptr)
	cbFactoryUnbind      func(gtk.SignalListItemFactory, uintptr)
	cbFactoryTeardown    func(gtk.SignalListItemFactory, uintptr)
	cbSelectionNotify    *func(gobject.Object, uintptr)
	cbListActivate       func(gtk.ListView, uint32)
	cbSearchChanged      func(gtk.SearchEntry)
	cbFilterNotify       *func(gobject.Object, uintptr)
	cbRescanClicked      func(gtk.Button)
	onThumbReady         glib.SourceFunc
	onRescanSpinnerTimer glib.SourceFunc
}

func newSidebar(builder *gtk.Builder, appCtx context.Context, onSelect func(GameEntry), onActivate func(GameEntry), onEmpty func(hasGames bool), onRescan func()) *Sidebar {
	s := &Sidebar{
		appCtx:       appCtx,
		capsules:     newTextureCache(maxCachedCapsules),
		entriesByID:  make(map[string]GameEntry),
		searchMeta:   make(map[string]sidebarSearchMeta),
		rowWidgets:   make(map[uintptr]*sidebarRowWidgets),
		boundByAppID: make(map[string]*sidebarRowWidgets),
		onSelect:     onSelect,
		onActivate:   onActivate,
		onEmpty:      onEmpty,
		onRescan:     onRescan,
	}

	if obj := builder.GetObject("rescan_button"); obj != nil {
		s.rescanButton = gtk.ButtonNewFromInternalPtr(obj.GoPointer())
	}
	if obj := builder.GetObject("rescan_button_stack"); obj != nil {
		s.rescanStack = gtk.StackNewFromInternalPtr(obj.GoPointer())
	}
	if obj := builder.GetObject("sidebar_search"); obj != nil {
		s.searchEntry = gtk.SearchEntryNewFromInternalPtr(obj.GoPointer())
	}
	if obj := builder.GetObject("sidebar_filter_tabs"); obj != nil {
		s.filterTabs = adw.ToggleGroupNewFromInternalPtr(obj.GoPointer())
	}
	if obj := builder.GetObject("sidebar_stack"); obj != nil {
		s.stack = gtk.StackNewFromInternalPtr(obj.GoPointer())
	}
	if obj := builder.GetObject("sidebar_empty"); obj != nil {
		s.emptyPage = adw.StatusPageNewFromInternalPtr(obj.GoPointer())
	}
	if obj := builder.GetObject("game_list"); obj != nil {
		s.listView = gtk.ListViewNewFromInternalPtr(obj.GoPointer())
	}

	s.onThumbReady = func(_ uintptr) bool {
		s.applyPendingCapsules()
		return glib.SOURCE_REMOVE
	}

	s.onRescanSpinnerTimer = func(_ uintptr) bool {
		s.rescanTimerID = 0
		if s.rescanStack != nil {
			s.rescanStack.SetVisibleChildName("spinner")
		}
		return glib.SOURCE_REMOVE
	}

	if s.listView != nil {
		s.setupListView()
	}

	if s.searchEntry != nil {
		s.cbSearchChanged = func(_ gtk.SearchEntry) {
			s.applyFilter()
		}
		s.searchEntry.ConnectSearchChanged(&s.cbSearchChanged)
	}

	if s.filterTabs != nil {
		addTab := func(name, label, tooltip string) {
			t := adw.NewToggle()
			t.SetName(name)
			t.SetLabel(label)
			t.SetTooltip(tooltip)
			s.filterTabs.Add(t)
		}
		addTab(sidebarFilterAll, "All", "Show all installed Steam games")
		addTab(sidebarFilterConfigured, "Configured", "Show games with Solas tweaks, overrides, or graphics mods")
		addTab(sidebarFilterRenoDX, "RenoDX", "Show games with a RenoDX HDR addon match")
		s.filterTabs.SetActiveName(sidebarFilterAll)
		s.cbFilterNotify = connectPropNotify(&s.filterTabs.Object, "active-name", nil, s.applyFilter)
	}

	if s.rescanButton != nil {
		s.cbRescanClicked = func(_ gtk.Button) {
			if s.onRescan != nil {
				s.onRescan()
			}
		}
		s.rescanButton.ConnectClicked(&s.cbRescanClicked)
	}

	return s
}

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
		rw.subLbl.SetVisible(false)
		rw.badgesBox.SetVisible(false)
		rw.badgeConfigured.SetVisible(false)
		rw.badgeModded.SetVisible(false)
		rw.badgeRenoDX.SetVisible(false)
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
	if sub := formatSidebarSubtitle(entry); sub != "" {
		rw.subLbl.SetText(sub)
		rw.subLbl.SetVisible(true)
	} else {
		rw.subLbl.SetVisible(false)
	}

	showModded := entry.Applied && !entry.Drifted
	showConfigured := entry.Configured && !showModded
	showRenoDX := entry.RenoDX != nil
	rw.badgeConfigured.SetVisible(showConfigured)
	rw.badgeModded.SetVisible(showModded)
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
	rw.badgesBox.SetVisible(showConfigured || showModded || showRenoDX)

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

	rw.fallbackIcon.SetVisible(false)
	rw.pic.SetVisible(true)
	if cached, hit := s.capsules.get(rw.capsule); hit {
		if cached.texture != nil {
			rw.pic.SetPaintable(cached.texture)
		} else {
			rw.pic.SetFilename(rw.capsule)
		}
		return
	}
	rw.pic.SetPaintable((*gdk.PaintableBase)(nil))
}

func (s *Sidebar) refreshBoundRows() {
	for appID, rw := range s.boundByAppID {
		s.bindRowWidgets(rw, appID)
	}
}

func (s *Sidebar) FocusSearch() {
	if s.searchEntry != nil {
		s.searchEntry.GrabFocus()
	}
}

func (s *Sidebar) cancelRescanTimer() {
	if s.rescanTimerID != 0 {
		glib.SourceRemove(s.rescanTimerID)
		s.rescanTimerID = 0
	}
}

func (s *Sidebar) SetLoading(loading bool) {
	s.cancelRescanTimer()
	if s.rescanButton != nil {
		s.rescanButton.SetSensitive(!loading)
	}
	if !loading {
		if s.rescanStack != nil {
			s.rescanStack.SetVisibleChildName("icon")
		}
		return
	}
	if len(s.allEntries) == 0 {
		if s.stack != nil {
			s.stack.SetVisibleChildName("loading")
		}
		return
	}
	if s.rescanStack != nil {
		s.rescanTimerID = glib.TimeoutAdd(rescanSpinnerDelayMs, &s.onRescanSpinnerTimer, 0)
	}
}

func (s *Sidebar) SetEntries(entries []GameEntry, scanErr error) {
	s.SetLoading(false)

	if scanErr != nil {
		s.allEntries = nil
		clear(s.entriesByID)
		clear(s.searchMeta)
		s.cancelCapsuleLoads()
		if s.emptyPage != nil {
			s.emptyPage.SetTitle("Scan Failed")
			s.emptyPage.SetDescription(scanErr.Error())
		}
		if s.stack != nil {
			s.stack.SetVisibleChildName("empty")
		}
		return
	}

	s.allEntries = entries
	clear(s.entriesByID)
	clear(s.searchMeta)

	var jobs []capsuleDecodeJob
	for _, entry := range entries {
		id := entry.Game.AppID
		s.entriesByID[id] = entry
		s.searchMeta[id] = sidebarSearchMeta{
			lowerName:  strings.ToLower(entry.Game.Name),
			lowerAppID: strings.ToLower(id),
		}
		if capPath := entry.Game.Artwork.Capsule; capPath != "" {
			if _, cached := s.capsules.get(capPath); !cached {
				jobs = append(jobs, capsuleDecodeJob{appID: id, path: capPath})
			}
		}
	}

	s.cancelCapsuleLoads()
	s.forceNotify = true
	s.applyFilter()
	s.forceNotify = false
	s.startCapsuleDecode(jobs)
}

func (s *Sidebar) UpdateEntry(updated GameEntry) {
	id := updated.Game.AppID
	for i := range s.allEntries {
		if s.allEntries[i].Game.AppID == id {
			s.allEntries[i] = updated
			break
		}
	}
	if _, ok := s.entriesByID[id]; ok {
		s.entriesByID[id] = updated
		if rw := s.boundByAppID[id]; rw != nil {
			s.bindRowWidgets(rw, id)
		}
	}
}

func (s *Sidebar) UpdateAnalysis(appID string, analysis inspect.Analysis) {
	for i := range s.allEntries {
		if s.allEntries[i].Game.AppID == appID {
			s.allEntries[i].Analysis = analysis
			break
		}
	}
	if entry, ok := s.entriesByID[appID]; ok {
		entry.Analysis = analysis
		s.entriesByID[appID] = entry
		if rw := s.boundByAppID[appID]; rw != nil {
			s.bindRowWidgets(rw, appID)
		}
	}
}

func (s *Sidebar) UpdateConfigured(appID string, configured bool) {
	for i := range s.allEntries {
		if s.allEntries[i].Game.AppID == appID {
			s.allEntries[i].Configured = configured
			break
		}
	}
	if entry, ok := s.entriesByID[appID]; ok {
		entry.Configured = configured
		s.entriesByID[appID] = entry
		if rw := s.boundByAppID[appID]; rw != nil {
			s.bindRowWidgets(rw, appID)
		}
	}
}

func (s *Sidebar) UpdateModState(appID string, applied, drifted bool, summary string) {
	for i := range s.allEntries {
		if s.allEntries[i].Game.AppID == appID {
			s.allEntries[i].Applied = applied
			s.allEntries[i].Drifted = drifted
			s.allEntries[i].DriftSummary = summary
			break
		}
	}
	if entry, ok := s.entriesByID[appID]; ok {
		entry.Applied = applied
		entry.Drifted = drifted
		entry.DriftSummary = summary
		s.entriesByID[appID] = entry
		if rw := s.boundByAppID[appID]; rw != nil {
			s.bindRowWidgets(rw, appID)
		}
	}
}

func (s *Sidebar) UpdateRenoDXMatches(idx catalog.Index) {
	if len(s.allEntries) == 0 {
		return
	}
	matcher := idx.NewRenoDXMatcher()
	for i := range s.allEntries {
		g := s.allEntries[i].Game
		m := matcher.MatchGame(g.AppID, g.Name, g.InstallDir, s.allEntries[i].Analysis)
		s.allEntries[i].RenoDX = m
		if entry, ok := s.entriesByID[g.AppID]; ok {
			entry.RenoDX = m
			s.entriesByID[g.AppID] = entry
		}
	}
	if s.activeFilterName() == sidebarFilterRenoDX {
		s.applyFilter()
	} else {
		s.refreshBoundRows()
	}
}

func (s *Sidebar) activeFilterName() string {
	if s.filterTabs == nil {
		return sidebarFilterAll
	}
	if name := s.filterTabs.GetActiveName(); name != "" {
		return name
	}
	return sidebarFilterAll
}

func (s *Sidebar) cancelCapsuleLoads() {
	s.thumbMu.Lock()
	if s.thumbCancel != nil {
		s.thumbCancel()
		s.thumbCancel = nil
	}
	s.thumbGen++
	clear(s.thumbPending)
	s.thumbPending = s.thumbPending[:0]
	s.thumbMu.Unlock()
}

func (s *Sidebar) applyFilter() {
	if s.model == nil || s.selection == nil || s.stack == nil {
		return
	}

	query := ""
	if s.searchEntry != nil {
		query = strings.ToLower(strings.TrimSpace(s.searchEntry.GetText()))
	}
	activeFilter := s.activeFilterName()

	newVisible := make([]string, 0, len(s.allEntries))
	selectedIdx := -1
	for _, entry := range s.allEntries {
		if !matchesSidebarFilter(entry, activeFilter) {
			continue
		}
		id := entry.Game.AppID
		meta := s.searchMeta[id]
		if query != "" && !strings.Contains(meta.lowerName, query) && !strings.Contains(meta.lowerAppID, query) {
			continue
		}
		if id == s.selectedID {
			selectedIdx = len(newVisible)
		}
		newVisible = append(newVisible, id)
	}

	if len(newVisible) == 0 {
		if len(s.visibleIDs) > 0 {
			s.suppressSelection = true
			s.model.Splice(0, s.model.GetNItems(), nil)
			s.visibleIDs = s.visibleIDs[:0]
			s.suppressSelection = false
		}
		if s.emptyPage != nil {
			if len(s.allEntries) == 0 {
				s.emptyPage.SetTitle("No Games Found")
				s.emptyPage.SetDescription("No installed Steam games were detected.")
			} else {
				s.emptyPage.SetTitle("No Matches")
				s.emptyPage.SetDescription(sidebarEmptyDescription(activeFilter, query))
			}
		}
		s.stack.SetVisibleChildName("empty")
		if s.forceNotify {
			s.forceNotify = false
			if _, stillPresent := s.entriesByID[s.selectedID]; !stillPresent {
				s.selectedID = ""
				if s.onEmpty != nil {
					s.onEmpty(len(s.allEntries) > 0)
				}
			}
		}
		return
	}

	targetIdx := max(selectedIdx, 0)
	targetID := newVisible[targetIdx]

	if slices.Equal(s.visibleIDs, newVisible) {
		s.refreshBoundRows()
		if s.selection.GetSelected() != uint32(targetIdx) {
			s.suppressSelection = true
			s.selection.SetSelected(uint32(targetIdx))
			s.suppressSelection = false
		}
	} else {
		s.suppressSelection = true
		s.model.Splice(0, s.model.GetNItems(), newVisible)
		s.visibleIDs = newVisible
		s.selection.SetSelected(uint32(targetIdx))
		s.suppressSelection = false
	}

	s.stack.SetVisibleChildName("list")

	if s.forceNotify || s.selectedID != targetID {
		s.forceNotify = false
		s.selectedID = targetID
		if entry, ok := s.entriesByID[targetID]; ok && s.onSelect != nil {
			s.onSelect(entry)
		}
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

	subLbl := gtk.NewLabel("")
	subLbl.SetXalign(0)
	subLbl.SetEllipsize(pango.EllipsizeEndValue)
	subLbl.AddCssClass("caption")
	subLbl.AddCssClass("dimmed")
	subLbl.SetVisible(false)
	textBox.Append(&subLbl.Widget)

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
	badgeRenoDX := makeBadge("RenoDX", "sidebar-badge-renodx", "")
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
		subLbl:          subLbl,
		badgesBox:       badgesBox,
		badgeConfigured: badgeConfigured,
		badgeModded:     badgeModded,
		badgeRenoDX:     badgeRenoDX,
		driftIcon:       driftIcon,
	}
}

func matchesSidebarFilter(entry GameEntry, filter string) bool {
	switch filter {
	case sidebarFilterConfigured:
		return entry.Configured || entry.Applied
	case sidebarFilterRenoDX:
		return entry.RenoDX != nil
	default:
		return true
	}
}

func sidebarEmptyDescription(filter, query string) string {
	if query != "" && filter != sidebarFilterAll {
		return "Try clearing the search query or switching the status filter."
	}
	switch filter {
	case sidebarFilterConfigured:
		return "No games have Solas tweaks, overrides, or graphics mods yet."
	case sidebarFilterRenoDX:
		return "No installed games match a RenoDX HDR addon."
	default:
		return "Try a different game title or App ID."
	}
}

func formatSidebarSubtitle(entry GameEntry) string {
	var parts []string
	if len(entry.Analysis.GraphicsAPIs) > 0 {
		parts = append(parts, string(entry.Analysis.GraphicsAPIs[0]))
	} else if entry.Analysis.IsNativeLinux {
		parts = append(parts, "Linux")
	}
	if entry.Analysis.Engine != "" && entry.Analysis.Engine != inspect.EngineUnknown {
		parts = append(parts, string(entry.Analysis.Engine))
	}
	return strings.Join(parts, ", ")
}
