package ui

import (
	"context"
	"strings"
	"sync"

	"codeberg.org/puregotk/puregotk/v4/adw"
	"codeberg.org/puregotk/puregotk/v4/glib"
	"codeberg.org/puregotk/puregotk/v4/gobject"
	"codeberg.org/puregotk/puregotk/v4/gtk"
	"github.com/phergul/solas/internal/catalog"
	"github.com/phergul/solas/internal/inspect"
)

const (
	rescanSpinnerDelayMs = 150

	sidebarFilterAll        = "all"
	sidebarFilterConfigured = "configured"
	sidebarFilterHDRMods    = "hdr-mods"
)

type sidebarSearchMeta struct {
	lowerName  string
	lowerAppID string
}

type sidebarMatchInput struct {
	appID      string
	name       string
	installDir string
	analysis   inspect.Analysis
}

type sidebarMatchItem struct {
	appID  string
	renodx *catalog.RenoDXMatch
	luma   *catalog.LumaMatch
}

type sidebarMatchResult struct {
	items []sidebarMatchItem
}

type sidebarRowWidgets struct {
	pic             *gtk.Picture
	fallbackIcon    *gtk.Image
	nameLbl         *gtk.Label
	badgesBox       *gtk.Box
	badgeConfigured *gtk.Label
	badgeModded     *gtk.Label
	badgeDrifted    *gtk.Label
	badgeRenoDX     *gtk.Label
	badgeLuma       *gtk.Label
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

	matchSlot asyncSlot[sidebarMatchResult]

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

	s.rescanButton = getButton(builder, "rescan_button")
	s.rescanStack = getWidget(builder, "rescan_button_stack", gtk.StackNewFromInternalPtr)
	s.searchEntry = getWidget(builder, "sidebar_search", gtk.SearchEntryNewFromInternalPtr)
	s.filterTabs = getWidget(builder, "sidebar_filter_tabs", adw.ToggleGroupNewFromInternalPtr)
	s.stack = getWidget(builder, "sidebar_stack", gtk.StackNewFromInternalPtr)
	s.emptyPage = getWidget(builder, "sidebar_empty", adw.StatusPageNewFromInternalPtr)
	s.listView = getWidget(builder, "game_list", gtk.ListViewNewFromInternalPtr)

	s.onThumbReady = func(_ uintptr) bool {
		s.applyPendingCapsules()
		return glib.SOURCE_REMOVE
	}
	s.matchSlot.init(s.applyPendingCatalogMatches)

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
		addTab(sidebarFilterHDRMods, "HDR Mods", "Show games with a RenoDX or Luma catalog match")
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
	s.matchSlot.invalidate()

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
	}
}

func (s *Sidebar) UpdateConfigured(appID string, configured bool) {
	entry, ok := s.entriesByID[appID]
	if !ok || entry.Configured == configured {
		return
	}
	entry.Configured = configured
	s.entriesByID[appID] = entry
	for i := range s.allEntries {
		if s.allEntries[i].Game.AppID == appID {
			s.allEntries[i].Configured = configured
			break
		}
	}
	if s.activeFilterName() == sidebarFilterConfigured {
		s.applyFilter()
	} else if rw := s.boundByAppID[appID]; rw != nil {
		s.bindRowWidgets(rw, appID)
	}
}

func (s *Sidebar) UpdateModState(appID string, applied, drifted bool, summary string) {
	entry, ok := s.entriesByID[appID]
	if !ok {
		return
	}
	if entry.Applied == applied && entry.Drifted == drifted && entry.DriftSummary == summary {
		return
	}
	entry.Applied = applied
	entry.Drifted = drifted
	entry.DriftSummary = summary
	s.entriesByID[appID] = entry
	for i := range s.allEntries {
		if s.allEntries[i].Game.AppID == appID {
			s.allEntries[i].Applied = applied
			s.allEntries[i].Drifted = drifted
			s.allEntries[i].DriftSummary = summary
			break
		}
	}
	if s.activeFilterName() == sidebarFilterConfigured {
		s.applyFilter()
	} else if rw := s.boundByAppID[appID]; rw != nil {
		s.bindRowWidgets(rw, appID)
	}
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
