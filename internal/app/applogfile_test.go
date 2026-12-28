package app

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/DemiCloud/DemiBase/secret"
)

// getStore is a keyring file that reads back as data or err.
type getStore struct {
	memStore
	data []byte
	err  error
}

func (s *getStore) Get(string) ([]byte, bool, error) {
	return s.data, s.data != nil && s.err == nil, s.err
}

func TestLogLoadFailure(t *testing.T) {
	tests := []struct {
		name string
		data string
		err  error
		want int
	}{
		{name: "unreadable", err: fmt.Errorf("log.bin: %w", secret.ErrUnreadable), want: 1},
		{name: "bad JSON", data: "{", want: 1},
		{name: "partly decoded", data: `[{"operation":"Old","outcome":"ok"},{"status":"x"}]`, want: 1},
		{name: "other error", err: errors.New("permission denied")},
		{name: "missing"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			real := openKeyring
			t.Cleanup(func() { openKeyring = real })
			store := &getStore{memStore: memStore{m: map[string][]byte{}}, err: tt.err}
			if tt.data != "" {
				store.data = []byte(tt.data)
			}
			openKeyring = func(string) (secretStore, error) { return store, nil }
			l := &appLog{}
			l.start(t.TempDir())
			l.flush()
			got := l.newest()
			if len(got) != tt.want {
				t.Fatalf("%d events, want %d: %+v", len(got), tt.want, got)
			}
			if tt.want == 0 {
				return
			}
			e := got[0]
			if e.Level != "warn" || e.Operation != "Load log" || e.Outcome != outcomeFailed ||
				e.Error != "saved log could not be read and was discarded" {
				t.Errorf("event %+v", e)
			}
		})
	}
}

func TestLogClearDeletesFile(t *testing.T) {
	tests := []struct {
		name string
		file bool
	}{
		{"existing file", true},
		{"no file", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fakeKeyring(t, secret.ErrUnavailable)
			dir := t.TempDir()
			path := filepath.Join(dir, logFile)
			if tt.file {
				if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			l := &appLog{}
			l.start(dir)
			l.flush()
			if err := l.clear(); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("file still there: %v", err)
			}
		})
	}
}
