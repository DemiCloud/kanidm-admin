package config

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// TestFind pins the file paths, which existing installs depend on.
func TestFind(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("XDG paths")
	}
	cfg, state := t.TempDir(), t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfg)
	t.Setenv("XDG_STATE_HOME", state)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		t.Fatal(err)
	}
	beside := filepath.Join(filepath.Dir(exe), FileName)
	installed := filepath.Join(state, "kanidm-admin")
	tests := []struct {
		name     string
		file     string // the --config flag
		beside   bool   // a config file sits next to the executable
		path     string
		state    string
		portable bool
	}{
		{name: "installed", path: filepath.Join(cfg, "kanidm-admin", FileName), state: installed},
		{name: "portable", beside: true, path: beside, state: filepath.Join(filepath.Dir(exe), "state"), portable: true},
		{name: "named file", file: "x.toml", beside: true, path: "x.toml", state: installed},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if tc.beside {
				if err := os.WriteFile(beside, nil, 0o600); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { os.Remove(beside) })
			}
			path, dirs, err := Find(tc.file)
			if err != nil {
				t.Fatal(err)
			}
			if path != tc.path || dirs.State != tc.state || dirs.Portable != tc.portable {
				t.Errorf("Find(%q) = %q, state %q, portable %v; want %q, %q, %v",
					tc.file, path, dirs.State, dirs.Portable, tc.path, tc.state, tc.portable)
			}
		})
	}
}
