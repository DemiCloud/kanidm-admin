package app

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"runtime"
	"testing"

	"github.com/DemiCloud/DemiBase/secret"
	"github.com/DemiCloud/DemiGlass/ui"
	"github.com/DemiCloud/kanidm-admin/internal/config"
	"github.com/DemiCloud/kanidm-admin/internal/kanidm"
)

// failingStore is a keyring file that cannot be written while fail is set.
type failingStore struct {
	memStore
	fail bool
}

func (s *failingStore) Set(key string, value []byte) error {
	if s.fail {
		return errors.New("disk full")
	}
	return s.memStore.Set(key, value)
}

func TestPersistence(t *testing.T) {
	via := "Encrypted via " + keyringName(runtime.GOOS)
	tests := []struct {
		name              string
		keyring           error
		noDir, cache      bool
		failLog, failSave bool
		bar, status       string
	}{
		{name: "log only", bar: "Encrypted", status: via},
		{name: "with sessions", cache: true, bar: "Encrypted", status: via},
		{name: "no keyring", keyring: secret.ErrUnavailable, cache: true, bar: "Not encrypted", status: "No keyring"},
		{name: "no state directory", noDir: true, bar: "Not encrypted", status: "No state directory"},
		{name: "log save failed", failLog: true, bar: "Not encrypted", status: "Save failed"},
		{name: "session save failed", cache: true, failSave: true, bar: "Not encrypted", status: "Save failed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			real := openKeyring
			t.Cleanup(func() { openKeyring = real })
			store := &failingStore{memStore: memStore{m: map[string][]byte{}}}
			openKeyring = func(string) (secretStore, error) { return store, tt.keyring }
			dir := t.TempDir()
			r := &Root{log: &appLog{}}
			if tt.noDir {
				dir = ""
			}
			r.log.start(dir)
			r.log.flush() // waits for the keyring
			if tt.cache {
				r.cache = newTokenCache(dir, nil)
				r.cache.persists() // waits for the keyring
			}
			check := func(bar, status string) {
				t.Helper()
				p := r.persistence()
				card, ok := p.card()
				if !ok || p.barText() != bar || card.facts[1].value != status {
					t.Fatalf("bar %q, card %+v; want %q, %q", p.barText(), card.facts, bar, status)
				}
				if yes := card.facts[0].value == "Yes"; yes != (bar == "Encrypted") {
					t.Errorf("Encrypted: %s", card.facts[0].value)
				}
			}
			if tt.failLog {
				store.fail = true
				r.log.add(logEvent{Outcome: outcomeOK})
				r.log.flush()
			}
			if tt.failSave {
				store.fail = true
				if err := r.cache.Put("a", "t"); err == nil {
					t.Fatal("saved")
				}
			}
			check(tt.bar, tt.status)
			if tt.failSave {
				if err := r.cache.Put("a", ""); err != nil {
					t.Fatal(err)
				}
				check(tt.bar, tt.status) // removing nothing saved nothing
				store.fail = false
				if err := r.cache.Put("a", "t"); err != nil {
					t.Fatal(err)
				}
				check("Encrypted", via)
			}
		})
	}
}

func TestPersistenceOpening(t *testing.T) {
	r := &Root{log: &appLog{}}
	p := r.persistence()
	if _, ok := p.card(); ok || p.barText() != "" {
		t.Errorf("shown while opening: %q", p.barText())
	}
}

// TestPersistenceShown draws the status bar and the overview, with two cards
// and with three, wide and narrow.
func TestPersistenceShown(t *testing.T) {
	tests := []struct {
		name     string
		signedIn bool
		w, h     int
	}{
		{"signed out, wide", false, 1000, 700},
		{"signed in, wide", true, 1000, 900},
		{"signed in, narrow", true, 600, 1400},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fakeKeyring(t, nil)
			token := ""
			if tt.signedIn {
				token = "t"
			}
			srv := httptest.NewTLSServer(http.HandlerFunc(logServer))
			t.Cleanup(srv.Close)
			cfg := &config.Config{Dir: t.TempDir(), StateDir: t.TempDir(), Clusters: []config.Cluster{{Name: "test", URL: srv.URL}}}
			root := New(func(cl config.Cluster) (*kanidm.Client, error) {
				return kanidm.New(kanidm.Options{BaseURL: cl.URL, Token: token, Insecure: true})
			}, cfg)
			win := ui.Config{Root: root}
			root.Window(&win)
			s := ui.NewSim(win, tt.w, tt.h)
			root.Start(s.App())
			t.Cleanup(root.Close)
			waitFor(t, s, func() bool {
				return s.Has("Encrypted") && s.Has(persistTitle) && s.Has("Encrypted via "+keyringName(runtime.GOOS)) &&
					s.Has("Signed in") == tt.signedIn
			})
		})
	}
}
