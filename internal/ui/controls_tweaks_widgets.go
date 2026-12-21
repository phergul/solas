package ui

import (
	"maps"
	"math"
	"slices"
	"strings"

	"codeberg.org/puregotk/puregotk/v4/adw"
	"codeberg.org/puregotk/puregotk/v4/gtk"
	"github.com/phergul/solas/internal/tweaks"
)

func (tb *tweakBindings) buildWidgets(builder *gtk.Builder) {
	tb.groupPresets = getWidget(builder, "group_presets", adw.PreferencesGroupNewFromInternalPtr)
	tb.searchEntry = getWidget(builder, "tweaks_search", gtk.SearchEntryNewFromInternalPtr)
	tb.filterTabs = getWidget(builder, "tweaks_filter_tabs", adw.ToggleGroupNewFromInternalPtr)
	tb.stack = getWidget(builder, "tweaks_stack", gtk.StackNewFromInternalPtr)
	tb.groupsBox = getWidget(builder, "tweaks_groups_box", gtk.BoxNewFromInternalPtr)
	tb.emptyPage = getWidget(builder, "tweaks_empty", adw.StatusPageNewFromInternalPtr)

	tb.initFilterControls()

	groupMap := make(map[string]*tweakGroupSection, len(tb.registry.Groups))
	if tb.groupsBox != nil {
		for i := range tb.registry.Groups {
			g := &tb.registry.Groups[i]
			if g.Preset {
				continue
			}
			section := newTweakGroupSection(g.Title)
			tb.groupsBox.Append(&section.container.Widget)
			tb.groups = append(tb.groups, section)
			groupMap[g.ID] = section
		}
	}

	presetCount := 0
	for i := range tb.registry.Tweaks {
		def := &tb.registry.Tweaks[i]
		tw, widget := tb.createWidget(def)
		if tw == nil || widget == nil {
			continue
		}
		if tb.registry.IsPresetGroup(def.Group) {
			if tb.groupPresets != nil {
				tb.groupPresets.Add(widget)
				presetCount++
			}
		} else if section, ok := groupMap[def.Group]; ok {
			section.listBox.Append(widget)
			section.rows = append(section.rows, tweakRowEntry{
				def:    def,
				widget: widget,
				search: tb.buildSearchIndex(def),
			})
		}
	}

	if tb.groupPresets != nil {
		tb.groupPresets.SetVisible(presetCount > 0)
	}
	tb.applyFilter()
}

func newTweakGroupSection(title string) *tweakGroupSection {
	container := gtk.NewBox(gtk.OrientationVerticalValue, 6)
	container.SetValign(gtk.AlignStartValue)

	heading := gtk.NewLabel(title)
	heading.SetXalign(0)
	heading.AddCssClass("caption-heading")
	heading.AddCssClass("dimmed")
	container.Append(&heading.Widget)

	listBox := gtk.NewListBox()
	listBox.SetSelectionMode(gtk.SelectionNoneValue)
	listBox.SetValign(gtk.AlignStartValue)
	listBox.AddCssClass("boxed-list")
	container.Append(&listBox.Widget)

	return &tweakGroupSection{
		container: container,
		listBox:   listBox,
	}
}

func (tb *tweakBindings) initFilterControls() {
	if tb.filterTabs != nil {
		addTab := func(name, label, tooltip string) *adw.Toggle {
			t := adw.NewToggle()
			t.SetName(name)
			t.SetLabel(label)
			t.SetTooltip(tooltip)
			tb.filterTabs.Add(t)
			return t
		}

		addTab(tweakFilterAll, "All", "Show all available tweaks")
		tb.activeToggle = addTab(tweakFilterActive, "Active", "Show currently active tweaks")
		tb.filterTabs.SetActiveName(tweakFilterAll)

		tb.cbFilterNotify = connectPropNotify(&tb.filterTabs.Object, "active-name", nil, tb.applyFilter)
	}

	if tb.searchEntry != nil {
		tb.cbSearchChanged = func(_ gtk.SearchEntry) {
			tb.applyFilter()
		}
		tb.searchEntry.ConnectSearchChanged(&tb.cbSearchChanged)
	}
}

func (tb *tweakBindings) buildSearchIndex(def *tweaks.TweakDef) string {
	var parts []string
	addTweakTerms := func(t *tweaks.TweakDef) {
		parts = append(parts, t.ID, t.Title, t.Subtitle, t.PreferredGPUSubtitle)
		if g, ok := tb.registry.Group(t.Group); ok {
			parts = append(parts, g.ID, g.Title)
		}
		for _, k := range slices.Sorted(maps.Keys(t.Env)) {
			parts = append(parts, k)
		}
		if t.Wrapper != nil {
			parts = append(parts, t.Wrapper.Binary)
		}
		for _, opt := range t.Options {
			parts = append(parts, opt.Value, opt.Label, opt.Subtitle)
		}
		parts = append(parts, t.Arg...)
	}

	addTweakTerms(def)
	for i := range def.Children {
		addTweakTerms(&def.Children[i])
	}
	return strings.ToLower(strings.Join(parts, " "))
}

