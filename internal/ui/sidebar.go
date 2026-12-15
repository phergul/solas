package ui

import (
	"context"
	"runtime"
	"strings"
	"sync"

	"codeberg.org/puregotk/puregotk/v4/adw"
	"codeberg.org/puregotk/puregotk/v4/glib"
	"codeberg.org/puregotk/puregotk/v4/gtk"
	"codeberg.org/puregotk/puregotk/v4/pango"
	"github.com/phergul/solas/internal/catalog"
	"github.com/phergul/solas/internal/inspect"
	"golang.org/x/sync/errgroup"
)

type sidebarRowItem struct {
	row        *gtk.ListBoxRow
	pic        *gtk.Picture
	capsule    string
	lowerName  string
	lowerAppID string
}

type capsuleDecodeResult struct {
	gen   uint64
	index int
	path  string
	img   decodedRGBA
}

// Sidebar owns the searchable read-only Steam game list and retains its GTK signal callbacks.
type Sidebar struct {
	appCtx       context.Context
	rescanButton *gtk.Button
	searchEntry  *gtk.SearchEntry
	stack        *gtk.Stack
	emptyPage    *adw.StatusPage
	listBox      *gtk.ListBox

	allEntries  []GameEntry
	rows        []sidebarRowItem
	selectedID  string
	forceNotify bool
	capsules    *textureCache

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
	cbRowSelected   func(gtk.ListBox, uintptr)
	cbRowActivated  func(gtk.ListBox, uintptr)
	cbSearchChanged func(gtk.SearchEntry)
	cbRescanClicked func(gtk.Button)
	onThumbReady    glib.SourceFunc
}

