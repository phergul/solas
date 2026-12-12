package ui

import (
	"fmt"
	"strings"

	"codeberg.org/puregotk/puregotk/v4/adw"
	"codeberg.org/puregotk/puregotk/v4/gtk"
	"codeberg.org/puregotk/puregotk/v4/pango"
	"github.com/phergul/solas/internal/inspect"
)

// Sidebar owns the searchable read-only Steam game list and retains its GTK signal callbacks.
type Sidebar struct {
	titleWidget  *adw.WindowTitle
	rescanButton *gtk.Button
	searchEntry  *gtk.SearchEntry
	stack        *gtk.Stack
	emptyPage    *adw.StatusPage
	listBox      *gtk.ListBox

	allEntries []GameEntry
	filtered   []GameEntry
	selectedID string

	onSelect func(GameEntry)
	onRescan func()

	// Retained GTK signal closures.
	cbRowSelected   func(gtk.ListBox, uintptr)
	cbSearchChanged func(gtk.SearchEntry)
	cbRescanClicked func(gtk.Button)
}

func newSidebar(builder *gtk.Builder, onSelect func(GameEntry), onRescan func()) *Sidebar {
	s := &Sidebar{
		onSelect: onSelect,
		onRescan: onRescan,
	}

	if obj := builder.GetObject("sidebar_title"); obj != nil {
		s.titleWidget = adw.WindowTitleNewFromInternalPtr(obj.GoPointer())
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

	if s.listBox != nil {
		s.cbRowSelected = func(_ gtk.ListBox, rowPtr uintptr) {
			if rowPtr == 0 {
				return
			}
			row := gtk.ListBoxRowNewFromInternalPtr(rowPtr)
			idx := int(row.GetIndex())
			if idx < 0 || idx >= len(s.filtered) {
				return
			}
			entry := s.filtered[idx]
			s.selectedID = entry.Game.AppID
			if s.onSelect != nil {
				s.onSelect(entry)
			}
		}
		s.listBox.ConnectRowSelected(&s.cbRowSelected)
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

func (s *Sidebar) SetLoading(loading bool) {
	if s.rescanButton != nil {
		s.rescanButton.SetSensitive(!loading)
	}
	if loading && s.stack != nil {
		s.stack.SetVisibleChildName("loading")
	}
	if loading && s.titleWidget != nil {
		s.titleWidget.SetSubtitle("Scanning…")
	}
}

func (s *Sidebar) SetEntries(entries []GameEntry, scanErr error) {
	s.allEntries = entries
	if s.rescanButton != nil {
		s.rescanButton.SetSensitive(true)
	}

	if scanErr != nil {
		if s.titleWidget != nil {
			s.titleWidget.SetSubtitle("Scan failed")
		}
		if s.emptyPage != nil {
			s.emptyPage.SetTitle("Scan Failed")
			s.emptyPage.SetDescription(scanErr.Error())
		}
		if s.stack != nil {
			s.stack.SetVisibleChildName("empty")
		}
		return
	}

	if s.titleWidget != nil {
		switch len(entries) {
		case 0:
			s.titleWidget.SetSubtitle("No games")
		case 1:
			s.titleWidget.SetSubtitle("1 game")
		default:
			s.titleWidget.SetSubtitle(fmt.Sprintf("%d games", len(entries)))
		}
	}

	s.applyFilter()
}

func (s *Sidebar) applyFilter() {
	if s.listBox == nil || s.stack == nil {
		return
	}

	query := ""
	if s.searchEntry != nil {
		query = strings.ToLower(strings.TrimSpace(s.searchEntry.GetText()))
	}

	s.filtered = s.filtered[:0]
	for _, e := range s.allEntries {
		if query == "" ||
			strings.Contains(strings.ToLower(e.Game.Name), query) ||
			strings.Contains(strings.ToLower(e.Game.AppID), query) {
			s.filtered = append(s.filtered, e)
		}
	}

	s.listBox.RemoveAll()

	if len(s.filtered) == 0 {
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
		return
	}

	var selectRow *gtk.ListBoxRow
	for i, entry := range s.filtered {
		row := buildSidebarRow(entry)
		s.listBox.Append(&row.Widget)
		if entry.Game.AppID == s.selectedID || (i == 0 && selectRow == nil) {
			selectRow = row
		}
	}

	s.stack.SetVisibleChildName("list")
	if selectRow != nil {
		s.listBox.SelectRow(selectRow)
	}
}

func buildSidebarRow(entry GameEntry) *gtk.ListBoxRow {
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

	if entry.Game.Artwork.Capsule != "" {
		pic := gtk.NewPictureForFilename(entry.Game.Artwork.Capsule)
		pic.SetContentFit(gtk.ContentFitCoverValue)
		pic.SetCanShrink(true)
		thumbWrap.AddOverlay(&pic.Widget)
	} else {
		icon := gtk.NewImageFromIconName("applications-games-symbolic")
		icon.SetPixelSize(18)
		icon.SetHalign(gtk.AlignCenterValue)
		icon.SetValign(gtk.AlignCenterValue)
		icon.AddCssClass("dim-label")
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

	subLbl := gtk.NewLabel(formatSidebarSubtitle(entry))
	subLbl.SetXalign(0)
	subLbl.SetEllipsize(pango.EllipsizeEndValue)
	subLbl.AddCssClass("caption")
	subLbl.AddCssClass("sidebar-row-sub")
	textBox.Append(&subLbl.Widget)

	outer.Append(&textBox.Widget)

	if entry.Analysis.HasAntiCheat() {
		warn := gtk.NewImageFromIconName("dialog-warning-symbolic")
		warn.SetPixelSize(16)
		warn.SetValign(gtk.AlignCenterValue)
		warn.AddCssClass("sidebar-anticheat-icon")
		warn.SetTooltipText("Anti-cheat detected: " + joinAntiCheatNames(entry.Analysis.AntiCheat))
		outer.Append(&warn.Widget)
	}

	row.SetChild(&outer.Widget)
	return row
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
	if len(parts) == 0 {
		return "App " + entry.Game.AppID
	}
	return strings.Join(parts, ", ")
}
