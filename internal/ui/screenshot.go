package ui

import (
	"fmt"
	"os"
	"path/filepath"

	"codeberg.org/puregotk/puregotk/v4/adw"
	"codeberg.org/puregotk/puregotk/v4/gdk"
	"codeberg.org/puregotk/puregotk/v4/glib"
	"codeberg.org/puregotk/puregotk/v4/graphene"
	"codeberg.org/puregotk/puregotk/v4/gtk"
)

type screenshotStep struct {
	file    string
	prepare func()
	isReady func() bool
	popover func() *gtk.Popover
}

func (a *App) startScreenshotSequence() {
	if err := os.MkdirAll(a.screenshotDir, 0o755); err != nil {
		fmt.Fprintf(os.Stderr, "solas: failed to create screenshot directory: %v\n", err)
		a.screenshotFailed = true
		a.adwApp.Quit()
		return
	}

	if settings := gtk.SettingsGetDefault(); settings != nil {
		settings.SetPropertyGtkEnableAnimations(false)
	}

	harness := newScreenshotHarness(a)
	steps := harness.steps()

	idx := 0
	waitingForPaint := false
	retries := 0

	var tick glib.SourceFunc
	tick = func(_ uintptr) bool {
		if idx >= len(steps) {
			harness.closeAllDialogs()
			a.adwApp.Quit()
			return glib.SOURCE_REMOVE
		}

		step := steps[idx]
		if !waitingForPaint {
			if a.startupLoading && retries < 10 {
				retries++
				return glib.SOURCE_CONTINUE
			}
			if step.prepare != nil {
				step.prepare()
			}
			waitingForPaint = true
			retries = 0
			return glib.SOURCE_CONTINUE
		}

		if ((a.detail != nil && a.detail.isAsyncLoading()) || (step.isReady != nil && !step.isReady())) && retries < 10 {
			retries++
			return glib.SOURCE_CONTINUE
		}

		var pop *gtk.Popover
		if step.popover != nil {
			pop = step.popover()
		}

		outPath := filepath.Join(a.screenshotDir, step.file)
		if err := snapshotWindowToPNG(a.window, pop, outPath); err != nil {
			retries++
			if retries < 10 {
				return glib.SOURCE_CONTINUE
			}
			fmt.Fprintf(os.Stderr, "solas: screenshot %s failed: %v\n", step.file, err)
			a.screenshotFailed = true
		} else {
			fmt.Fprintf(os.Stderr, "solas: saved screenshot %s\n", outPath)
		}

		idx++
		waitingForPaint = false
		return glib.SOURCE_CONTINUE
	}

	a.onScreenshotTick = tick
	glib.TimeoutAdd(200, &a.onScreenshotTick, 0)
}

func snapshotWindowToPNG(win *adw.ApplicationWindow, pop *gtk.Popover, path string) error {
	if win == nil {
		return fmt.Errorf("window is nil")
	}
	w := win.GetWidth()
	h := win.GetHeight()
	if w <= 0 || h <= 0 {
		return fmt.Errorf("window not yet sized (%dx%d)", w, h)
	}
	renderer := win.GetRenderer()
	if renderer == nil {
		return fmt.Errorf("window renderer is nil")
	}

	paintable := gtk.NewWidgetPaintable(&win.Widget)
	if paintable == nil {
		return fmt.Errorf("failed to create widget paintable")
	}
	defer paintable.Unref()

	snap := gtk.NewSnapshot()
	if snap == nil {
		return fmt.Errorf("failed to create snapshot")
	}
	paintable.Snapshot(&snap.Snapshot, float64(w), float64(h))

	if pop != nil {
		if err := compositePopover(win, pop, snap); err != nil {
			snap.Unref()
			return err
		}
	}

	node := snap.ToNode()
	snap.Unref()
	if node == nil {
		return fmt.Errorf("snapshot produced nil render node")
	}
	defer node.Unref()

	tex := renderer.RenderTexture(node, nil)
	if tex == nil {
		return fmt.Errorf("renderer returned nil texture")
	}
	defer tex.Unref()

	if !tex.SaveToPng(path) {
		return fmt.Errorf("SaveToPng returned false for %s", path)
	}
	return nil
}

func compositePopover(win *adw.ApplicationWindow, pop *gtk.Popover, snap *gtk.Snapshot) error {
	pw := pop.GetWidth()
	ph := pop.GetHeight()
	if !pop.GetVisible() || pw <= 0 || ph <= 0 {
		return fmt.Errorf("popover not yet visible/sized (%dx%d)", pw, ph)
	}
	surf := pop.GetSurface()
	if surf == nil {
		return fmt.Errorf("popover surface is nil")
	}

	var wx, wy, px, py float64
	win.GetSurfaceTransform(&wx, &wy)
	pop.GetSurfaceTransform(&px, &py)

	popup := &gdk.PopupBase{Ptr: surf.GoPointer()}
	origin := graphene.Point{
		X: float32(float64(popup.GetPositionX()) + px - wx),
		Y: float32(float64(popup.GetPositionY()) + py - wy),
	}

	popPaintable := gtk.NewWidgetPaintable(&pop.Widget)
	if popPaintable == nil {
		return fmt.Errorf("failed to create popover widget paintable")
	}
	defer popPaintable.Unref()

	snap.Save()
	snap.Translate(&origin)
	popPaintable.Snapshot(&snap.Snapshot, float64(pw), float64(ph))
	snap.Restore()
	return nil
}
