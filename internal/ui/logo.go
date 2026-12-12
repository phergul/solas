package ui

import (
	"image"
	"image/draw"
	_ "image/jpeg"
	_ "image/png"
	"math"
	"os"

	"codeberg.org/puregotk/puregotk/v4/gdk"
	"codeberg.org/puregotk/puregotk/v4/glib"
)

const (
	heroLogoMaxWidth   = 360
	heroLogoMaxHeight  = 84
	heroLogoAlphaMin   = 16
	heroLogoTrimPad    = 2
	heroLogoMaxUpscale = 2.0
)

type cachedLogo struct {
	texture *gdk.MemoryTexture
	dispW   int32
	dispH   int32
}

type logoCache map[string]cachedLogo

func (c logoCache) loadTrimmed(path string) (cachedLogo, bool) {
	if cached, ok := c[path]; ok {
		return cached, true
	}

	f, err := os.Open(path)
	if err != nil {
		return cachedLogo{}, false
	}
	defer f.Close()

	img, _, err := image.Decode(f)
	if err != nil {
		return cachedLogo{}, false
	}

	srcBounds := img.Bounds()
	srcW, srcH := srcBounds.Dx(), srcBounds.Dy()
	if srcW <= 0 || srcH <= 0 {
		return cachedLogo{}, false
	}

	rgba := image.NewRGBA(image.Rect(0, 0, srcW, srcH))
	draw.Draw(rgba, rgba.Bounds(), img, srcBounds.Min, draw.Src)

	minX, minY := srcW, srcH
	maxX, maxY := -1, -1
	for y := 0; y < srcH; y++ {
		rowOff := y * rgba.Stride
		for x := 0; x < srcW; x++ {
			if rgba.Pix[rowOff+x*4+3] >= heroLogoAlphaMin {
				if x < minX {
					minX = x
				}
				if x > maxX {
					maxX = x
				}
				if y < minY {
					minY = y
				}
				if y > maxY {
					maxY = y
				}
			}
		}
	}

	cropRect := rgba.Bounds()
	if maxX >= minX && maxY >= minY {
		minX = max(0, minX-heroLogoTrimPad)
		minY = max(0, minY-heroLogoTrimPad)
		maxX = min(srcW-1, maxX+heroLogoTrimPad)
		maxY = min(srcH-1, maxY+heroLogoTrimPad)
		cropRect = image.Rect(minX, minY, maxX+1, maxY+1)
	}

	out := rgba
	if cropRect != rgba.Bounds() {
		out = image.NewRGBA(image.Rect(0, 0, cropRect.Dx(), cropRect.Dy()))
		draw.Draw(out, out.Bounds(), rgba, cropRect.Min, draw.Src)
	}

	w, h := out.Bounds().Dx(), out.Bounds().Dy()
	gbytes := glib.NewBytes(out.Pix, uint(len(out.Pix)))
	if gbytes == nil {
		return cachedLogo{}, false
	}
	tex := gdk.NewMemoryTexture(
		int32(w),
		int32(h),
		gdk.MemoryR8g8b8a8PremultipliedValue,
		gbytes,
		uint(out.Stride),
	)
	gbytes.Unref()
	if tex == nil {
		return cachedLogo{}, false
	}

	dispW, dispH := fitLogoSize(w, h)
	entry := cachedLogo{
		texture: tex,
		dispW:   dispW,
		dispH:   dispH,
	}
	c[path] = entry
	return entry, true
}

func fitLogoSize(w, h int) (int32, int32) {
	if w <= 0 || h <= 0 {
		return heroLogoMaxWidth, heroLogoMaxHeight
	}
	scale := math.Min(float64(heroLogoMaxWidth)/float64(w), float64(heroLogoMaxHeight)/float64(h))
	if scale > heroLogoMaxUpscale {
		scale = heroLogoMaxUpscale
	}
	dispW := int32(math.Round(float64(w) * scale))
	dispH := int32(math.Round(float64(h) * scale))
	if dispW < 1 {
		dispW = 1
	}
	if dispH < 1 {
		dispH = 1
	}
	return dispW, dispH
}
