package ui

import (
	"strings"

	"codeberg.org/puregotk/puregotk/v4/adw"
	"codeberg.org/puregotk/puregotk/v4/gtk"
)

type errorDialogPresenter func(heading, summary, details string)

type queuedError struct {
	parent  *gtk.Widget
	heading string
	summary string
	details string
}

// errorDialog presents full, untruncated error details with Copy and Open Log actions.
type errorDialog struct {
	defaultParent *adw.ApplicationWindow
	logPath       string
	openPath      func(string) error
	notifyToast   func(string)

	// Retained active dialog, response closure, and overflow queue so overlapping errors
	// never clobber the active dialog's handler or leak purego callback slots.
	activeDialog     *adw.AlertDialog
	activeDetails    string
	activeCanOpenLog bool
	queue            []queuedError
	cbResponse       func(adw.AlertDialog, string)
}

func newErrorDialog(
	parent *adw.ApplicationWindow,
	logPath string,
	openPath func(string) error,
	notifyToast func(string),
) *errorDialog {
	e := &errorDialog{
		defaultParent: parent,
		logPath:       strings.TrimSpace(logPath),
		openPath:      openPath,
		notifyToast:   notifyToast,
	}
	e.cbResponse = func(_ adw.AlertDialog, response string) {
		details := e.activeDetails
		canOpenLog := e.activeCanOpenLog
		e.activeDialog = nil
		e.activeDetails = ""
		e.activeCanOpenLog = false

		switch response {
		case "copy":
			if copyToClipboard(details) && e.notifyToast != nil {
				e.notifyToast("Error details copied to clipboard")
			}
		case "open-log":
			if canOpenLog {
				if err := e.openPath(e.logPath); err != nil && e.notifyToast != nil {
					e.notifyToast("Failed to open log file: " + err.Error())
				}
			}
		}

		if len(e.queue) > 0 {
			next := e.queue[0]
			e.queue = e.queue[1:]
			e.showNow(next)
		}
	}
	return e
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

	item := queuedError{
		parent:  parent,
		heading: heading,
		summary: summary,
		details: strings.TrimSpace(details),
	}
	if e.activeDialog != nil {
		e.queue = append(e.queue, item)
		return
	}
	e.showNow(item)
}

func (e *errorDialog) showNow(item queuedError) {
	parent := item.parent
	if parent == nil || !parent.GetMapped() {
		if e.defaultParent != nil {
			parent = &e.defaultParent.Widget
		} else {
			parent = nil
		}
	}
	if parent == nil {
		if e.notifyToast != nil {
			e.notifyToast(item.heading + ": " + item.details)
		}
		return
	}

	dlg := adw.NewAlertDialog(item.heading, item.summary)
	dlg.SetPreferWideLayout(true)

	details := item.details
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
	e.activeDetails = details
	e.activeCanOpenLog = canOpenLog
	dlg.ConnectResponse(&e.cbResponse)
	dlg.Present(parent)
}
