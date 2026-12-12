package ui

import (
	_ "embed"
	"fmt"
	"os"

	"codeberg.org/puregotk/puregotk/v4/adw"
	"codeberg.org/puregotk/puregotk/v4/gdk"
	"codeberg.org/puregotk/puregotk/v4/gio"
	"codeberg.org/puregotk/puregotk/v4/glib"
	"codeberg.org/puregotk/puregotk/v4/gtk"
	"github.com/phergul/solas/internal/host"
)

// AppID is the reverse-DNS application identifier for Solas.
const AppID = "io.github.phergul.Solas"

//go:embed blueprint/window.ui
var windowUI string

//go:embed style.css
var styleCSS string

// App owns the GTK4 / Libadwaita application shell and retains signal handler closures.
type App struct {
	adwApp      *adw.Application
	window      *adw.ApplicationWindow
	cssProvider *gtk.CssProvider
	hostInfo    host.Info
	smokeExit   bool

	// Retain GTK/GLib callback closures on the struct so Go's GC cannot collect active handlers.
	onActivate  func(gio.Application)
	onSmokeExit glib.SourceFunc
}

// Run initializes and runs the Solas GTK4/Libadwaita GUI.
func Run(info host.Info) int {
	smokeExit := os.Getenv("SOLAS_SMOKE_EXIT") == "1"

	flags := gio.GApplicationFlagsNoneValue
	if smokeExit {
		flags = gio.GApplicationNonUniqueValue
	}

	app := &App{
		adwApp:    adw.NewApplication(AppID, flags),
		hostInfo:  info,
		smokeExit: smokeExit,
	}

	app.onActivate = func(_ gio.Application) {
		app.activate()
	}
	app.adwApp.ConnectActivate(&app.onActivate)

	return int(app.adwApp.Run(0, nil))
}

func (a *App) activate() {
	if a.window != nil {
		a.window.Present()
		return
	}

	a.loadCSS()

	builder := gtk.NewBuilder()
	if _, err := builder.AddFromString(windowUI, len(windowUI)); err != nil {
		fmt.Fprintf(os.Stderr, "solas: failed to load UI blueprint: %v\n", err)
		a.adwApp.Quit()
		return
	}

	winObj := builder.GetObject("main_window")
	if winObj == nil {
		fmt.Fprintln(os.Stderr, "solas: missing main_window object in UI blueprint")
		a.adwApp.Quit()
		return
	}

	a.window = adw.ApplicationWindowNewFromInternalPtr(winObj.GoPointer())
	a.populateHostFooter(builder)
	a.adwApp.AddWindow(&a.window.Window)
	a.window.Present()

	if a.smokeExit {
		a.onSmokeExit = func(_ uintptr) bool {
			a.adwApp.Quit()
			return glib.SOURCE_REMOVE
		}
		glib.IdleAdd(&a.onSmokeExit, 0)
	}
}

func (a *App) loadCSS() {
	display := gdk.DisplayGetDefault()
	if display == nil {
		return
	}
	a.cssProvider = gtk.NewCssProvider()
	a.cssProvider.LoadFromString(styleCSS)
	gtk.StyleContextAddProviderForDisplay(
		display,
		a.cssProvider,
		uint32(gtk.STYLE_PROVIDER_PRIORITY_APPLICATION),
	)
}

func (a *App) populateHostFooter(builder *gtk.Builder) {
	if obj := builder.GetObject("host_session_label"); obj != nil {
		lbl := gtk.LabelNewFromInternalPtr(obj.GoPointer())
		lbl.SetText(fmt.Sprintf("Session: %s", a.hostInfo.Session))
	}

	if obj := builder.GetObject("host_gpu_label"); obj != nil {
		lbl := gtk.LabelNewFromInternalPtr(obj.GoPointer())
		lbl.SetText(fmt.Sprintf("GPU: %s", a.hostInfo.GPUVendor))
	}

	toolsObj := builder.GetObject("host_tools_box")
	if toolsObj == nil {
		return
	}
	toolsBox := gtk.BoxNewFromInternalPtr(toolsObj.GoPointer())

	type toolBadge struct {
		name      string
		available bool
	}

	badges := []toolBadge{
		{name: "gamescope", available: a.hostInfo.Tools.Gamescope},
		{name: "mangohud", available: a.hostInfo.Tools.MangoHud},
		{name: "gamemode", available: a.hostInfo.Tools.GameMode},
		{name: "lsfg-vk", available: a.hostInfo.Tools.LSFGVK},
	}

	for _, b := range badges {
		lbl := gtk.NewLabel(b.name)
		lbl.AddCssClass("caption")
		lbl.AddCssClass("host-pill")
		if b.available {
			lbl.AddCssClass("host-tool-available")
			lbl.SetTooltipText(fmt.Sprintf("%s available", b.name))
		} else {
			lbl.AddCssClass("host-tool-missing")
			lbl.SetTooltipText(fmt.Sprintf("%s not detected", b.name))
		}
		toolsBox.Append(&lbl.Widget)
	}
}
