package ui

import (
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"

	"codeberg.org/puregotk/puregotk/v4/adw"
	"codeberg.org/puregotk/puregotk/v4/gobject"
	"codeberg.org/puregotk/puregotk/v4/gtk"
	"github.com/phergul/solas/internal/config"
	"github.com/phergul/solas/internal/inspect"
	"github.com/phergul/solas/internal/planner"
	"github.com/phergul/solas/internal/tweaks"
)

const (
	tweakFilterAll    = "all"
	tweakFilterActive = "active"
)

type tweakWidget struct {
	def          *tweaks.TweakDef
	sw           *adw.SwitchRow
	combo        *adw.ComboRow
	expander     *adw.ExpanderRow
	impliedPill  *gtk.Label
	spin         *adw.SpinRow
	entry        *adw.EntryRow
	applied      string
	lastSubtitle string
	subtitleInit bool
}

type tweakRowEntry struct {
	def    *tweaks.TweakDef
	widget *gtk.Widget
	search string
}

type tweakGroupSection struct {
	id        string
	container *gtk.Box
	listBox   *gtk.ListBox
	rows      []tweakRowEntry
}

// tweakBindings owns dynamically constructed Libadwaita rows for presets and grouped tweaks.
type tweakBindings struct {
	owner      *detailControls
	registry   *tweaks.Registry
	widgets    map[string]*tweakWidget
	groups     []*tweakGroupSection
	userValues map[string]any
	wasImplied map[string]bool
	lastStates map[string]planner.TweakState

	groupPresets *adw.PreferencesGroup
	searchEntry  *gtk.SearchEntry
	filterTabs   *adw.ToggleGroup
	activeToggle *adw.Toggle
	activeLabel  string
	stack        *gtk.Stack
	groupsBox    *gtk.Box
	emptyPage    *adw.StatusPage

	// Retained GTK/GObject callback closures so Go GC cannot collect active handlers.
	cbSearchChanged func(gtk.SearchEntry)
	cbFilterNotify  *func(gobject.Object, uintptr)
}

func newTweakBindings(owner *detailControls, builder *gtk.Builder, registry *tweaks.Registry) *tweakBindings {
	if registry == nil {
		registry = tweaks.Default()
	}
	tb := &tweakBindings{
		owner:      owner,
		registry:   registry,
		widgets:    make(map[string]*tweakWidget, len(registry.All())),
		userValues: make(map[string]any),
		wasImplied: make(map[string]bool),
		lastStates: make(map[string]planner.TweakState),
	}
	tb.buildWidgets(builder)
	return tb
}

