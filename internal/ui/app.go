package ui

import (
	"context"
	_ "embed"
	"fmt"
	"os"
	"sync"

	"codeberg.org/puregotk/puregotk/v4/adw"
	"codeberg.org/puregotk/puregotk/v4/gdk"
	"codeberg.org/puregotk/puregotk/v4/gio"
	"codeberg.org/puregotk/puregotk/v4/glib"
	"codeberg.org/puregotk/puregotk/v4/gtk"
	"github.com/phergul/solas/internal/config"
	"github.com/phergul/solas/internal/host"
	"github.com/phergul/solas/internal/inspect"
	"github.com/phergul/solas/internal/steam"
)

// AppID is the reverse-DNS application identifier for Solas.
const AppID = "io.github.phergul.Solas"

//go:embed blueprint/window.ui
var windowUI string

//go:embed style.css
var styleCSS string

// GameEntry pairs read-only Steam discovery metadata with binary inspection results.
type GameEntry struct {
	Game     steam.Game
	Analysis inspect.Analysis
}

// ScanFunc loads read-only Steam games and binary analyses for the UI to present.
type ScanFunc func(ctx context.Context) ([]GameEntry, error)

// Actions injects domain operations so internal/ui remains presentation-only.
type Actions struct {
	Scan        ScanFunc
	LoadConfig  func(appID string) (config.GameConfig, bool, error)
	SaveConfig  func(cfg config.GameConfig) error
	ResetConfig func(appID string) error
	PlayGame    func(appID string) error
	HookCommand func() string
	AutoHook    func(entry GameEntry) (steam.HookResult, error)
}

type scanResultMsg struct {
	gen     uint64
	entries []GameEntry
	err     error
}

// App owns the GTK4 / Libadwaita application shell and retains signal handler closures.
type App struct {
	adwApp       *adw.Application
	window       *adw.ApplicationWindow
	toastOverlay *adw.ToastOverlay
	splitView    *adw.NavigationSplitView
	cssProvider  *gtk.CssProvider
	hostInfo     host.Info
	actions      Actions
	smokeExit    bool

	sidebar *Sidebar
	detail  *Detail

	scanMu      sync.Mutex
	scanGen     uint64
	scanCancel  context.CancelFunc
	pendingScan *scanResultMsg

	// Retain GTK/GLib callback closures on the struct so Go's GC cannot collect active handlers.
	onActivate    func(gio.Application)
	onSmokeExit   glib.SourceFunc
	onScanApplied glib.SourceFunc
}

