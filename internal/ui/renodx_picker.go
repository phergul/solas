package ui

import (
	"fmt"
	"strconv"
	"strings"

	"codeberg.org/puregotk/puregotk/v4/adw"
	"codeberg.org/puregotk/puregotk/v4/gdk"
	"codeberg.org/puregotk/puregotk/v4/gtk"
	"codeberg.org/puregotk/puregotk/v4/pango"
	"github.com/phergul/solas/internal/catalog"
)

type renoDXPickerItem struct {
	value    string // "" means Automatic
	title    string
	subtitle string
	search   string
}

type renoDXPickerRowWidgets struct {
	titleLbl *gtk.Label
	subLbl   *gtk.Label
	check    *gtk.Image
}

// renoDXPickerDialog manages the searchable modal dialog for picking a RenoDX addon override.
type renoDXPickerDialog struct {
	parentWindow *adw.ApplicationWindow
	dialog       *adw.Dialog
	searchEntry  *gtk.SearchEntry
	stack        *gtk.Stack
	listView     *gtk.ListView

	model         *gtk.StringList
	selection     *gtk.SingleSelection
	factory       *gtk.SignalListItemFactory
	rowWidgets    map[uintptr]*renoDXPickerRowWidgets
	allItems      []renoDXPickerItem
	visibleIdx    []int
	selected      string
	resettingText bool
	onPicked      func(addon string)

	// Retained GTK signal closures so Go GC cannot collect active handlers.
	cbSearchChanged    func(gtk.SearchEntry)
	cbSearchActivate   func(gtk.SearchEntry)
	cbSearchKeyPressed func(gtk.EventControllerKey, uint32, uint32, gdk.ModifierType) bool
	cbFactorySetup     func(gtk.SignalListItemFactory, uintptr)
	cbFactoryBind     func(gtk.SignalListItemFactory, uintptr)
	cbFactoryTeardown func(gtk.SignalListItemFactory, uintptr)
	cbListActivate    func(gtk.ListView, uint32)
}

func newRenoDXPickerDialog(builder *gtk.Builder, parentWindow *adw.ApplicationWindow) *renoDXPickerDialog {
	p := &renoDXPickerDialog{
		parentWindow: parentWindow,
		rowWidgets:   make(map[uintptr]*renoDXPickerRowWidgets),
	}

	if obj := builder.GetObject("renodx_picker_dialog"); obj != nil {
		p.dialog = adw.DialogNewFromInternalPtr(obj.GoPointer())
	}
	if obj := builder.GetObject("renodx_picker_search"); obj != nil {
		p.searchEntry = gtk.SearchEntryNewFromInternalPtr(obj.GoPointer())
	}
	if obj := builder.GetObject("renodx_picker_stack"); obj != nil {
		p.stack = gtk.StackNewFromInternalPtr(obj.GoPointer())
	}
	if obj := builder.GetObject("renodx_picker_list"); obj != nil {
		p.listView = gtk.ListViewNewFromInternalPtr(obj.GoPointer())
	}

	if p.searchEntry != nil {
		p.cbSearchChanged = func(_ gtk.SearchEntry) {
			if p.resettingText {
				return
			}
			p.applyFilter()
		}
		p.searchEntry.ConnectSearchChanged(&p.cbSearchChanged)

		p.cbSearchActivate = func(_ gtk.SearchEntry) {
			if len(p.visibleIdx) > 0 {
				p.pickIndex(p.visibleIdx[0])
			}
		}
		p.searchEntry.ConnectActivate(&p.cbSearchActivate)

		keyCtrl := gtk.NewEventControllerKey()
		p.cbSearchKeyPressed = func(_ gtk.EventControllerKey, keyval uint32, _ uint32, _ gdk.ModifierType) bool {
			if keyval == uint32(gdk.KEY_Down) && p.listView != nil && len(p.visibleIdx) > 0 {
				if p.selection != nil {
					p.selection.SetSelected(0)
				}
				p.listView.GrabFocus()
				return true
			}
			return false
		}
		keyCtrl.ConnectKeyPressed(&p.cbSearchKeyPressed)
		p.searchEntry.AddController(&keyCtrl.EventController)
	}

	if p.listView != nil {
		p.setupListView()
	}

	return p
}

