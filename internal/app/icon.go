package app

import (
	"image"
	"image/color"
	"math"
)

// The app icon, an ID card with a key, is drawn here so that there is no
// artwork file or third-party licence to carry.

// iconSize is the icon's width and height; the shapes are in these units.
const iconSize = 256

// shape reports whether a point is inside it.
type shape func(x, y float64) bool

// box is a rectangle with rounded corners.
func box(x0, y0, x1, y1, r float64) shape {
	return func(x, y float64) bool {
		dx := max(x0+r-x, 0, x-(x1-r))
		dy := max(y0+r-y, 0, y-(y1-r))
		return x >= x0 && x <= x1 && y >= y0 && y <= y1 && dx*dx+dy*dy <= r*r
	}
}

func disc(cx, cy, r float64) shape {
	return func(x, y float64) bool { return math.Hypot(x-cx, y-cy) <= r }
}

// bar is a line with round ends, w from the middle to each side.
func bar(x0, y0, x1, y1, w float64) shape {
	return func(x, y float64) bool {
		dx, dy := x1-x0, y1-y0
		t := min(max(((x-x0)*dx+(y-y0)*dy)/(dx*dx+dy*dy), 0), 1)
		return math.Hypot(x-x0-t*dx, y-y0-t*dy) <= w
	}
}

// key is the key's outline, grown by g on every side.
func key(g float64) shape {
	ring, hole := disc(166, 166, 42+g), disc(160, 160, 15-g)
	parts := []shape{
		bar(188, 188, 236, 236, 13+g),
		bar(212, 212, 232, 192, 9+g),
		bar(232, 232, 248, 216, 9+g),
	}
	return func(x, y float64) bool {
		if ring(x, y) {
			return !hole(x, y)
		}
		for _, p := range parts {
			if p(x, y) {
				return true
			}
		}
		return false
	}
}

// Icon renders the app icon, antialiased.
func Icon() image.Image {
	var (
		card  = color.NRGBA{0x2b, 0x5f, 0xa8, 0xff}
		paper = color.NRGBA{0xee, 0xf2, 0xf7, 0xff}
		ink   = color.NRGBA{0x2b, 0x5f, 0xa8, 0xff}
		edge  = color.NRGBA{0x14, 0x1c, 0x2b, 0xff}
		gold  = color.NRGBA{0xf2, 0xb1, 0x34, 0xff}
	)
	head, body := disc(70, 110, 22), box(38, 138, 102, 176, 24)
	layers := []struct {
		in shape
		c  color.NRGBA
	}{
		{box(8, 34, 224, 202, 22), card},
		{box(20, 68, 212, 190, 12), paper},
		{head, ink},
		{body, ink},
		{bar(122, 98, 190, 98, 8), ink},
		{bar(122, 126, 168, 126, 8), ink},
		{key(9), edge},
		{key(0), gold},
	}
	const n = 4 // samples per pixel and axis
	img := image.NewNRGBA(image.Rect(0, 0, iconSize, iconSize))
	for py := range iconSize {
		for px := range iconSize {
			var r, g, b, hits int
			for s := range n * n {
				x := float64(px) + (float64(s%n)+0.5)/n
				y := float64(py) + (float64(s/n)+0.5)/n
				for i := len(layers) - 1; i >= 0; i-- {
					if l := layers[i]; l.in(x, y) {
						r, g, b, hits = r+int(l.c.R), g+int(l.c.G), b+int(l.c.B), hits+1
						break
					}
				}
			}
			if hits > 0 {
				img.SetNRGBA(px, py, color.NRGBA{uint8(r / hits), uint8(g / hits), uint8(b / hits), uint8(hits * 255 / (n * n))})
			}
		}
	}
	return img
}