// Run initializes and runs the Solas GTK4/Libadwaita GUI.
func Run(info host.Info, actions Actions) int {
	smokeExit := os.Getenv("SOLAS_SMOKE_EXIT") == "1"

	flags := gio.GApplicationFlagsNoneValue
	if smokeExit {
		flags = gio.GApplicationNonUniqueValue
	}

	app := &App{
		adwApp:    adw.NewApplication(AppID, flags),
		hostInfo:  info,
		actions:   actions,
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
	if toastObj := builder.GetObject("toast_overlay"); toastObj != nil {
		a.toastOverlay = adw.ToastOverlayNewFromInternalPtr(toastObj.GoPointer())
	}
	if splitObj := builder.GetObject("split_view"); splitObj != nil {
		a.splitView = adw.NavigationSplitViewNewFromInternalPtr(splitObj.GoPointer())
	}

	detailActions := a.actions
	if a.smokeExit {
		// Smoke mode must not read or mutate user config/Steam files.
		detailActions = smokeActions()
	}

	a.detail = newDetail(builder, a.window, a.hostInfo, detailActions, a.showToast, a.handleEntryUpdated)
	a.sidebar = newSidebar(builder, a.handleGameSelected, a.startScan)

	a.onScanApplied = func(_ uintptr) bool {
		a.applyPendingScan()
		return glib.SOURCE_REMOVE
	}

	a.adwApp.AddWindow(&a.window.Window)
	a.window.Present()

	if a.smokeExit {
		entry := syntheticSmokeEntry()
		if a.sidebar != nil {
			a.sidebar.SetEntries([]GameEntry{entry}, nil)
		}
		if a.detail != nil {
			a.detail.ShowGame(entry)
		}
		a.onSmokeExit = func(_ uintptr) bool {
			a.adwApp.Quit()
			return glib.SOURCE_REMOVE
		}
		glib.IdleAdd(&a.onSmokeExit, 0)
		return
	}

	a.startScan()
}

func (a *App) showToast(message string) {
	if a.toastOverlay == nil || message == "" {
		return
	}
	toast := adw.NewToast(message)
	a.toastOverlay.AddToast(toast)
}

func (a *App) handleEntryUpdated(updated GameEntry) {
	if a.sidebar == nil {
		return
	}
	for i := range a.sidebar.allEntries {
		if a.sidebar.allEntries[i].Game.AppID == updated.Game.AppID {
			a.sidebar.allEntries[i] = updated
			break
		}
	}
	for i := range a.sidebar.filtered {
		if a.sidebar.filtered[i].Game.AppID == updated.Game.AppID {
			a.sidebar.filtered[i] = updated
			break
		}
	}
}

func (a *App) handleGameSelected(entry GameEntry) {
	if a.detail != nil {
		a.detail.ShowGame(entry)
	}
	if a.splitView != nil {
		a.splitView.SetShowContent(true)
	}
}

func (a *App) startScan() {
	if a.actions.Scan == nil {
		if a.sidebar != nil {
			a.sidebar.SetEntries(nil, nil)
		}
		if a.detail != nil {
			a.detail.ShowEmpty("No Scanner Configured", "Unable to scan Steam libraries.")
		}
		return
	}

	a.scanMu.Lock()
	if a.scanCancel != nil {
		a.scanCancel()
	}
	a.scanGen++
	gen := a.scanGen
	ctx, cancel := context.WithCancel(context.Background())
	a.scanCancel = cancel
	a.scanMu.Unlock()

	if a.sidebar != nil {
		a.sidebar.SetLoading(true)
	}

	go func() {
		entries, err := a.actions.Scan(ctx)
		if ctx.Err() != nil {
			return
		}

		a.scanMu.Lock()
		if gen != a.scanGen {
			a.scanMu.Unlock()
			return
		}
		a.pendingScan = &scanResultMsg{
			gen:     gen,
			entries: entries,
			err:     err,
		}
		a.scanMu.Unlock()

		glib.IdleAdd(&a.onScanApplied, 0)
	}()
}

func (a *App) applyPendingScan() {
	a.scanMu.Lock()
	msg := a.pendingScan
	a.pendingScan = nil
	currentGen := a.scanGen
	a.scanMu.Unlock()

	if msg == nil || msg.gen != currentGen {
		return
	}

	if a.sidebar != nil {
		a.sidebar.SetEntries(msg.entries, msg.err)
	}
	if a.detail != nil {
		if msg.err != nil {
			a.detail.ShowEmpty("Scan Failed", msg.err.Error())
		} else if len(msg.entries) == 0 {
			a.detail.ShowEmpty("No Steam Games Found", "Install a Steam game or verify your Steam library path, then click Refresh.")
		}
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

func syntheticSmokeEntry() GameEntry {
	return GameEntry{
		Game: steam.Game{
			AppID:         "1091500",
			Name:          "Cyberpunk 2077 (Smoke)",
			InstallDir:    "/tmp/solas-smoke/Cyberpunk 2077",
			PrefixPath:    "/tmp/solas-smoke/compatdata/1091500/pfx",
			ProtonVersion: "9.0-4",
			LaunchOptions: "solas run -- %command%",
		},
		Analysis: inspect.Analysis{
			InstallDir:    "/tmp/solas-smoke/Cyberpunk 2077",
			PrimaryExe:    "/tmp/solas-smoke/Cyberpunk 2077/bin/x64/Cyberpunk2077.exe",
			PrimaryRelExe: "bin/x64/Cyberpunk2077.exe",
			TargetDir:     "/tmp/solas-smoke/Cyberpunk 2077/bin/x64",
			Arch:          inspect.ArchX64,
			GraphicsAPIs:  []inspect.GraphicsAPI{inspect.APIDX12},
			Engine:        inspect.EngineRED,
			Upscalers:     []inspect.Upscaler{inspect.UpscalerDLSS, inspect.UpscalerFSR31},
			AntiCheat:     []inspect.AntiCheat{inspect.AntiCheatEAC},
		},
	}
}

func smokeActions() Actions {
	return Actions{
		LoadConfig: func(appID string) (config.GameConfig, bool, error) {
			cfg := config.DefaultGameConfig(appID)
			cfg.HDRMode = config.HDRWayland
			cfg.NTSync = true
			cfg.Mods.OptiScaler = true
			cfg.Mods.RenoDX = true
			return cfg, true, nil
		},
		SaveConfig:  func(config.GameConfig) error { return nil },
		ResetConfig: func(string) error { return nil },
		PlayGame:    func(string) error { return nil },
		HookCommand: func() string { return "solas run -- %command%" },
		AutoHook: func(entry GameEntry) (steam.HookResult, error) {
			return steam.HookResult{Changed: false, NewOptions: "solas run -- %command%"}, nil
		},
	}
}
