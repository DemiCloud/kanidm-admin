package app

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/DemiCloud/kanidm-admin/internal/kanidm"
)

// TestExportReplacesFile: an export over an existing file replaces it whole,
// readable by the owner only, and never writes into the old one.
func TestExportReplacesFile(t *testing.T) {
	tests := []struct {
		name  string
		write func(r *Root, path string)
		want  string
	}{
		{"log", func(r *Root, path string) { newLogView(r).write(path) }, "[]"},
		{"graph and API description", func(r *Root, path string) {
			r.writeFile("test", "Export", path, func(context.Context, *kanidm.Client, string) ([]byte, error) {
				return []byte("new"), nil
			})
		}, "new"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root, s := logRoot(t, "", logServer)
			dir := t.TempDir()
			path, link := filepath.Join(dir, "out"), filepath.Join(dir, "old")
			if err := os.WriteFile(path, []byte("old"), 0o644); err != nil {
				t.Fatal(err)
			}
			// A second name for the old file shows whether it was written into.
			if err := os.Link(path, link); err != nil {
				t.Fatal(err)
			}
			tt.write(root, path)
			waitFor(t, s, func() bool { return s.Has("Saved out") })
			for file, want := range map[string]string{path: tt.want, link: "old"} {
				if got, err := os.ReadFile(file); err != nil || string(got) != want {
					t.Errorf("%s holds %q, %v; want %q", filepath.Base(file), got, err, want)
				}
			}
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if mode := info.Mode().Perm(); runtime.GOOS != "windows" && mode != 0o600 {
				t.Errorf("mode %o", mode)
			}
			if left, _ := os.ReadDir(dir); len(left) != 2 {
				t.Errorf("%d files left, want 2", len(left))
			}
		})
	}
}
