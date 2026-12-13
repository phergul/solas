package ui

import (
	"strings"

	"codeberg.org/puregotk/puregotk/v4/adw"
	"codeberg.org/puregotk/puregotk/v4/gdk"
	"codeberg.org/puregotk/puregotk/v4/gtk"
)

type errorDialogPresenter func(heading, summary, details string)

// errorDialog presents full, untruncated error details with Copy and Open Log actions.
type errorDialog struct {
	defaultParent *adw.ApplicationWindow
	logPath       string
	openPath      func(string) error
	notifyToast   func(string)

	// Retained active dialog and response closure so Go GC cannot collect them.
	activeDialog *adw.AlertDialog
	cbResponse   func(adw.AlertDialog, string)
}

func newErrorDialog(
	parent *adw.ApplicationWindow,
	logPath string,
	openPath func(string) error,
	notifyToast func(string),
) *errorDialog {
	return &errorDialog{
		defaultParent: parent,
		logPath:       strings.TrimSpace(logPath),
		openPath:      openPath,
		notifyToast:   notifyToast,
	}
}

func (e *errorDialog) present(heading, summary, details string) {
	if e.defaultParent == nil {
		if e.notifyToast != nil {
			e.notifyToast(heading + ": " + details)
		}
		return
	}
	e.presentOn(&e.defaultParent.Widget, heading, summary, details)
}

func (e *errorDialog) presentOn(parent *gtk.Widget, heading, summary, details string) {
	if parent == nil {
		if e.defaultParent != nil {
			parent = &e.defaultParent.Widget
		} else {
			if e.notifyToast != nil {
				e.notifyToast(heading + ": " + details)
			}
			return
		}
	}

	dlg := adw.NewAlertDialog(heading, summary)
	dlg.SetPreferWideLayout(true)

	details = strings.TrimSpace(details)
	if details != "" {
		tv := gtk.NewTextView()
		tv.SetEditable(false)
		tv.SetCursorVisible(false)
		tv.SetMonospace(true)
		tv.SetWrapMode(gtk.WrapWordCharValue)
		tv.SetTopMargin(8)
		tv.SetBottomMargin(8)
		tv.SetLeftMargin(10)
		tv.SetRightMargin(10)
		if buf := tv.GetBuffer(); buf != nil {
			buf.SetText(details, int32(len(details)))
		}

		scrolled := gtk.NewScrolledWindow()
		scrolled.SetHasFrame(true)
		scrolled.SetPolicy(gtk.PolicyNeverValue, gtk.PolicyAutomaticValue)
		scrolled.SetMinContentHeight(88)
		scrolled.SetMaxContentHeight(260)
		scrolled.SetPropagateNaturalHeight(true)
		scrolled.SetChild(&tv.Widget)
		dlg.SetExtraChild(&scrolled.Widget)
	}

	canOpenLog := e.logPath != "" && e.openPath != nil
	if details != "" {
		dlg.AddResponse("copy", "Copy Error")
	}
	if canOpenLog {
		dlg.AddResponse("open-log", "Open Log")
	}
	dlg.AddResponse("close", "Close")
	dlg.SetDefaultResponse("close")
	dlg.SetCloseResponse("close")

	e.activeDialog = dlg
	e.cbResponse = func(_ adw.AlertDialog, response string) {
		e.activeDialog = nil
		switch response {
		case "copy":
			if display := gdk.DisplayGetDefault(); display != nil {
				if clip := display.GetClipboard(); clip != nil {
					clip.SetText(details)
					if e.notifyToast != nil {
						e.notifyToast("Error details copied to clipboard")
					}
				}
			}
		case "open-log":
			if canOpenLog {
				if err := e.openPath(e.logPath); err != nil && e.notifyToast != nil {
					e.notifyToast("Failed to open log file: " + err.Error())
				}
			}
		}
	}
	dlg.ConnectResponse(&e.cbResponse)
	dlg.Present(parent)
}
