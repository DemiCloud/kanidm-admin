package app

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"path/filepath"
	"strings"

	"github.com/DemiCloud/kanidm-admin/internal/kanidm"
	"golang.org/x/image/draw"
)

// maxSource and maxPixels bound what is read and decoded to be resized.
const (
	maxSource = 20 << 20
	maxPixels = 50_000_000
)

// uploaded is the notice of an upload; size is set if the image was resized.
func uploaded(size string) string {
	if size == "" {
		return "Image uploaded"
	}
	return "Image resized to " + size + " and uploaded"
}

// fitImage returns an image the server takes: as given if it is within the
// limits, else scaled down, as JPEG if it was one and as PNG otherwise. size
// is the new one, empty if nothing changed. SVG and animated GIF are never
// resized, and the error says why. What else cannot be decoded is returned as
// given, for the server to judge.
func fitImage(name string, data []byte) (file string, out []byte, size string, err error) {
	if len(data) > maxSource {
		return "", nil, "", fmt.Errorf("the image is over %d MiB", maxSource>>20)
	}
	if strings.EqualFold(filepath.Ext(name), ".svg") && len(data) > kanidm.MaxImage {
		return "", nil, "", fmt.Errorf("the SVG is over %d KiB, and SVG images cannot be resized", kanidm.MaxImage>>10)
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || (len(data) <= kanidm.MaxImage && cfg.Width <= maxImageSide && cfg.Height <= maxImageSide) {
		return name, data, "", nil
	}
	if int64(cfg.Width)*int64(cfg.Height) > maxPixels {
		return "", nil, "", errors.New("the image is too large to resize")
	}
	if format == "gif" {
		if g, err := gif.DecodeAll(bytes.NewReader(data)); err == nil && len(g.Image) > 1 {
			return "", nil, "", fmt.Errorf("the animated GIF is over %d KiB or %d x %d, and resizing would lose the animation",
				kanidm.MaxImage>>10, maxImageSide, maxImageSide)
		}
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return "", nil, "", err
	}
	ext := ".png"
	if format == "jpeg" {
		ext = ".jpg"
	}
	long := max(cfg.Width, cfg.Height)
	// Too many bytes at a size that is allowed: try smaller ones.
	for side := min(long, maxImageSide); side >= 16; side = side * 3 / 4 {
		w, h := max(cfg.Width*side/long, 1), max(cfg.Height*side/long, 1)
		dst := image.NewNRGBA(image.Rect(0, 0, w, h))
		draw.CatmullRom.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Src, nil)
		var b bytes.Buffer
		if ext == ".jpg" {
			err = jpeg.Encode(&b, dst, &jpeg.Options{Quality: 90})
		} else {
			err = png.Encode(&b, dst)
		}
		if err != nil {
			return "", nil, "", err
		}
		if b.Len() <= kanidm.MaxImage {
			name = strings.TrimSuffix(name, filepath.Ext(name)) + ext
			return name, b.Bytes(), fmt.Sprintf("%d x %d", w, h), nil
		}
	}
	return "", nil, "", errors.New("the image cannot be made small enough")
}
