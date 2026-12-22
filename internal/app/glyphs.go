package app

import (
	"image"
	"image/color"
	"math"
)

// The Overview icons are one-colour silhouettes: the toolkit tints them by
// their alpha. Each is rendered once, because the toolkit caches by value.
var (
	glyphUser   = glyph(person(32, 1))
	glyphGroup  = glyph(minus(person(42, 0.8), person(23, 1.2)), person(23, 1))
	glyphGear   = glyph(gear())
	glyphKey    = glyph(minus(disc(21, 32, 17), disc(17, 32, 6)), bar(34, 32, 58, 32, 5), bar(48, 32, 48, 45, 4), bar(58, 32, 58, 42, 4))
	glyphTrash  = glyph(box(8, 11, 56, 19, 3), box(23, 3, 41, 14, 3), minus(box(13, 23, 51, 61, 6), union(bar(25, 32, 25, 52, 2.5), bar(39, 32, 39, 52, 2.5))))
	glyphServer = glyph(rack(5), rack(36))
	glyphBadge  = glyph(minus(box(3, 10, 61, 54, 7), union(disc(20, 26, 7), box(10, 36, 30, 47, 5), bar(37, 26, 52, 26, 3), bar(37, 39, 48, 39, 3))))
)

// glyphSize is a glyph's width and height; the shapes are in these units.
const glyphSize = 64

func union(parts ...shape) shape {
	return func(x, y float64) bool {
		for _, p := range parts {
			if p(x, y) {
				return true
			}
		}
		return false
	}
}

func minus(a, b shape) shape {
	return func(x, y float64) bool { return a(x, y) && !b(x, y) }
}

// person is a head and shoulders centred on cx, scaled by s around the feet.
// An s above 1 is used to cut a gap around the figure in front.
func person(cx, s float64) shape {
	return union(
		disc(cx, 58-38*s, 13*s),
		box(cx-21*s, 58-23*s, cx+21*s, 58+3*(s-1)*4, 13*s),
	)
}

// gear is a toothed wheel with a hole.
func gear() shape {
	parts := []shape{disc(32, 32, 21)}
	for i := range 8 {
		sin, cos := math.Sincos(float64(i) * math.Pi / 4)
		parts = append(parts, bar(32+18*cos, 32+18*sin, 32+26*cos, 32+26*sin, 5))
	}
	return minus(union(parts...), disc(32, 32, 9))
}

// rack is one server unit with its top at y.
func rack(y float64) shape {
	return minus(box(5, y, 59, y+23, 5), union(disc(16, y+11.5, 4), bar(34, y+11.5, 48, y+11.5, 2.5)))
}

// glyph renders the parts, antialiased.
func glyph(parts ...shape) image.Image {
	in := union(parts...)
	const n = 4 // samples per pixel and axis
	img := image.NewNRGBA(image.Rect(0, 0, glyphSize, glyphSize))
	for py := range glyphSize {
		for px := range glyphSize {
			hits := 0
			for s := range n * n {
				if in(float64(px)+(float64(s%n)+0.5)/n, float64(py)+(float64(s/n)+0.5)/n) {
					hits++
				}
			}
			img.SetNRGBA(px, py, color.NRGBA{0xff, 0xff, 0xff, uint8(hits * 255 / (n * n))})
		}
	}
	return img
}
