package app

import (
	"bytes"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"math/rand/v2"
	"testing"

	"github.com/DemiCloud/kanidm-admin/internal/kanidm"
)

func TestFitImage(t *testing.T) {
	// Noise does not compress, so size in bytes follows size in pixels.
	noise := func(w, h int) image.Image {
		img := image.NewNRGBA(image.Rect(0, 0, w, h))
		r := rand.NewChaCha8([32]byte{})
		r.Read(img.Pix)
		return img
	}
	encode := func(format string, img image.Image) []byte {
		var b bytes.Buffer
		var err error
		switch format {
		case "png":
			err = png.Encode(&b, img)
		case "jpeg":
			err = jpeg.Encode(&b, img, nil)
		}
		if err != nil {
			t.Fatal(err)
		}
		return b.Bytes()
	}
	frame := image.NewPaletted(image.Rect(0, 0, 1100, 10), color.Palette{color.Black, color.White})
	var moving bytes.Buffer
	if err := gif.EncodeAll(&moving, &gif.GIF{Image: []*image.Paletted{frame, frame}, Delay: []int{1, 1}}); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name, from string
		data       []byte
		file       string
		resized    bool
		fails      bool
	}{
		{name: "fits", from: "a.png", data: encode("png", image.NewGray(image.Rect(0, 0, 64, 64))), file: "a.png"},
		{name: "svg", from: "a.svg", data: []byte("<svg/>"), file: "a.svg"},
		{name: "wide", from: "a.png", data: encode("png", image.NewGray(image.Rect(0, 0, 2000, 500))), file: "a.png", resized: true},
		{name: "heavy png", from: "a.webp", data: encode("png", noise(600, 600)), file: "a.png", resized: true},
		{name: "jpeg", from: "a.jpeg", data: encode("jpeg", image.NewGray(image.Rect(0, 0, 1500, 1500))), file: "a.jpg", resized: true},
		{name: "heavy svg", from: "a.SVG", data: make([]byte, kanidm.MaxImage+1), fails: true},
		{name: "animated", from: "a.gif", data: moving.Bytes(), fails: true},
		{name: "huge file", from: "a.png", data: make([]byte, maxSource+1), fails: true},
	}
	for _, tt := range tests {
		file, data, size, err := fitImage(tt.from, tt.data)
		if (err != nil) != tt.fails {
			t.Errorf("%s: %v", tt.name, err)
			continue
		}
		if tt.fails {
			continue
		}
		if file != tt.file || (size != "") != tt.resized {
			t.Errorf("%s: file %q, size %q", tt.name, file, size)
		}
		if tt.resized && (len(data) > kanidm.MaxImage || tooLarge(data)) {
			t.Errorf("%s: still over the limits (%d bytes, %s)", tt.name, len(data), size)
		}
	}
}
