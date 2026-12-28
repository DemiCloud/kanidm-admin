package app

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/DemiCloud/DemiBase/secret"
	"github.com/DemiCloud/kanidm-admin/internal/config"
)

// fakeKeyring replaces the keyring with one store, or with err.
func fakeKeyring(t *testing.T, err error) *memStore {
	t.Helper()
	real := openKeyring
	t.Cleanup(func() { openKeyring = real })
	s := &memStore{m: map[string][]byte{}}
	openKeyring = func(string) (secretStore, error) {
		if err != nil {
			return nil, err
		}
		return s, nil
	}
	return s
}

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
	for name, keyring := range map[string]error{"keyring": nil, "no keyring": secret.ErrUnavailable} {
		for _, tc := range tests {
			t.Run(name+"/"+tc.name, func(t *testing.T) {
				fakeKeyring(t, keyring)
				c := newTokenCache(t.TempDir(), nil)
				for _, p := range tc.puts {
					if err := c.Put(p[0], p[1]); err != nil {
						t.Fatal(err)
					}
				}
				if got := c.Get(tc.get); got != tc.want {
					t.Fatalf("Get = %q, want %q", got, tc.want)
				}
			})
		}
	}
}

// TestPlainTokensRemoved checks that the file of earlier versions goes, whether
// or not sessions are still kept.
func TestPlainTokensRemoved(t *testing.T) {
	for name, cache := range map[string]bool{"kept": true, "not kept": false} {
		t.Run(name, func(t *testing.T) {
			fakeKeyring(t, nil)
			dir := t.TempDir()
			old := filepath.Join(dir, plainFile)
			if err := os.WriteFile(old, []byte(`{"a":"t"}`), 0o600); err != nil {
				t.Fatal(err)
			}
			r := &Root{cfg: &config.Config{StateDir: dir, Cache: cache}}
			r.openCache()
			if _, err := os.Stat(old); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("%s still there: %v", plainFile, err)
			}
			if (r.cache != nil) != cache {
				t.Fatalf("cache %v, want %v", r.cache != nil, cache)
			}
		})
	}
}
