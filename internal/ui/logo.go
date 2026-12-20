package ui

import (
	"bytes"
	"errors"
	"image"
	"image/draw"
	_ "image/jpeg"
	_ "image/png"
	"io"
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

	maxCachedLogos    = 32
	maxCachedHeroes   = 16
	maxCachedCapsules = 256

	capsuleThumbTargetW = 68
	capsuleThumbTargetH = 100

	maxArtworkBytes = 16 << 20
)

type decodedRGBA struct {
	pix      []byte
	rawBytes []byte
	width    int
	height   int
	stride   int
	dispW    int32
	dispH    int32
	ok       bool
}

type cachedLogo struct {
	texture *gdk.Texture
	dispW   int32
	dispH   int32
	failed  bool
}

type cachedTexture struct {
	texture *gdk.Texture
	failed  bool
}

// fifoCache is a bounded FIFO cache for decoded textures (caching both hits and misses).
type fifoCache[V comparable] struct {
	maxEntries int
	entries    map[string]V
	order      []string
	onEvict    func(V)
}

func newFIFOCache[V comparable](maxEntries int, onEvict func(V)) *fifoCache[V] {
	return &fifoCache[V]{
		maxEntries: maxEntries,
		entries:    make(map[string]V),
		onEvict:    onEvict,
	}
}

func (c *fifoCache[V]) get(path string) (V, bool) {
	if c == nil {
		var zero V
		return zero, false
	}
	v, ok := c.entries[path]
	return v, ok
}

func (c *fifoCache[V]) put(path string, val V) {
	if c == nil || path == "" {
		return
	}
	if prev, exists := c.entries[path]; exists {
		if prev != val && c.onEvict != nil {
			c.onEvict(prev)
		}
		c.entries[path] = val
		return
	}
	if c.maxEntries > 0 && len(c.order) >= c.maxEntries {
		evict := c.order[0]
		c.order = c.order[1:]
		if old, ok := c.entries[evict]; ok {
			if c.onEvict != nil {
				c.onEvict(old)
			}
			delete(c.entries, evict)
		}
	}
	c.entries[path] = val
	c.order = append(c.order, path)
}

func newLogoCache(maxEntries int) *fifoCache[cachedLogo] {
	return newFIFOCache(maxEntries, func(v cachedLogo) {
		if v.texture != nil {
			v.texture.Unref()
		}
	})
}

func newTextureCache(maxEntries int) *fifoCache[cachedTexture] {
	return newFIFOCache(maxEntries, func(v cachedTexture) {
		if v.texture != nil {
			v.texture.Unref()
		}
	})
}

func buildTexture(d decodedRGBA) *gdk.Texture {
	if d.ok && d.width > 0 && d.height > 0 && len(d.pix) > 0 {
		gbytes := glib.NewBytes(d.pix, uint(len(d.pix)))
		if gbytes == nil {
			return nil
		}
		tex := gdk.NewMemoryTexture(
			int32(d.width),
			int32(d.height),
			gdk.MemoryR8g8b8a8PremultipliedValue,
			gbytes,
			uint(d.stride),
		)
		gbytes.Unref()
		if tex == nil {
			return nil
		}
		return &tex.Texture
	}
	if len(d.rawBytes) > 0 {
		gbytes := glib.NewBytes(d.rawBytes, uint(len(d.rawBytes)))
		if gbytes == nil {
			return nil
		}
		tex, err := gdk.NewTextureFromBytes(gbytes)
		gbytes.Unref()
		if err != nil {
			if gerr, ok := errors.AsType[*glib.Error](err); ok && gerr != nil {
				gerr.Free()
			}
			if tex != nil {
				tex.Unref()
			}
			return nil
		}
		return tex
	}
	return nil
}

func readArtworkBytes(path string) []byte {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()

	data, err := io.ReadAll(io.LimitReader(f, maxArtworkBytes+1))
	if err != nil || len(data) == 0 || len(data) > maxArtworkBytes {
		return nil
	}
	return data
}

func toRGBA(img image.Image) *image.RGBA {
	srcBounds := img.Bounds()
	if existing, ok := img.(*image.RGBA); ok && srcBounds.Min == (image.Point{}) {
		return existing
	}
	rgba := image.NewRGBA(image.Rect(0, 0, srcBounds.Dx(), srcBounds.Dy()))
	draw.Draw(rgba, rgba.Bounds(), img, srcBounds.Min, draw.Src)
	return rgba
}