func (p *renoDXPickerDialog) setupListView() {
	p.model = gtk.NewStringList(nil)
	p.selection = gtk.NewSingleSelection(p.model)
	p.selection.SetAutoselect(true)
	p.selection.SetCanUnselect(false)
	p.factory = gtk.NewSignalListItemFactory()

	p.cbFactorySetup = func(_ gtk.SignalListItemFactory, itemPtr uintptr) {
		if itemPtr == 0 {
			return
		}
		li := gtk.ListItemNewFromInternalPtr(itemPtr)
		outer, rw := buildRenoDXPickerRowWidgets()
		li.SetChild(&outer.Widget)
		p.rowWidgets[itemPtr] = rw
	}
	p.factory.ConnectSetup(&p.cbFactorySetup)

	p.cbFactoryBind = func(_ gtk.SignalListItemFactory, itemPtr uintptr) {
		if itemPtr == 0 {
			return
		}
		rw := p.rowWidgets[itemPtr]
		if rw == nil {
			return
		}
		li := gtk.ListItemNewFromInternalPtr(itemPtr)
		obj := li.GetItem()
		if obj == nil {
			return
		}
		defer obj.Unref()
		idx, err := strconv.Atoi(gtk.StringObjectNewFromInternalPtr(obj.GoPointer()).GetString())
		if err != nil || idx < 0 || idx >= len(p.allItems) {
			return
		}
		item := p.allItems[idx]
		rw.titleLbl.SetText(item.title)
		if item.subtitle != "" {
			rw.subLbl.SetText(item.subtitle)
			rw.subLbl.SetVisible(true)
		} else {
			rw.subLbl.SetVisible(false)
		}
		isSelected := (item.value == "" && p.selected == "") ||
			(item.value != "" && strings.EqualFold(item.value, p.selected))
		rw.check.SetVisible(isSelected)
	}
	p.factory.ConnectBind(&p.cbFactoryBind)

	p.cbFactoryTeardown = func(_ gtk.SignalListItemFactory, itemPtr uintptr) {
		if itemPtr != 0 {
			delete(p.rowWidgets, itemPtr)
		}
	}
	p.factory.ConnectTeardown(&p.cbFactoryTeardown)

	p.listView.SetModel(p.selection)
	p.listView.SetFactory(&p.factory.ListItemFactory)

	p.cbListActivate = func(_ gtk.ListView, pos uint32) {
		if int(pos) < len(p.visibleIdx) {
			p.pickIndex(p.visibleIdx[pos])
		}
	}
	p.listView.ConnectActivate(&p.cbListActivate)
}

func buildRenoDXPickerRowWidgets() (*gtk.Box, *renoDXPickerRowWidgets) {
	outer := gtk.NewBox(gtk.OrientationHorizontalValue, 12)
	outer.AddCssClass("picker-row")
	outer.SetValign(gtk.AlignCenterValue)

	textBox := gtk.NewBox(gtk.OrientationVerticalValue, 2)
	textBox.SetHexpand(true)
	textBox.SetValign(gtk.AlignCenterValue)

	titleLbl := gtk.NewLabel("")
	titleLbl.SetXalign(0)
	titleLbl.SetEllipsize(pango.EllipsizeEndValue)
	textBox.Append(&titleLbl.Widget)

	subLbl := gtk.NewLabel("")
	subLbl.SetXalign(0)
	subLbl.SetEllipsize(pango.EllipsizeEndValue)
	subLbl.AddCssClass("caption")
	subLbl.AddCssClass("dimmed")
	textBox.Append(&subLbl.Widget)

	outer.Append(&textBox.Widget)

	check := gtk.NewImageFromIconName("object-select-symbolic")
	check.SetValign(gtk.AlignCenterValue)
	check.SetVisible(false)
	outer.Append(&check.Widget)

	return outer, &renoDXPickerRowWidgets{
		titleLbl: titleLbl,
		subLbl:   subLbl,
		check:    check,
	}
}