func (tb *tweakBindings) createWidget(def *tweaks.TweakDef) (*tweakWidget, *gtk.Widget) {
	tw := &tweakWidget{def: def}
	id := def.ID

	switch def.Kind {
	case tweaks.KindBool:
		row := adw.NewActionRow()
		row.SetUseMarkup(false)
		row.SetTitle(def.Title)
		row.SetSubtitle(def.Subtitle)

		pill := gtk.NewLabel("Preset")
		pill.SetValign(gtk.AlignCenterValue)
		pill.AddCssClass("caption")
		pill.AddCssClass("preset-implied-pill")
		pill.SetVisible(false)
		row.AddSuffix(&pill.Widget)

		sw := gtk.NewSwitch()
		sw.SetValign(gtk.AlignCenterValue)
		setAccessibleLabel(&sw.Widget, def.Title)
		row.AddSuffix(&sw.Widget)
		row.SetActivatableWidget(&sw.Widget)

		tw.boolRow = row
		tw.sw = sw
		tw.impliedPill = pill
		tw.lastPill = "Preset"
		tw.lastSubtitle = def.Subtitle
		tw.subtitleInit = true
		tb.owner.connectProp(&sw.Object, "active", func() {
			if !tb.lastStates[id].Implied {
				tb.setUserValue(id, sw.GetActive())
			}
			tb.owner.syncDependentSensitivity()
			tb.owner.emitChanged()
		})
		tb.widgets[id] = tw
		return tw, &row.Widget

	case tweaks.KindEnum:
		row := adw.NewComboRow()
		row.SetUseMarkup(false)
		row.SetTitle(def.Title)
		row.SetSubtitle(def.Subtitle)
		labels := make([]string, len(def.Options))
		for i, opt := range def.Options {
			labels[i] = opt.Label
		}
		setComboStringList(row, labels)
		configureDescendantPopovers(&row.Widget, gtk.AlignEndValue)
		tw.combo = row
		tw.lastSubtitle = def.Subtitle
		tw.subtitleInit = true
		tb.owner.connectProp(&row.Object, "selected", func() {
			idx := int(row.GetSelected())
			if idx >= 0 && idx < len(def.Options) && !tb.lastStates[id].Implied {
				tb.setUserValue(id, def.Options[idx].Value)
			}
			tb.owner.syncDependentSensitivity()
			tb.owner.emitChanged()
		})
		tb.widgets[id] = tw
		return tw, &row.Widget

	case tweaks.KindExpander:
		row := adw.NewExpanderRow()
		row.SetUseMarkup(false)
		row.SetTitle(def.Title)
		row.SetSubtitle(def.Subtitle)
		row.SetShowEnableSwitch(true)
		pill := gtk.NewLabel("Preset")
		pill.SetValign(gtk.AlignCenterValue)
		pill.AddCssClass("caption")
		pill.AddCssClass("preset-implied-pill")
		pill.SetVisible(false)
		row.AddSuffix(&pill.Widget)
		tw.expander = row
		tw.impliedPill = pill
		tw.lastPill = "Preset"
		tw.lastSubtitle = def.Subtitle
		tw.subtitleInit = true
		for j := range def.Children {
			child := &def.Children[j]
			if _, childWidget := tb.createWidget(child); childWidget != nil {
				row.AddRow(childWidget)
			}
		}
		tb.owner.connectProp(&row.Object, "enable-expansion", func() {
			if !tb.lastStates[id].Implied {
				tb.setUserValue(id, row.GetEnableExpansion())
			}
			tb.owner.syncDependentSensitivity()
			tb.owner.emitChanged()
		})
		tb.widgets[id] = tw
		return tw, &row.Widget

	case tweaks.KindInt:
		adj := gtk.NewAdjustment(
			float64(defaultInt(def.Default)),
			float64(def.Min),
			float64(def.Max),
			float64(def.Step),
			float64(def.PageStep),
			0,
		)
		row := adw.NewSpinRow(adj, 1, 0)
		row.SetUseMarkup(false)
		row.SetTitle(def.Title)
		row.SetSubtitle(def.Subtitle)
		row.SetNumeric(true)
		tw.spin = row
		tw.lastSubtitle = def.Subtitle
		tw.subtitleInit = true
		tb.owner.connectProp(&row.Object, "value", func() {
			if !tb.lastStates[id].Implied {
				tb.setUserValue(id, int(math.Round(row.GetValue())))
			}
			tb.owner.syncDependentSensitivity()
			tb.owner.emitChanged()
		})
		tb.widgets[id] = tw
		return tw, &row.Widget

	case tweaks.KindString:
		row := adw.NewEntryRow()
		row.SetUseMarkup(false)
		row.SetTitle(def.Title)
		if def.Subtitle != "" {
			row.SetTooltipText(def.Subtitle)
		}
		row.SetShowApplyButton(true)
		tw.entry = row
		tb.owner.wireEntryRow(row, &tw.applied, func(val string) {
			if !tb.lastStates[id].Implied {
				tb.setUserValue(id, val)
			}
			tb.owner.syncDependentSensitivity()
			tb.owner.emitChanged()
		})
		tb.widgets[id] = tw
		return tw, &row.Widget

	default:
		return nil, nil
	}
}

func defaultInt(v any) int {
	if n, ok := v.(int); ok {
		return n
	}
	return 0
}