// decodeTrimmedLogo decodes and alpha-trims a Steam logo image off the GTK main thread.
func decodeTrimmedLogo(path string) decodedRGBA {
	data := readArtworkBytes(path)
	if len(data) == 0 {
		return decodedRGBA{}
	}

	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return decodedRGBA{rawBytes: data}
	}

	srcBounds := img.Bounds()
	srcW, srcH := srcBounds.Dx(), srcBounds.Dy()
	if srcW <= 0 || srcH <= 0 {
		return decodedRGBA{}
	}

	rgba := toRGBA(img)

	minX, minY := srcW, srcH
	maxX, maxY := -1, -1
	for y := range srcH {
		rowOff := y * rgba.Stride
		for x := range srcW {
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
	dispW, dispH := fitLogoSize(w, h)
	return decodedRGBA{
		pix:    out.Pix,
		width:  w,
		height: h,
		stride: out.Stride,
		dispW:  dispW,
		dispH:  dispH,
		ok:     true,
	}
}

// decodeImageRGBA decodes an image file into premultiplied RGBA bytes off the GTK main thread.
func decodeImageRGBA(path string) decodedRGBA {
	data := readArtworkBytes(path)
	if len(data) == 0 {
		return decodedRGBA{}
	}

	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return decodedRGBA{rawBytes: data}
	}
	bounds := img.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	if w <= 0 || h <= 0 {
		return decodedRGBA{}
	}
	rgba := toRGBA(img)
	return decodedRGBA{
		pix:    rgba.Pix,
		width:  w,
		height: h,
		stride: rgba.Stride,
		ok:     true,
	}
}

// decodeScaledCapsule decodes and downscales a capsule image off the GTK main thread
// to cover targetW x targetH at 2x HiDPI resolution using box-area averaging.
func decodeScaledCapsule(path string, targetW, targetH int) decodedRGBA {
	data := readArtworkBytes(path)
	if len(data) == 0 {
		return decodedRGBA{}
	}

	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return decodedRGBA{rawBytes: data}
	}
	bounds := img.Bounds()
	srcW, srcH := bounds.Dx(), bounds.Dy()
	if srcW <= 0 || srcH <= 0 {
		return decodedRGBA{}
	}

	rgba := toRGBA(img)
	scale := max(float64(targetW)/float64(srcW), float64(targetH)/float64(srcH))
	if scale >= 1.0 {
		return decodedRGBA{
			pix:    rgba.Pix,
			width:  srcW,
			height: srcH,
			stride: rgba.Stride,
			ok:     true,
		}
	}

	dstW := max(1, int(math.Round(float64(srcW)*scale)))
	dstH := max(1, int(math.Round(float64(srcH)*scale)))
	dst := image.NewRGBA(image.Rect(0, 0, dstW, dstH))

	for y := range dstH {
		sy0 := y * srcH / dstH
		sy1 := min(max(sy0+1, (y+1)*srcH/dstH), srcH)
		dstRow := y * dst.Stride
		for x := range dstW {
			sx0 := x * srcW / dstW
			sx1 := min(max(sx0+1, (x+1)*srcW/dstW), srcW)
			var rSum, gSum, bSum, aSum, count uint32
			for sy := sy0; sy < sy1; sy++ {
				rowOff := sy * rgba.Stride
				for sx := sx0; sx < sx1; sx++ {
					p := rowOff + sx*4
					rSum += uint32(rgba.Pix[p])
					gSum += uint32(rgba.Pix[p+1])
					bSum += uint32(rgba.Pix[p+2])
					aSum += uint32(rgba.Pix[p+3])
					count++
				}
			}
			dp := dstRow + x*4
			dst.Pix[dp] = uint8(rSum / count)
			dst.Pix[dp+1] = uint8(gSum / count)
			dst.Pix[dp+2] = uint8(bSum / count)
			dst.Pix[dp+3] = uint8(aSum / count)
		}
	}

	return decodedRGBA{
		pix:    dst.Pix,
		width:  dstW,
		height: dstH,
		stride: dst.Stride,
		ok:     true,
	}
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
