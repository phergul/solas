package ui

import (
	"fmt"
	"path"
	"strings"

	"codeberg.org/puregotk/puregotk/v4/adw"
	"codeberg.org/puregotk/puregotk/v4/gtk"
	"github.com/phergul/solas/internal/inspect"
	"github.com/phergul/solas/internal/safeio"
)

func (c *detailControls) populateTargetExe(selectedRel string, analysis inspect.Analysis, preserveExpanded bool) {
	if c.rowModTargetExe == nil {
		return
	}
	prevPop := c.populating
	c.populating = true
	defer func() { c.populating = prevPop }()

	wasExpanded := preserveExpanded && c.rowModTargetExe.GetExpanded()

	for _, row := range c.targetExeChildRows {
		c.rowModTargetExe.Remove(&row.Widget)
	}
	c.targetExeChildRows = nil
	c.targetExeRadios = nil
	clear(c.targetExeByPtr)

	selectedRel = safeio.NormalizeRelPath(selectedRel)
	c.userTargetExeOverride = selectedRel
	show := len(analysis.Candidates) > 1 || selectedRel != ""
	c.rowModTargetExe.SetVisible(show)
	if !show {
		c.rowModTargetExe.SetExpanded(false)
		if c.btnTargetExeReset != nil {
			c.btnTargetExeReset.SetVisible(false)
		}
		return
	}

	type targetExeOption struct {
		value    string
		title    string
		subtitle string
	}

	autoSub := "Automatically select best game executable"
	if len(analysis.Candidates) > 0 {
		autoSub = formatCandidateFullSummary(analysis.Candidates[0], false)
	} else if analysis.PrimaryRelExe != "" {
		autoSub = analysis.PrimaryRelExe
	}

	opts := make([]targetExeOption, 0, len(analysis.Candidates)+2)
	opts = append(opts, targetExeOption{
		value:    "",
		title:    "Automatic",
		subtitle: autoSub,
	})

	selectedIdx := 0
	matched := selectedRel == ""
	for _, cand := range analysis.Candidates {
		opts = append(opts, targetExeOption{
			value:    cand.RelPath,
			title:    path.Base(cand.RelPath),
			subtitle: formatCandidateDirAndMeta(cand, false),
		})
		if !matched && cand.RelPath == selectedRel {
			selectedIdx = len(opts) - 1
			matched = true
		}
	}
	if !matched {
		for i, cand := range analysis.Candidates {
			if strings.EqualFold(cand.RelPath, selectedRel) {
				selectedIdx = i + 1
				matched = true
				break
			}
		}
	}
	if !matched && selectedRel != "" {
		opts = append(opts, targetExeOption{
			value:    selectedRel,
			title:    path.Base(selectedRel),
			subtitle: selectedRel + " (Not found)",
		})
		selectedIdx = len(opts) - 1
	}

	if c.targetExeByPtr == nil {
		c.targetExeByPtr = make(map[uintptr]string, len(opts))
	}

	var groupRadio *gtk.CheckButton
	for i, opt := range opts {
		row := adw.NewActionRow()
		row.SetUseMarkup(false)
		row.SetTitle(opt.title)
		row.SetSubtitle(opt.subtitle)

		radio := gtk.NewCheckButton()
		radio.SetValign(gtk.AlignCenterValue)
		if groupRadio == nil {
			groupRadio = radio
		} else {
			radio.SetGroup(groupRadio)
		}
		if i == selectedIdx {
			radio.SetActive(true)
		}

		c.targetExeByPtr[radio.GoPointer()] = opt.value
		radio.ConnectToggled(&c.cbTargetExeToggled)

		row.AddPrefix(&radio.Widget)
		row.SetActivatableWidget(&radio.Widget)
		c.rowModTargetExe.AddRow(&row.Widget)
		c.targetExeChildRows = append(c.targetExeChildRows, row)
		c.targetExeRadios = append(c.targetExeRadios, radio)
	}

	c.rowModTargetExe.SetExpanded(wasExpanded || (!matched && selectedRel != ""))
	c.syncTargetExeSubtitle(opts[selectedIdx].value)
}

func (c *detailControls) selectedTargetExe() string {
	return c.userTargetExeOverride
}

func (c *detailControls) syncTargetExeSubtitle(selectedRel string) {
	if c.rowModTargetExe == nil {
		return
	}
	selectedRel = safeio.NormalizeRelPath(selectedRel)
	if c.btnTargetExeReset != nil {
		c.btnTargetExeReset.SetVisible(selectedRel != "")
	}
	if selectedRel == "" {
		if len(c.currentAnalysis.Candidates) > 0 {
			c.rowModTargetExe.SetSubtitle(fmt.Sprintf("%s (Automatic)", path.Base(c.currentAnalysis.Candidates[0].RelPath)))
		} else if c.currentAnalysis.PrimaryRelExe != "" {
			c.rowModTargetExe.SetSubtitle(fmt.Sprintf("%s (Automatic)", path.Base(c.currentAnalysis.PrimaryRelExe)))
		} else {
			c.rowModTargetExe.SetSubtitle("Automatic")
		}
		return
	}
	for _, cand := range c.currentAnalysis.Candidates {
		if cand.RelPath == selectedRel || strings.EqualFold(cand.RelPath, selectedRel) {
			c.rowModTargetExe.SetSubtitle(fmt.Sprintf("%s (Override)", path.Base(cand.RelPath)))
			return
		}
	}
	c.rowModTargetExe.SetSubtitle(fmt.Sprintf("%s (Not found)", path.Base(selectedRel)))
}

func formatCandidateDirAndMeta(cand inspect.ExecutableCandidate, allAPIs bool) string {
	dir := path.Dir(cand.RelPath)
	location := "Game root"
	if dir != "" && dir != "." {
		location = dir + "/"
	}
	meta := formatCandidateMeta(cand, allAPIs)
	if meta == "" {
		return location
	}
	return fmt.Sprintf("%s (%s)", location, meta)
}

func formatCandidateFullSummary(cand inspect.ExecutableCandidate, allAPIs bool) string {
	meta := formatCandidateMeta(cand, allAPIs)
	if meta == "" {
		return cand.RelPath
	}
	return fmt.Sprintf("%s (%s)", cand.RelPath, meta)
}

func formatCandidateMeta(cand inspect.ExecutableCandidate, allAPIs bool) string {
	var meta []string
	if cand.IsNativeLinux {
		meta = append(meta, "Native Linux")
	} else if cand.Arch != "" && cand.Arch != inspect.ArchUnknown {
		meta = append(meta, string(cand.Arch))
	}
	if len(cand.GraphicsAPIs) > 0 {
		if allAPIs {
			meta = append(meta, joinStringTypes(cand.GraphicsAPIs, ""))
		} else {
			meta = append(meta, string(cand.GraphicsAPIs[0]))
		}
	}
	return strings.Join(meta, ", ")
}
