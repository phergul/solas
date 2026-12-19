package ui

import (
	"fmt"
	"maps"
	"runtime"
	"slices"
	"strings"

	"codeberg.org/puregotk/puregotk/v4/adw"
	"codeberg.org/puregotk/puregotk/v4/gtk"
	"github.com/phergul/solas/internal/host"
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

func newAboutDialog(window *adw.ApplicationWindow, version string, hostInfo host.Info) *AboutDialog {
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
	dlg.SetDebugInfo(formatAboutDebugInfo(version, hostInfo))
	dlg.SetDebugInfoFilename("solas-debug-info.txt")

	return &AboutDialog{
		dialog:  dlg,
		window:  window,
		version: version,
	}
}

func formatAboutDebugInfo(version string, info host.Info) string {
	var b strings.Builder

	fmt.Fprintf(&b, "Solas: %s (%s/%s, %s)\n", version, runtime.GOOS, runtime.GOARCH, runtime.Version())

	session := info.Session
	if session == "" {
		session = host.SessionUnknown
	}
	gpu := info.GPUVendor
	if gpu == "" {
		gpu = host.GPUUnknown
	}
	fmt.Fprintf(&b, "Session: %s\n", session)
	fmt.Fprintf(&b, "GPU Vendor: %s\n", gpu)

	if len(info.Binaries) > 0 {
		b.WriteString("\nBinaries:\n")
		for _, name := range slices.Sorted(maps.Keys(info.Binaries)) {
			status := "not found"
			if info.Binaries[name] {
				status = "found"
			}
			fmt.Fprintf(&b, "  %s: %s\n", name, status)
		}
	}

	if len(info.Libraries) > 0 {
		b.WriteString("\nLibraries:\n")
		for _, name := range slices.Sorted(maps.Keys(info.Libraries)) {
			status := "not found"
			if info.Libraries[name] {
				status = "found"
			}
			fmt.Fprintf(&b, "  %s: %s\n", name, status)
		}
	}

	b.WriteString("\nVulkan Layers:\n")
	if len(info.VulkanLayers) == 0 {
		b.WriteString("  None detected\n")
	} else {
		layers := slices.Clone(info.VulkanLayers)
		slices.Sort(layers)
		layers = slices.Compact(layers)
		for _, layer := range layers {
			fmt.Fprintf(&b, "  %s\n", layer)
		}
	}

	return strings.TrimRight(b.String(), "\n")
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
