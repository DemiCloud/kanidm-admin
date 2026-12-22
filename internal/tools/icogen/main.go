// Command icogen writes the app icon as a PNG, which `make icon` turns into a
// Windows .ico with DemiGlass's mkico.
//
// Usage: go run ./internal/tools/icogen OUT.png
package main

import (
	"bytes"
	"fmt"
	"image/png"
	"os"

	"github.com/DemiCloud/kanidm-admin/internal/app"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: icogen OUT.png")
		os.Exit(2)
	}
	if err := run(os.Args[1]); err != nil {
		fmt.Fprintln(os.Stderr, "icogen:", err)
		os.Exit(1)
	}
}

func run(out string) error {
	var b bytes.Buffer
	if err := png.Encode(&b, app.Icon()); err != nil {
		return err
	}
	return os.WriteFile(out, b.Bytes(), 0o644)
}
