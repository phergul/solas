package ui

import (
	"fmt"
	"maps"
	"strings"

	"codeberg.org/puregotk/puregotk/v4/adw"
	"codeberg.org/puregotk/puregotk/v4/gobject"
	"codeberg.org/puregotk/puregotk/v4/gtk"
	"github.com/phergul/solas/internal/config"
	"github.com/phergul/solas/internal/planner"
	"github.com/phergul/solas/internal/tweaks"
)

const (
	tweakFilterAll    = "all"
	tweakFilterActive = "active"
)

type tweakWidget struct {
	def          *tweaks.TweakDef
	boolRow      *adw.ActionRow
	sw           *gtk.Switch
	combo        *adw.ComboRow
	expander     *adw.ExpanderRow
	impliedPill  *gtk.Label
	spin         *adw.SpinRow
	entry        *adw.EntryRow
	applied      string
	lastSubtitle string
	subtitleInit bool
	lastPill     string
}

type tweakRowEntry struct {
	def    *tweaks.TweakDef
	widget *gtk.Widget
	search string
}

type tweakGroupSection struct {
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

func (tb *tweakBindings) setUserValue(id string, val any) {
	if tb.registry.IsDefaultValue(id, val) {
		delete(tb.userValues, id)
	} else {
		tb.userValues[id] = val
	}
}

func (tb *tweakBindings) populate(cfg config.GameConfig) {
	clear(tb.userValues)
	maps.Copy(tb.userValues, cfg.Tweaks)
	clear(tb.wasImplied)

	tb.sync()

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

func (tb *tweakBindings) sync() {
	cfg := config.GameConfig{
		Tweaks: tb.userValues,
		Mods:   tb.owner.currentModsSelection(),
	}
	states := planner.EvaluateTweaks(tb.registry, cfg, tb.owner.hostInfo)
	tb.lastStates = states

	for _, def := range tb.registry.All() {
		tw := tb.widgets[def.ID]
		if tw == nil {
			continue
		}
		st := states[def.ID]

		switch def.Kind {
		case tweaks.KindBool:
			if tw.boolRow != nil && tw.sw != nil {
				eff, _ := st.EffectiveValue.(bool)
				if tw.sw.GetActive() != eff {
					tw.sw.SetActive(eff)
				}
				showPill := st.Available && st.Implied
				if tw.impliedPill != nil {
					if tw.impliedPill.GetVisible() != showPill {
						tw.impliedPill.SetVisible(showPill)
					}
					if showPill {
						pillText := st.ImpliedPill
						if pillText == "" {
							pillText = "Auto"
						}
						if tw.lastPill != pillText {
							tw.impliedPill.SetText(pillText)
							tw.lastPill = pillText
						}
					}
				}
				showSwitch := !showPill
				if tw.sw.GetVisible() != showSwitch {
					tw.sw.SetVisible(showSwitch)
				}
				if showSwitch {
					tw.boolRow.SetActivatableWidget(&tw.sw.Widget)
				} else {
					tw.boolRow.SetActivatableWidget(nil)
				}
				if sens := st.Available; tw.boolRow.GetSensitive() != sens {
					tw.boolRow.SetSensitive(sens)
				}
				if !tw.subtitleInit || tw.lastSubtitle != st.Subtitle {
					tw.boolRow.SetSubtitle(st.Subtitle)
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
					if wantPill {
						pillText := st.ImpliedPill
						if pillText == "" {
							pillText = "Auto"
						}
						if tw.lastPill != pillText {
							tw.impliedPill.SetText(pillText)
							tw.lastPill = pillText
						}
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
