package app

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"slices"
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

// TestSignOutEndsEarlierSessions: write mode is a second session, and signing
// out ends the read-only one too, even when no sign-in is saved.
func TestSignOutEndsEarlierSessions(t *testing.T) {
	var mu sync.Mutex
	var ended []string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/logout" {
			mu.Lock()
			ended = append(ended, strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
			mu.Unlock()
		}
	}))
	defer srv.Close()
	session := func(id string) string {
		claims := `{"session_id":"` + id + `","purpose":"readonly"}`
		return "h." + base64.RawURLEncoding.EncodeToString([]byte(claims)) + ".s"
	}
	read, write := session("read"), session("write")
	client, err := kanidm.New(kanidm.Options{BaseURL: srv.URL, Token: read, Insecure: true})
	if err != nil {
		t.Fatal(err)
	}
	root := New(nil, &config.Config{Clusters: []config.Cluster{{Name: "test", URL: srv.URL}}})
	win := ui.Config{Root: root}
	root.Window(&win)
	s := ui.NewSim(win, 1000, 700)
	root.app = s.App()
	root.client, root.active = client, "test"

	root.setToken(write, true)
	root.signOut()
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		mu.Lock()
		got := slices.Sorted(slices.Values(ended))
		mu.Unlock()
		if slices.Equal(got, []string{read, write}) {
			return
		}
		if time.Now().After(end) {
			t.Fatalf("ended %q, want both sessions", got)
		}
	}
}