func (p *renoDXPickerDialog) pickIndex(idx int) {
	if idx < 0 || idx >= len(p.allItems) {
		return
	}
	chosen := p.allItems[idx].value
	if p.dialog != nil {
		p.dialog.Close()
	}
	if p.onPicked != nil {
		p.onPicked(chosen)
	}
}

func (p *renoDXPickerDialog) Present(
	options []catalog.RenoDXOption,
	autoMatch *catalog.RenoDXMatch,
	currentOverride string,
	onPicked func(addon string),
) {
	if p.dialog == nil || p.parentWindow == nil {
		return
	}

	p.selected = strings.TrimSpace(currentOverride)
	p.onPicked = onPicked
	p.allItems = buildRenoDXPickerItems(options, autoMatch, p.selected)

	if p.searchEntry != nil {
		p.resettingText = true
		p.searchEntry.SetText("")
		p.resettingText = false
	}
	p.applyFilter()
	if !isDialogPresented(&p.dialog.Widget) {
		p.dialog.Present(&p.parentWindow.Widget)
	}
	if p.searchEntry != nil {
		p.searchEntry.GrabFocus()
	}
}

func (p *renoDXPickerDialog) applyFilter() {
	if p.model == nil || p.stack == nil {
		return
	}

	query := ""
	if p.searchEntry != nil {
		query = strings.ToLower(strings.TrimSpace(p.searchEntry.GetText()))
	}

	p.visibleIdx = p.visibleIdx[:0]
	keys := make([]string, 0, len(p.allItems))
	for i, item := range p.allItems {
		if query != "" && !strings.Contains(item.search, query) {
			continue
		}
		p.visibleIdx = append(p.visibleIdx, i)
		keys = append(keys, strconv.Itoa(i))
	}

	p.model.Splice(0, p.model.GetNItems(), keys)

	if len(p.visibleIdx) == 0 {
		p.stack.SetVisibleChildName("empty")
		return
	}
	p.stack.SetVisibleChildName("list")
}

func buildRenoDXPickerItems(
	options []catalog.RenoDXOption,
	autoMatch *catalog.RenoDXMatch,
	currentOverride string,
) []renoDXPickerItem {
	autoTitle := "Automatic"
	autoSub := "No automatic match"
	if autoMatch != nil {
		if autoMatch.Generic {
			autoTitle = fmt.Sprintf("Automatic (Generic %s)", autoMatch.EngineLabel())
		}
		autoSub = autoMatch.AddonName
	}

	items := []renoDXPickerItem{
		{
			value:    "",
			title:    autoTitle,
			subtitle: autoSub,
			search:   strings.ToLower(autoTitle + " " + autoSub),
		},
	}

	seen := make(map[string]struct{}, len(options)+1)
	for _, opt := range options {
		key := strings.ToLower(opt.AddonName)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}

		title := opt.GameName
		if title == "" {
			title = opt.AddonName
		}
		if opt.Generic {
			title += " (Generic)"
		}
		sub := opt.AddonName
		if status := catalog.NormalizeRenoDXStatus(opt.Status); status != "" && !opt.Generic {
			sub = fmt.Sprintf("%s (%s)", opt.AddonName, status)
		}
		items = append(items, renoDXPickerItem{
			value:    opt.AddonName,
			title:    title,
			subtitle: sub,
			search:   strings.ToLower(title + " " + opt.AddonName),
		})
	}

	if currentOverride != "" {
		if _, exists := seen[strings.ToLower(currentOverride)]; !exists {
			items = append(items, renoDXPickerItem{
				value:    currentOverride,
				title:    currentOverride + " (Custom)",
				subtitle: currentOverride,
				search:   strings.ToLower(currentOverride),
			})
		}
	}

	return items
}
