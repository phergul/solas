package ui

import (
	"codeberg.org/puregotk/puregotk/v4/adw"
	"codeberg.org/puregotk/puregotk/v4/gdk"
	"codeberg.org/puregotk/puregotk/v4/gtk"
)

const (
	aboutGitHubURL = "https://github.com/phergul/solas"
	aboutIssuesURL = "https://github.com/phergul/solas/issues"
)

// AboutDialog manages the Solas About dialog and retains its GTK signal closures.
type AboutDialog struct {
	dialog       *adw.Dialog
	window       *adw.ApplicationWindow
	toastOverlay *adw.ToastOverlay
	navigation   *adw.NavigationView
	btnVersion   *gtk.Button
	rowGitHub    *adw.ActionRow
	rowIssues    *adw.ActionRow
	rowLegal     *adw.ActionRow
	version      string

	cbVersionClicked  func(gtk.Button)
	cbGitHubActivated func(adw.ActionRow)
	cbIssuesActivated func(adw.ActionRow)
	cbLegalActivated  func(adw.ActionRow)
}

func newAboutDialog(builder *gtk.Builder, window *adw.ApplicationWindow, version string) *AboutDialog {
	obj := builder.GetObject("about_dialog")
	if obj == nil {
		return nil
	}

	a := &AboutDialog{
		dialog:     adw.DialogNewFromInternalPtr(obj.GoPointer()),
		window:     window,
		btnVersion: getButton(builder, "btn_about_version"),
		rowGitHub:  getActionRow(builder, "row_about_github"),
		rowIssues:  getActionRow(builder, "row_about_issues"),
		rowLegal:   getActionRow(builder, "row_about_legal"),
		version:    version,
	}
	if toastObj := builder.GetObject("about_toast_overlay"); toastObj != nil {
		a.toastOverlay = adw.ToastOverlayNewFromInternalPtr(toastObj.GoPointer())
	}
	if navObj := builder.GetObject("about_navigation"); navObj != nil {
		a.navigation = adw.NavigationViewNewFromInternalPtr(navObj.GoPointer())
	}

	if a.btnVersion != nil {
		a.btnVersion.SetLabel(version)
		a.cbVersionClicked = func(_ gtk.Button) {
			if display := gdk.DisplayGetDefault(); display != nil {
				if clip := display.GetClipboard(); clip != nil {
					clip.SetText(a.version)
					if a.toastOverlay != nil {
						a.toastOverlay.AddToast(adw.NewToast("Copied to clipboard"))
					}
				}
			}
		}
		a.btnVersion.ConnectClicked(&a.cbVersionClicked)
	}

	if a.rowGitHub != nil {
		a.cbGitHubActivated = func(_ adw.ActionRow) {
			a.openURL(aboutGitHubURL)
		}
		a.rowGitHub.ConnectActivated(&a.cbGitHubActivated)
	}

	if a.rowIssues != nil {
		a.cbIssuesActivated = func(_ adw.ActionRow) {
			a.openURL(aboutIssuesURL)
		}
		a.rowIssues.ConnectActivated(&a.cbIssuesActivated)
	}

	if a.rowLegal != nil {
		a.cbLegalActivated = func(_ adw.ActionRow) {
			if a.navigation != nil {
				a.navigation.PushByTag("legal")
			}
		}
		a.rowLegal.ConnectActivated(&a.cbLegalActivated)
	}

	return a
}

// Present displays the About dialog reset to its main page.
func (a *AboutDialog) Present() {
	if a == nil || a.dialog == nil || a.window == nil {
		return
	}
	if a.navigation != nil {
		a.navigation.PopToTag("main")
	}
	if isDialogPresented(&a.dialog.Widget) {
		return
	}
	a.dialog.Present(&a.window.Widget)
}

func (a *AboutDialog) openURL(url string) {
	launcher := gtk.NewUriLauncher(url)
	var parent *gtk.Window
	if a.window != nil {
		parent = &a.window.Window
	}
	launcher.Launch(parent, nil, nil, 0)
}
