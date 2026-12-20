package ui

import (
	"context"
	"slices"
	"strings"

	"github.com/phergul/solas/internal/catalog"
)

func (s *Sidebar) UpdateRenoDXMatches(idx catalog.Index) {
	if len(s.allEntries) == 0 {
		s.matchSlot.invalidate()
		return
	}

	inputs := make([]sidebarMatchInput, len(s.allEntries))
	for i, e := range s.allEntries {
		inputs[i] = sidebarMatchInput{
			appID:      e.Game.AppID,
			name:       e.Game.Name,
			installDir: e.Game.InstallDir,
			analysis:   e.Analysis,
		}
	}

	gen := s.matchSlot.nextGen()
	ctx := s.appCtx
	if ctx == nil {
		ctx = context.Background()
	}

	go func() {
		matcher := idx.NewRenoDXMatcher()
		lumaMatcher := idx.NewLumaMatcher()
		items := make([]sidebarMatchItem, len(inputs))
		for i, in := range inputs {
			if ctx.Err() != nil {
				return
			}
			items[i] = sidebarMatchItem{
				appID:  in.appID,
				renodx: matcher.MatchGame(in.appID, in.name, in.installDir, in.analysis),
				luma:   lumaMatcher.MatchGame(in.appID, in.name, in.installDir, in.analysis),
			}
		}
		if ctx.Err() != nil {
			return
		}
		s.matchSlot.deliver(gen, sidebarMatchResult{items: items})
	}()
}

func (s *Sidebar) applyPendingCatalogMatches(res sidebarMatchResult) {
	if len(s.allEntries) == 0 || len(res.items) == 0 {
		return
	}

	byID := make(map[string]sidebarMatchItem, len(res.items))
	for _, item := range res.items {
		byID[item.appID] = item
	}

	var changedIDs []string
	for i := range s.allEntries {
		id := s.allEntries[i].Game.AppID
		item, ok := byID[id]
		if !ok {
			continue
		}
		if renoDXMatchEqual(s.allEntries[i].RenoDX, item.renodx) && lumaMatchEqual(s.allEntries[i].Luma, item.luma) {
			continue
		}
		s.allEntries[i].RenoDX = item.renodx
		s.allEntries[i].Luma = item.luma
		if entry, exists := s.entriesByID[id]; exists {
			entry.RenoDX = item.renodx
			entry.Luma = item.luma
			s.entriesByID[id] = entry
		}
		changedIDs = append(changedIDs, id)
	}
	if len(changedIDs) == 0 {
		return
	}

	if s.activeFilterName() == sidebarFilterHDRMods {
		s.applyFilter()
		return
	}
	for _, id := range changedIDs {
		if rw := s.boundByAppID[id]; rw != nil {
			s.bindRowWidgets(rw, id)
		}
	}
}

func (s *Sidebar) cancelCatalogMatches() {
	s.matchSlot.invalidate()
}

func renoDXMatchEqual(a, b *catalog.RenoDXMatch) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func lumaMatchEqual(a, b *catalog.LumaMatch) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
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
		hadSelection := s.selectedID != ""
		if s.forceNotify || hadSelection {
			s.forceNotify = false
			s.selectedID = ""
			if s.onEmpty != nil {
				s.onEmpty(len(s.allEntries) > 0)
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

func matchesSidebarFilter(entry GameEntry, filter string) bool {
	switch filter {
	case sidebarFilterConfigured:
		return entry.Configured || entry.Applied
	case sidebarFilterHDRMods:
		return entry.RenoDX != nil || entry.Luma != nil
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
	case sidebarFilterHDRMods:
		return "No installed games match a RenoDX or Luma catalog entry."
	default:
		return "Try a different game title or App ID."
	}
}