func newSidebar(builder *gtk.Builder, appCtx context.Context, onSelect func(GameEntry), onActivate func(GameEntry), onEmpty func(hasGames bool), onRescan func()) *Sidebar {
	s := &Sidebar{
		appCtx:     appCtx,
		capsules:   newTextureCache(maxCachedCapsules),
		onSelect:   onSelect,
		onActivate: onActivate,
		onEmpty:    onEmpty,
		onRescan:   onRescan,
	}

	if obj := builder.GetObject("rescan_button"); obj != nil {
		s.rescanButton = gtk.ButtonNewFromInternalPtr(obj.GoPointer())
	}
	if obj := builder.GetObject("sidebar_search"); obj != nil {
		s.searchEntry = gtk.SearchEntryNewFromInternalPtr(obj.GoPointer())
	}
	if obj := builder.GetObject("sidebar_stack"); obj != nil {
		s.stack = gtk.StackNewFromInternalPtr(obj.GoPointer())
	}
	if obj := builder.GetObject("sidebar_empty"); obj != nil {
		s.emptyPage = adw.StatusPageNewFromInternalPtr(obj.GoPointer())
	}
	if obj := builder.GetObject("game_list"); obj != nil {
		s.listBox = gtk.ListBoxNewFromInternalPtr(obj.GoPointer())
	}

	s.onThumbReady = func(_ uintptr) bool {
		s.applyPendingCapsules()
		return glib.SOURCE_REMOVE
	}

	if s.listBox != nil {
		s.cbRowSelected = func(_ gtk.ListBox, rowPtr uintptr) {
			if rowPtr == 0 {
				return
			}
			row := gtk.ListBoxRowNewFromInternalPtr(rowPtr)
			idx := int(row.GetIndex())
			if idx < 0 || idx >= len(s.allEntries) {
				return
			}
			entry := s.allEntries[idx]
			if !s.forceNotify && s.selectedID == entry.Game.AppID {
				return
			}
			s.forceNotify = false
			s.selectedID = entry.Game.AppID
			if s.onSelect != nil {
				s.onSelect(entry)
			}
		}
		s.listBox.ConnectRowSelected(&s.cbRowSelected)

		s.cbRowActivated = func(_ gtk.ListBox, rowPtr uintptr) {
			if rowPtr == 0 {
				return
			}
			row := gtk.ListBoxRowNewFromInternalPtr(rowPtr)
			idx := int(row.GetIndex())
			if idx < 0 || idx >= len(s.allEntries) {
				return
			}
			entry := s.allEntries[idx]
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
		s.listBox.ConnectRowActivated(&s.cbRowActivated)
	}

	if s.searchEntry != nil {
		s.cbSearchChanged = func(_ gtk.SearchEntry) {
			s.applyFilter()
		}
		s.searchEntry.ConnectSearchChanged(&s.cbSearchChanged)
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

func (s *Sidebar) SetLoading(loading bool) {
	if s.rescanButton != nil {
		s.rescanButton.SetSensitive(!loading)
	}
	if loading && s.stack != nil {
		s.stack.SetVisibleChildName("loading")
	}
}

func (s *Sidebar) SetEntries(entries []GameEntry, scanErr error) {
	s.allEntries = entries
	if s.rescanButton != nil {
		s.rescanButton.SetSensitive(true)
	}

	if scanErr != nil {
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

	s.rebuildRows()
	s.forceNotify = true
	s.applyFilter()
	s.forceNotify = false
}

func (s *Sidebar) UpdateEntry(updated GameEntry) {
	for i := range s.allEntries {
		if s.allEntries[i].Game.AppID == updated.Game.AppID {
			s.allEntries[i] = updated
			return
		}
	}
}

func (s *Sidebar) UpdateAnalysis(appID string, analysis inspect.Analysis) {
	for i := range s.allEntries {
		if s.allEntries[i].Game.AppID == appID {
			s.allEntries[i].Analysis = analysis
			return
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
		s.allEntries[i].RenoDX = matcher.MatchGame(g.AppID, g.Name, g.InstallDir, s.allEntries[i].Analysis)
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

func (s *Sidebar) rebuildRows() {
	if s.listBox == nil {
		return
	}

	s.cancelCapsuleLoads()
	s.listBox.RemoveAll()
	clear(s.rows)
	s.rows = make([]sidebarRowItem, len(s.allEntries))

	type decodeJob struct {
		index int
		path  string
	}
	var jobs []decodeJob

	for i, entry := range s.allEntries {
		row, pic := buildSidebarRow(entry, s.capsules)
		s.listBox.Append(&row.Widget)
		s.rows[i] = sidebarRowItem{
			row:        row,
			pic:        pic,
			capsule:    entry.Game.Artwork.Capsule,
			lowerName:  strings.ToLower(entry.Game.Name),
			lowerAppID: strings.ToLower(entry.Game.AppID),
		}
		if pic != nil && entry.Game.Artwork.Capsule != "" {
			if _, cached := s.capsules.get(entry.Game.Artwork.Capsule); !cached {
				jobs = append(jobs, decodeJob{index: i, path: entry.Game.Artwork.Capsule})
			}
		}
	}

	if len(jobs) == 0 {
		return
	}

	baseCtx := s.appCtx
	if baseCtx == nil {
		baseCtx = context.Background()
	}

	s.thumbMu.Lock()
	s.thumbGen++
	gen := s.thumbGen
	ctx, cancel := context.WithCancel(baseCtx)
	s.thumbCancel = cancel
	s.thumbMu.Unlock()

	go func() {
		defer cancel()
		g, gctx := errgroup.WithContext(ctx)
		g.SetLimit(min(max(runtime.NumCPU(), 2), 4))

		for _, job := range jobs {
			g.Go(func() error {
				if gctx.Err() != nil {
					return nil
				}
				img := decodeScaledCapsule(job.path, capsuleThumbTargetW, capsuleThumbTargetH)
				if gctx.Err() != nil {
					return nil
				}
				s.thumbMu.Lock()
				if gen != s.thumbGen {
					s.thumbMu.Unlock()
					return nil
				}
				s.thumbPending = append(s.thumbPending, capsuleDecodeResult{
					gen:   gen,
					index: job.index,
					path:  job.path,
					img:   img,
				})
				schedule := !s.thumbIdle
				s.thumbIdle = true
				s.thumbMu.Unlock()
				if schedule {
					glib.IdleAdd(&s.onThumbReady, 0)
				}
				return nil
			})
		}
		_ = g.Wait()
	}()
}

func (s *Sidebar) applyPendingCapsules() {
	s.thumbMu.Lock()
	batch := s.thumbPending
	s.thumbPending = nil
	s.thumbIdle = false
	curGen := s.thumbGen
	s.thumbMu.Unlock()

	for _, res := range batch {
		if res.gen != curGen || res.index < 0 || res.index >= len(s.rows) {
			continue
		}
		item := s.rows[res.index]
		if item.pic == nil || item.capsule != res.path {
			continue
		}
		if cached, ok := s.capsules.get(res.path); ok {
			if cached.texture != nil {
				item.pic.SetPaintable(cached.texture)
			} else {
				item.pic.SetFilename(res.path)
			}
			continue
		}
		if tex := buildMemoryTexture(res.img); tex != nil {
			s.capsules.put(res.path, cachedTexture{texture: tex})
			item.pic.SetPaintable(tex)
		} else {
			s.capsules.put(res.path, cachedTexture{failed: true})
			item.pic.SetFilename(res.path)
		}
	}
}

func (s *Sidebar) applyFilter() {
	if s.listBox == nil || s.stack == nil {
		return
	}

	query := ""
	if s.searchEntry != nil {
		query = strings.ToLower(strings.TrimSpace(s.searchEntry.GetText()))
	}

	var (
		visibleCount       int
		firstVisibleRow    *gtk.ListBoxRow
		selectedVisibleRow *gtk.ListBoxRow
	)

	for i := range s.rows {
		item := &s.rows[i]
		matches := query == "" ||
			strings.Contains(item.lowerName, query) ||
			strings.Contains(item.lowerAppID, query)
		item.row.SetVisible(matches)
		if !matches {
			continue
		}
		visibleCount++
		if firstVisibleRow == nil {
			firstVisibleRow = item.row
		}
		if s.allEntries[i].Game.AppID == s.selectedID {
			selectedVisibleRow = item.row
		}
	}

	if visibleCount == 0 {
		if s.emptyPage != nil {
			if len(s.allEntries) == 0 {
				s.emptyPage.SetTitle("No Games Found")
				s.emptyPage.SetDescription("No installed Steam games were detected.")
			} else {
				s.emptyPage.SetTitle("No Matches")
				s.emptyPage.SetDescription("Try a different game title or App ID.")
			}
		}
		s.stack.SetVisibleChildName("empty")
		if s.forceNotify {
			s.forceNotify = false
			stillPresent := false
			for _, e := range s.allEntries {
				if e.Game.AppID == s.selectedID {
					stillPresent = true
					break
				}
			}
			if !stillPresent {
				s.selectedID = ""
				if s.onEmpty != nil {
					s.onEmpty(len(s.allEntries) > 0)
				}
			}
		}
		return
	}

	s.stack.SetVisibleChildName("list")

	targetRow := selectedVisibleRow
	if targetRow == nil {
		targetRow = firstVisibleRow
	}
	if targetRow != nil {
		cur := s.listBox.GetSelectedRow()
		if cur == nil || cur.GoPointer() != targetRow.GoPointer() {
			s.listBox.SelectRow(targetRow)
		} else if s.forceNotify {
			s.forceNotify = false
			idx := int(targetRow.GetIndex())
			if idx >= 0 && idx < len(s.allEntries) && s.onSelect != nil {
				s.selectedID = s.allEntries[idx].Game.AppID
				s.onSelect(s.allEntries[idx])
			}
		}
	}
}

func buildSidebarRow(entry GameEntry, capsules *textureCache) (*gtk.ListBoxRow, *gtk.Picture) {
	row := gtk.NewListBoxRow()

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

	var pic *gtk.Picture
	if capsulePath := entry.Game.Artwork.Capsule; capsulePath != "" {
		pic = gtk.NewPicture()
		pic.SetContentFit(gtk.ContentFitCoverValue)
		pic.SetCanShrink(true)
		if cached, ok := capsules.get(capsulePath); ok {
			if cached.texture != nil {
				pic.SetPaintable(cached.texture)
			} else {
				pic.SetFilename(capsulePath)
			}
		}
		thumbWrap.AddOverlay(&pic.Widget)
	} else {
		icon := gtk.NewImageFromIconName("applications-games-symbolic")
		icon.SetPixelSize(18)
		icon.SetHalign(gtk.AlignCenterValue)
		icon.SetValign(gtk.AlignCenterValue)
		icon.AddCssClass("dimmed")
		thumbWrap.AddOverlay(&icon.Widget)
	}
	outer.Append(&thumbWrap.Widget)

	textBox := gtk.NewBox(gtk.OrientationVerticalValue, 2)
	textBox.SetHexpand(true)
	textBox.SetValign(gtk.AlignCenterValue)

	nameLbl := gtk.NewLabel(entry.Game.Name)
	nameLbl.SetXalign(0)
	nameLbl.SetEllipsize(pango.EllipsizeEndValue)
	nameLbl.AddCssClass("sidebar-row-title")
	textBox.Append(&nameLbl.Widget)

	if sub := formatSidebarSubtitle(entry); sub != "" {
		subLbl := gtk.NewLabel(sub)
		subLbl.SetXalign(0)
		subLbl.SetEllipsize(pango.EllipsizeEndValue)
		subLbl.AddCssClass("caption")
		subLbl.AddCssClass("dimmed")
		textBox.Append(&subLbl.Widget)
	}

	outer.Append(&textBox.Widget)

	row.SetChild(&outer.Widget)
	return row, pic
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
