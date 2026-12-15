package ui

import (
	"codeberg.org/puregotk/puregotk/v4/adw"
	"codeberg.org/puregotk/puregotk/v4/gtk"
)

const (
	aboutGitHubURL = "https://github.com/phergul/solas"
	aboutIssuesURL = "https://github.com/phergul/solas/issues"
)

// AboutDialog manages the native Libadwaita About dialog.
type AboutDialog struct {
	dialog  *adw.AboutDialog
	window  *adw.ApplicationWindow
	version string
}

func newAboutDialog(window *adw.ApplicationWindow, version string) *AboutDialog {
	dlg := adw.NewAboutDialog()
	dlg.SetApplicationName("Solas")
	dlg.SetApplicationIcon(AppID)
	dlg.SetDeveloperName("phergul")
	dlg.SetVersion(version)
	dlg.SetComments("Linux-native graphics mod and Steam Proton launch manager")
	dlg.SetWebsite(aboutGitHubURL)
	dlg.SetIssueUrl(aboutIssuesURL)
	dlg.SetCopyright("Copyright (c) phergul")
	dlg.SetLicenseType(gtk.LicenseMitX11Value)

	return &AboutDialog{
		dialog:  dlg,
		window:  window,
		version: version,
	}
}

// Present displays the native AdwAboutDialog.
func (a *AboutDialog) Present() {
	if a == nil || a.dialog == nil || a.window == nil {
		return
	}
	if isDialogPresented(&a.dialog.Widget) {
		return
	}
	a.dialog.Present(&a.window.Widget)
}

// ShortcutsDialog manages the native Libadwaita Keyboard Shortcuts dialog.
type ShortcutsDialog struct {
	dialog *adw.ShortcutsDialog
	window *adw.ApplicationWindow
}

func newShortcutsDialog(window *adw.ApplicationWindow) *ShortcutsDialog {
	dlg := adw.NewShortcutsDialog()

	navSec := adw.NewShortcutsSection("Navigation")
	navSec.Add(adw.NewShortcutsItem("Filter games", "<Primary>f"))
	navSec.Add(adw.NewShortcutsItem("Rescan Steam libraries", "<Primary>r F5"))
	dlg.Add(navSec)

	appSec := adw.NewShortcutsSection("Application")
	appSec.Add(adw.NewShortcutsItem("Preferences", "<Primary>comma"))
	appSec.Add(adw.NewShortcutsItem("Keyboard Shortcuts", "<Primary>question"))
	appSec.Add(adw.NewShortcutsItem("Quit", "<Primary>q"))
	dlg.Add(appSec)

	return &ShortcutsDialog{
		dialog: dlg,
		window: window,
	}
}

// Present displays the Keyboard Shortcuts dialog.
func (s *ShortcutsDialog) Present() {
	if s == nil || s.dialog == nil || s.window == nil {
		return
	}
	if isDialogPresented(&s.dialog.Widget) {
		return
	}
	s.dialog.Present(&s.window.Widget)
}
