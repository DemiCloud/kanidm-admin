package app

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func TestIcon(t *testing.T) {
	img := Icon()
	tests := []struct {
		name   string
		x, y   int
		opaque bool
	}{
		{"corner", 0, 0, false},
		{"card", 30, 50, true},
		{"key shaft", 200, 200, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, _, _, a := img.At(tc.x, tc.y).RGBA(); (a == 0xffff) != tc.opaque {
				t.Fatalf("alpha at %d,%d = %#x", tc.x, tc.y, a)
			}
		})
	}
	// SIM_DIR keeps a copy to look at.
	if dir := os.Getenv("SIM_DIR"); dir != "" {
		f, err := os.Create(filepath.Join(dir, "icon.png"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, img); err != nil {
			t.Fatal(err)
		}
	}
}
