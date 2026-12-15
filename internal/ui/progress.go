package ui

import (
	"fmt"

	"codeberg.org/puregotk/puregotk/v4/glib"
	"codeberg.org/puregotk/puregotk/v4/gtk"
	"github.com/phergul/solas/internal/fetch"
)

const progressPulseIntervalMs = 90

// progressView manages a collapsible Gtk.Revealer containing a Gtk.ProgressBar and caption label.
type progressView struct {
	revealer     *gtk.Revealer
	bar          *gtk.ProgressBar
	label        *gtk.Label
	pulseTimerID uint32
	onPulse      glib.SourceFunc
}

func newProgressView(builder *gtk.Builder, revealerID, barID, labelID string) *progressView {
	pv := &progressView{}
	if obj := builder.GetObject(revealerID); obj != nil {
		pv.revealer = gtk.RevealerNewFromInternalPtr(obj.GoPointer())
	}
	if obj := builder.GetObject(barID); obj != nil {
		pv.bar = gtk.ProgressBarNewFromInternalPtr(obj.GoPointer())
	}
	if obj := builder.GetObject(labelID); obj != nil {
		pv.label = gtk.LabelNewFromInternalPtr(obj.GoPointer())
	}
	pv.onPulse = func(_ uintptr) bool {
		if pv.bar != nil {
			pv.bar.Pulse()
		}
		return glib.SOURCE_CONTINUE
	}
	return pv
}

func (pv *progressView) Show(p fetch.Progress) {
	if pv == nil {
		return
	}
	if pv.label != nil {
		pv.label.SetText(formatProgressText(p))
	}
	if pv.bar != nil {
		if !p.Indeterminate && p.Total > 0 {
			pv.stopPulse()
			frac := min(max(float64(p.Current)/float64(p.Total), 0), 1)
			pv.bar.SetFraction(frac)
		} else {
			pv.startPulse()
		}
	}
	if pv.revealer != nil {
		pv.revealer.SetRevealChild(true)
	}
}

func (pv *progressView) Hide() {
	if pv == nil {
		return
	}
	pv.stopPulse()
	if pv.revealer != nil {
		pv.revealer.SetRevealChild(false)
	}
}

func (pv *progressView) startPulse() {
	if pv.bar != nil {
		pv.bar.Pulse()
	}
	if pv.pulseTimerID == 0 {
		pv.pulseTimerID = glib.TimeoutAdd(progressPulseIntervalMs, &pv.onPulse, 0)
	}
}

func (pv *progressView) stopPulse() {
	if pv.pulseTimerID != 0 {
		glib.SourceRemove(pv.pulseTimerID)
		pv.pulseTimerID = 0
	}
}

func formatProgressText(p fetch.Progress) string {
	stage := p.Stage
	if stage == "" {
		stage = "Working..."
	}
	switch {
	case !p.Indeterminate && p.Total > 0:
		return fmt.Sprintf("%s (%s / %s)", stage, formatBytes(p.Current), formatBytes(p.Total))
	case p.Current > 0:
		return fmt.Sprintf("%s (%s)", stage, formatBytes(p.Current))
	default:
		return stage
	}
}
