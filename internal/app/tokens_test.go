package app

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestTokenCache(t *testing.T) {
	tests := []struct {
		name string
		puts [][2]string
		get  string
		want string
	}{
		{"empty", nil, "a", ""},
		{"stored", [][2]string{{"a", "t1"}}, "a", "t1"},
		{"per cluster", [][2]string{{"a", "t1"}, {"b", "t2"}}, "b", "t2"},
		{"removed", [][2]string{{"a", "t1"}, {"a", ""}}, "a", ""},
		{"replaced", [][2]string{{"a", "t1"}, {"a", "t3"}}, "a", "t3"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tc2 := tokenCache{path: filepath.Join(t.TempDir(), "sub", "tokens")}
			for _, p := range tc.puts {
				if err := tc2.Put(p[0], p[1]); err != nil {
					t.Fatal(err)
				}
			}
			if got := tc2.Get(tc.get); got != tc.want {
				t.Fatalf("Get = %q, want %q", got, tc.want)
			}
			if runtime.GOOS != "windows" && len(tc.puts) > 0 {
				fi, err := os.Stat(tc2.path)
				if err != nil {
					t.Fatal(err)
				}
				if fi.Mode().Perm() != 0o600 {
					t.Fatalf("mode %v, want 0600", fi.Mode().Perm())
				}
			}
		})
	}
}
