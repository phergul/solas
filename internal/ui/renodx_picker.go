package ui

import (
	"fmt"
	"strings"

	"codeberg.org/puregotk/puregotk/v4/adw"
	"codeberg.org/puregotk/puregotk/v4/gtk"
	"github.com/phergul/solas/internal/catalog"
)

type renoDXPickerItem struct {
	value    string // "" means Automatic
	title    string
	subtitle string
	generic  bool
	search   string
}

// renoDXPickerDialog manages the searchable modal dialog for picking a RenoDX addon override.
type renoDXPickerDialog struct {
	parentWindow *adw.ApplicationWindow
	dialog       *adw.Dialog
	searchEntry  *gtk.SearchEntry
	stack        *gtk.Stack
	listBox      *gtk.ListBox

	allItems []renoDXPickerItem
	filtered []renoDXPickerItem
	selected string
	onPicked func(addon string)

	// Retained GTK signal closures so Go GC cannot collect active handlers.
	cbSearchChanged func(gtk.SearchEntry)
	cbRowActivated  func(gtk.ListBox, uintptr)
}

func newRenoDXPickerDialog(builder *gtk.Builder, parentWindow *adw.ApplicationWindow) *renoDXPickerDialog {
	p := &renoDXPickerDialog{
		parentWindow: parentWindow,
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
		p.listBox = gtk.ListBoxNewFromInternalPtr(obj.GoPointer())
	}

	if p.searchEntry != nil {
		p.cbSearchChanged = func(_ gtk.SearchEntry) {
			p.applyFilter()
		}
		p.searchEntry.ConnectSearchChanged(&p.cbSearchChanged)
	}

	if p.listBox != nil {
		p.cbRowActivated = func(_ gtk.ListBox, rowPtr uintptr) {
			if rowPtr == 0 {
				return
			}
			row := gtk.ListBoxRowNewFromInternalPtr(rowPtr)
			idx := int(row.GetIndex())
			if idx < 0 || idx >= len(p.filtered) {
				return
			}
			chosen := p.filtered[idx].value
			if p.dialog != nil {
				p.dialog.Close()
			}
			if p.onPicked != nil {
				p.onPicked(chosen)
			}
		}
		p.listBox.ConnectRowActivated(&p.cbRowActivated)
	}

	return p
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
		p.searchEntry.SetText("")
	}
	p.applyFilter()
	p.dialog.Present(&p.parentWindow.Widget)
	if p.searchEntry != nil {
		p.searchEntry.GrabFocus()
	}
}

func (p *renoDXPickerDialog) applyFilter() {
	if p.listBox == nil || p.stack == nil {
		return
	}

	query := ""
	if p.searchEntry != nil {
		query = strings.ToLower(strings.TrimSpace(p.searchEntry.GetText()))
	}

	p.filtered = p.filtered[:0]
	for _, item := range p.allItems {
		if query == "" || strings.Contains(item.search, query) {
			p.filtered = append(p.filtered, item)
		}
	}

	p.listBox.RemoveAll()

	if len(p.filtered) == 0 {
		p.stack.SetVisibleChildName("empty")
		return
	}

	for _, item := range p.filtered {
		row := adw.NewActionRow()
		row.SetUseMarkup(false)
		row.SetActivatable(true)
		row.SetTitle(item.title)
		if item.subtitle != "" {
			row.SetSubtitle(item.subtitle)
		}

		isSelected := (item.value == "" && p.selected == "") ||
			(item.value != "" && strings.EqualFold(item.value, p.selected))
		if isSelected {
			check := gtk.NewImageFromIconName("object-select-symbolic")
			check.SetValign(gtk.AlignCenterValue)
			row.AddSuffix(&check.Widget)
		}

		p.listBox.Append(&row.Widget)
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
			engineLabel := autoMatch.GameName
			if engineLabel == "" {
				engineLabel = "Engine"
			}
			autoTitle = fmt.Sprintf("Automatic (Generic %s)", engineLabel)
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
			generic:  opt.Generic,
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