func (tb *tweakBindings) buildWidgets(builder *gtk.Builder) {
	if obj := builder.GetObject("group_presets"); obj != nil {
		tb.groupPresets = adw.PreferencesGroupNewFromInternalPtr(obj.GoPointer())
	}
	if obj := builder.GetObject("tweaks_search"); obj != nil {
		tb.searchEntry = gtk.SearchEntryNewFromInternalPtr(obj.GoPointer())
	}
	if obj := builder.GetObject("tweaks_filter_tabs"); obj != nil {
		tb.filterTabs = adw.ToggleGroupNewFromInternalPtr(obj.GoPointer())
	}
	if obj := builder.GetObject("tweaks_stack"); obj != nil {
		tb.stack = gtk.StackNewFromInternalPtr(obj.GoPointer())
	}
	if obj := builder.GetObject("tweaks_groups_box"); obj != nil {
		tb.groupsBox = gtk.BoxNewFromInternalPtr(obj.GoPointer())
	}
	if obj := builder.GetObject("tweaks_empty"); obj != nil {
		tb.emptyPage = adw.StatusPageNewFromInternalPtr(obj.GoPointer())
	}

	tb.initFilterControls()

	groupMap := make(map[string]*tweakGroupSection, len(tb.registry.Groups))
	if tb.groupsBox != nil {
		for i := range tb.registry.Groups {
			g := &tb.registry.Groups[i]
			if g.Preset {
				continue
			}
			section := newTweakGroupSection(g.ID, g.Title)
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

func newTweakGroupSection(id, title string) *tweakGroupSection {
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
		id:        id,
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
		row := adw.NewSwitchRow()
		row.SetUseMarkup(false)
		row.SetTitle(def.Title)
		row.SetSubtitle(def.Subtitle)
		tw.sw = row
		tw.lastSubtitle = def.Subtitle
		tw.subtitleInit = true
		tb.owner.connectProp(&row.Object, "active", func() {
			if !tb.lastStates[id].Implied {
				tb.setUserValue(id, row.GetActive())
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

func (tb *tweakBindings) setUserValue(id string, val any) {
	if tb.registry.IsDefaultValue(id, val) {
		delete(tb.userValues, id)
	} else {
		tb.userValues[id] = val
	}
}

func (tb *tweakBindings) populate(cfg config.GameConfig, analysis inspect.Analysis) {
	clear(tb.userValues)
	maps.Copy(tb.userValues, cfg.Tweaks)
	clear(tb.wasImplied)

	tb.sync(analysis)

	// Set initial disclosure states for expanders.
	for _, def := range tb.registry.All() {
		tw := tb.widgets[def.ID]
		if tw == nil || tw.expander == nil {
			continue
		}
		st := tb.lastStates[def.ID]
		eff, _ := st.EffectiveValue.(bool)
		wantExpanded := st.Available && eff
		if tw.expander.GetExpanded() != wantExpanded {
			tw.expander.SetExpanded(wantExpanded)
		}
	}
}

func (tb *tweakBindings) sync(analysis inspect.Analysis) {
	cfg := config.GameConfig{Tweaks: tb.userValues}
	states := planner.EvaluateTweaks(tb.registry, cfg, tb.owner.hostInfo, analysis)
	tb.lastStates = states

	for _, def := range tb.registry.All() {
		tw := tb.widgets[def.ID]
		if tw == nil {
			continue
		}
		st := states[def.ID]

		switch def.Kind {
		case tweaks.KindBool:
			if tw.sw != nil {
				eff, _ := st.EffectiveValue.(bool)
				if tw.sw.GetActive() != eff {
					tw.sw.SetActive(eff)
				}
				if sens := st.Available && !st.Implied; tw.sw.GetSensitive() != sens {
					tw.sw.SetSensitive(sens)
				}
				if !tw.subtitleInit || tw.lastSubtitle != st.Subtitle {
					tw.sw.SetSubtitle(st.Subtitle)
					tw.lastSubtitle = st.Subtitle
					tw.subtitleInit = true
				}
			}

		case tweaks.KindEnum:
			if tw.combo != nil {
				val, _ := st.EffectiveValue.(string)
				if idx := def.OptionIndex(val); tw.combo.GetSelected() != idx {
					tw.combo.SetSelected(idx)
				}
				if sens := !st.Implied; tw.combo.GetSensitive() != sens {
					tw.combo.SetSensitive(sens)
				}
				if !tw.subtitleInit || tw.lastSubtitle != st.Subtitle {
					tw.combo.SetSubtitle(st.Subtitle)
					tw.lastSubtitle = st.Subtitle
					tw.subtitleInit = true
				}
			}

		case tweaks.KindExpander:
			if tw.expander != nil {
				eff, _ := st.EffectiveValue.(bool)
				userOn, _ := st.UserValue.(bool)
				wasImp := tb.wasImplied[def.ID]

				var wantSens, wantShowSwitch, wantEnableExp bool
				setExp := false
				wantExp := false
				switch {
				case !st.Available:
					wantSens = false
					wantShowSwitch = !st.Implied
					wantEnableExp = eff
					setExp = true
					wantExp = false
				case st.Implied:
					// Hide only the enable switch so child settings remain editable.
					wantSens = true
					wantShowSwitch = false
					wantEnableExp = true
					if !wasImp {
						setExp = true
						wantExp = true
					}
				default:
					wantSens = true
					wantShowSwitch = true
					wantEnableExp = userOn
					if wasImp {
						setExp = true
						wantExp = userOn
					}
				}
				if tw.expander.GetSensitive() != wantSens {
					tw.expander.SetSensitive(wantSens)
				}
				if tw.expander.GetShowEnableSwitch() != wantShowSwitch {
					tw.expander.SetShowEnableSwitch(wantShowSwitch)
				}
				if tw.expander.GetEnableExpansion() != wantEnableExp {
					tw.expander.SetEnableExpansion(wantEnableExp)
				}
				if setExp && tw.expander.GetExpanded() != wantExp {
					tw.expander.SetExpanded(wantExp)
				}
				if !tw.subtitleInit || tw.lastSubtitle != st.Subtitle {
					tw.expander.SetSubtitle(st.Subtitle)
					tw.lastSubtitle = st.Subtitle
					tw.subtitleInit = true
				}
				if tw.impliedPill != nil {
					wantPill := st.Available && st.Implied
					if tw.impliedPill.GetVisible() != wantPill {
						tw.impliedPill.SetVisible(wantPill)
					}
				}
				tb.wasImplied[def.ID] = st.Implied
			}

		case tweaks.KindInt:
			if tw.spin != nil {
				n, _ := st.EffectiveValue.(int)
				if val := float64(n); tw.spin.GetValue() != val {
					tw.spin.SetValue(val)
				}
				if sens := st.Available && !st.Implied; tw.spin.GetSensitive() != sens {
					tw.spin.SetSensitive(sens)
				}
				if !tw.subtitleInit || tw.lastSubtitle != st.Subtitle {
					tw.spin.SetSubtitle(st.Subtitle)
					tw.lastSubtitle = st.Subtitle
					tw.subtitleInit = true
				}
			}

		case tweaks.KindString:
			if tw.entry != nil {
				s, _ := st.EffectiveValue.(string)
				tw.applied = s
				if tw.entry.GetText() != s {
					tw.entry.SetText(s)
				}
				if sens := st.Available && !st.Implied; tw.entry.GetSensitive() != sens {
					tw.entry.SetSensitive(sens)
				}
			}
		}
	}

	tb.applyFilter()
}

func (tb *tweakBindings) isTweakActive(def *tweaks.TweakDef) bool {
	st, ok := tb.lastStates[def.ID]
	if !ok {
		return false
	}
	return !tb.registry.IsDefaultValue(def.ID, st.EffectiveValue)
}

func (tb *tweakBindings) applyFilter() {
	activeCount := 0
	for _, section := range tb.groups {
		for _, row := range section.rows {
			if tb.isTweakActive(row.def) {
				activeCount++
			}
		}
	}
	if tb.activeToggle != nil {
		label := "Active"
		if activeCount > 0 {
			label = fmt.Sprintf("Active (%d)", activeCount)
		}
		if tb.activeLabel != label {
			tb.activeToggle.SetLabel(label)
			tb.activeLabel = label
		}
	}

	activeOnly := false
	if tb.filterTabs != nil {
		activeOnly = tb.filterTabs.GetActiveName() == tweakFilterActive
	}

	query := ""
	if tb.searchEntry != nil {
		query = strings.ToLower(strings.TrimSpace(tb.searchEntry.GetText()))
	}

	visible := 0
	for _, section := range tb.groups {
		sectionVisible := 0
		for _, row := range section.rows {
			matchesTab := !activeOnly || tb.isTweakActive(row.def)
			matchesQuery := query == "" || strings.Contains(row.search, query)
			matches := matchesTab && matchesQuery
			if row.widget.GetVisible() != matches {
				row.widget.SetVisible(matches)
			}
			if matches {
				sectionVisible++
			}
		}
		showSection := sectionVisible > 0
		if section.container.GetVisible() != showSection {
			section.container.SetVisible(showSection)
		}
		visible += sectionVisible
	}

	if tb.stack == nil {
		return
	}
	if visible == 0 {
		if tb.emptyPage != nil {
			if activeOnly && query == "" {
				tb.emptyPage.SetTitle("No Active Tweaks")
				tb.emptyPage.SetDescription("Enable a tweak or select a preset to see active tweaks here.")
			} else {
				tb.emptyPage.SetTitle("No Matching Tweaks")
				tb.emptyPage.SetDescription("Try a different search query or switch to All.")
			}
		}
		tb.stack.SetVisibleChildName("empty")
		return
	}
	tb.stack.SetVisibleChildName("list")
}

func (tb *tweakBindings) commitPendingEntries() bool {
	changed := false
	for _, tw := range tb.widgets {
		if tw.entry == nil {
			continue
		}
		cur := tw.entry.GetText()
		if cur != tw.applied {
			tw.applied = cur
			prevPop := tb.owner.populating
			tb.owner.populating = true
			tw.entry.SetText(cur)
			tb.owner.populating = prevPop
			if !tb.lastStates[tw.def.ID].Implied {
				tb.setUserValue(tw.def.ID, cur)
			}
			changed = true
		}
	}
	return changed
}

func (tb *tweakBindings) readConfig() map[string]any {
	if len(tb.userValues) == 0 {
		return nil
	}
	return maps.Clone(tb.userValues)
}

func defaultInt(v any) int {
	if n, ok := v.(int); ok {
		return n
	}
	return 0
}
