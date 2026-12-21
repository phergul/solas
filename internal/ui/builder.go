package ui

import (
	"strings"
	"sync"

	"codeberg.org/puregotk/puregotk/v4/adw"
	"codeberg.org/puregotk/puregotk/v4/gdk"
	"codeberg.org/puregotk/puregotk/v4/glib"
	"codeberg.org/puregotk/puregotk/v4/gobject"
	"codeberg.org/puregotk/puregotk/v4/gtk"
)

// asyncSlot coordinates latest-wins background work with main-thread GLib dispatch.
// Keep asyncSlot as a field on a long-lived struct so onIdle stays rooted for puregotk.
type asyncSlot[T any] struct {
	mu            sync.Mutex
	gen           uint64
	pendingGen    uint64
	pending       *T
	idleScheduled bool
	onIdle        glib.SourceFunc
}

func (s *asyncSlot[T]) init(handler func(T)) {
	s.onIdle = func(_ uintptr) bool {
		if val, ok := s.take(); ok {
			handler(val)
		}
		return glib.SOURCE_REMOVE
	}
}

func (s *asyncSlot[T]) nextGen() uint64 {
	s.mu.Lock()
	s.gen++
	s.pending = nil
	g := s.gen
	s.mu.Unlock()
	return g
}

func (s *asyncSlot[T]) invalidate() {
	s.mu.Lock()
	s.gen++
	s.pending = nil
	s.mu.Unlock()
}

func (s *asyncSlot[T]) deliver(gen uint64, val T) {
	s.mu.Lock()
	if gen != s.gen {
		s.mu.Unlock()
		return
	}
	s.pending = &val
	s.pendingGen = gen
	schedule := !s.idleScheduled
	s.idleScheduled = true
	s.mu.Unlock()
	if schedule {
		glib.IdleAdd(&s.onIdle, 0)
	}
}

func (s *asyncSlot[T]) take() (T, bool) {
	s.mu.Lock()
	res := s.pending
	pGen := s.pendingGen
	curGen := s.gen
	s.pending = nil
	s.idleScheduled = false
	s.mu.Unlock()
	if res == nil || pGen != curGen {
		var zero T
		return zero, false
	}
	return *res, true
}

func getWidget[T any](builder *gtk.Builder, id string, wrap func(uintptr) *T) *T {
	if obj := builder.GetObject(id); obj != nil {
		return wrap(obj.GoPointer())
	}
	return nil
}

func getButton(builder *gtk.Builder, id string) *gtk.Button {
	return getWidget(builder, id, gtk.ButtonNewFromInternalPtr)
}

func getHeaderBar(builder *gtk.Builder, id string) *adw.HeaderBar {
	return getWidget(builder, id, adw.HeaderBarNewFromInternalPtr)
}

func getActionRow(builder *gtk.Builder, id string) *adw.ActionRow {
	return getWidget(builder, id, adw.ActionRowNewFromInternalPtr)
}

func getSwitchRow(builder *gtk.Builder, id string) *adw.SwitchRow {
	return getWidget(builder, id, adw.SwitchRowNewFromInternalPtr)
}

func getComboRow(builder *gtk.Builder, id string) *adw.ComboRow {
	row := getWidget(builder, id, adw.ComboRowNewFromInternalPtr)
	if row != nil {
		configureDescendantPopovers(&row.Widget, gtk.AlignEndValue)
	}
	return row
}

func configureDescendantPopovers(root *gtk.Widget, align gtk.Align) {
	if root == nil {
		return
	}
	for child := root.GetFirstChild(); child != nil; {
		if child.GetCssName() == "popover" {
			popover := gtk.PopoverNewFromInternalPtr(child.GoPointer())
			popover.SetHalign(align)
			popover.SetHasArrow(false)
		}
		configureDescendantPopovers(child, align)
		next := child.GetNextSibling()
		child.Unref()
		child = next
	}
}

func setComboStringList(row *adw.ComboRow, labels []string) {
	if row == nil {
		return
	}
	model := gtk.NewStringList(labels)
	if model == nil {
		return
	}
	row.SetModel(model)
	model.Unref()
}

func getExpanderRow(builder *gtk.Builder, id string) *adw.ExpanderRow {
	return getWidget(builder, id, adw.ExpanderRowNewFromInternalPtr)
}

func getEntryRow(builder *gtk.Builder, id string) *adw.EntryRow {
	return getWidget(builder, id, adw.EntryRowNewFromInternalPtr)
}

func newConfirmDialog(heading, body, confirmID, confirmLabel string, appearance adw.ResponseAppearance, extraChild *gtk.Widget) *adw.AlertDialog {
	dlg := adw.NewAlertDialog(heading, body)
	if extraChild != nil {
		dlg.SetExtraChild(extraChild)
	}
	dlg.AddResponse("cancel", "Cancel")
	dlg.AddResponse(confirmID, confirmLabel)
	if appearance != adw.ResponseDefaultValue {
		dlg.SetResponseAppearance(confirmID, appearance)
	}
	dlg.SetDefaultResponse("cancel")
	dlg.SetCloseResponse("cancel")
	return dlg
}

func setDialogProportionalHeight(dlg *adw.Dialog, parent *adw.ApplicationWindow, fraction float64, minH, maxH int32) {
	if dlg == nil || parent == nil {
		return
	}
	parentH := parent.GetHeight()
	if parentH <= 0 {
		dlg.SetContentHeight(minH)
		return
	}
	target := int32(float64(parentH) * fraction)
	target = max(minH, min(target, maxH))
	dlg.SetContentHeight(target)
}

func isDialogPresented(w *gtk.Widget) bool {
	if w == nil {
		return false
	}
	if w.GetMapped() {
		return true
	}
	if parent := w.GetParent(); parent != nil {
		parent.Unref()
		return true
	}
	return false
}

func setAccessibleLabel(w *gtk.Widget, label string) {
	if w == nil {
		return
	}
	var val gobject.Value
	val.Init(gobject.TypeStringVal)
	val.SetString(label)
	defer val.Unset()
	w.UpdatePropertyValue(1, []gtk.AccessibleProperty{gtk.AccessiblePropertyLabelValue}, []gobject.Value{val})
}

func copyToClipboard(text string) bool {
	if display := gdk.DisplayGetDefault(); display != nil {
		if clip := display.GetClipboard(); clip != nil {
			clip.SetText(text)
			return true
		}
	}
	return false
}

func connectPropNotify(obj *gobject.Object, propName string, guard *bool, handler func()) *func(gobject.Object, uintptr) {
	cb := func(_ gobject.Object, pspecPtr uintptr) {
		if (guard != nil && *guard) || pspecPtr == 0 {
			return
		}
		pspec := gobject.ParamSpecNewFromInternalPtr(pspecPtr)
		if pspec == nil || pspec.GetName() != propName {
			return
		}
		handler()
	}
	obj.ConnectNotify(&cb)
	return &cb
}

func clearBoxChildren(box *gtk.Box) {
	for {
		child := box.GetFirstChild()
		if child == nil {
			break
		}
		box.Remove(child)
		child.Unref()
	}
}

func joinStringTypes[T ~string](items []T, empty string) string {
	if len(items) == 0 {
		return empty
	}
	parts := make([]string, len(items))
	for i, item := range items {
		parts[i] = string(item)
	}
	return strings.Join(parts, ", ")
}
