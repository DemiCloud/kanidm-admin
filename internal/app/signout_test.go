package app

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DemiCloud/DemiGlass/ui"
	"github.com/DemiCloud/kanidm-admin/internal/config"
	"github.com/DemiCloud/kanidm-admin/internal/kanidm"
)

// TestSignOut: the server is told, the saved token goes, and reconnecting
// asks for a sign-in.
func TestSignOut(t *testing.T) {
	fakeKeyring(t, nil)
	var mu sync.Mutex
	var ended []string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/status":
			w.Write([]byte("true"))
		case "/v1/self":
			w.Write([]byte(`{"youare":{"attrs":{"uuid":["u1"],"spn":["alice@idm.example.com"]}}}`))
		case "/v1/logout":
			mu.Lock()
			ended = append(ended, r.Header.Get("Authorization"))
			mu.Unlock()
		default:
			w.Write([]byte("[]"))
		}
	}))
	defer srv.Close()
	cl := config.Cluster{Name: "test", URL: srv.URL}
	cfg := &config.Config{Dir: t.TempDir(), StateDir: t.TempDir(), Cache: true, Clusters: []config.Cluster{cl}}
	root := New(func(cl config.Cluster) (*kanidm.Client, error) {
		return kanidm.New(kanidm.Options{BaseURL: cl.URL, Insecure: true})
	}, cfg)
	root.openCache()
	if err := root.cache.Put(cl.URL, "saved"); err != nil {
		t.Fatal(err)
	}
	win := ui.Config{Root: root}
	root.Window(&win)
	s := ui.NewSim(win, 1000, 700)
	root.Start(s.App())
	wait := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); !ok(); s.Frame() {
			if time.Now().After(end) {
				t.Fatalf("no %s:\n%s", what, s.Dump())
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	signedIn := func() bool { _, c := root.signedIn(); return c != nil }
	wait("session", signedIn)

	root.signOut()
	wait("logout", func() bool { mu.Lock(); defer mu.Unlock(); return len(ended) > 0 })
	if got := strings.Join(ended, ","); got != "Bearer saved" {
		t.Errorf("ended %q", got)
	}
	if signedIn() || root.cache.Get(cl.URL) != "" {
		t.Error("still signed in after signing out")
	}
	root.Disconnect()
	root.Connect(cl)
	wait("sign-in prompt", func() bool { return s.Has("Password") })
}
