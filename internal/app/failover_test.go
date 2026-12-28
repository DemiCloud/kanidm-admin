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

// signedInServer accepts every saved session, refuses every sign-in attempt
// and records the tokens it was sent.
func signedInServer(t *testing.T) (*httptest.Server, func() string) {
	var mu sync.Mutex
	var seen []string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if a := r.Header.Get("Authorization"); a != "" {
			mu.Lock()
			seen = append(seen, strings.TrimPrefix(a, "Bearer "))
			mu.Unlock()
		}
		switch r.URL.Path {
		case "/status":
			w.Write([]byte("true"))
		case "/v1/self":
			w.Write([]byte(`{"youare":{"attrs":{"uuid":["u1"],"spn":["alice@idm.example.com"]}}}`))
		case "/v1/auth":
			w.WriteHeader(http.StatusUnauthorized)
		default:
			w.Write([]byte("[]"))
		}
	}))
	t.Cleanup(srv.Close)
	return srv, func() string {
		mu.Lock()
		defer mu.Unlock()
		return strings.Join(seen, " ")
	}
}

// failoverRoot is a root over clusters, each with a saved session named after it.
func failoverRoot(t *testing.T, clusters ...config.Cluster) (*Root, *ui.Sim, func(string, func() bool)) {
	fakeKeyring(t, nil)
	cfg := &config.Config{Dir: t.TempDir(), StateDir: t.TempDir(), Cache: true, Clusters: clusters}
	root := New(func(cl config.Cluster) (*kanidm.Client, error) {
		return kanidm.New(kanidm.Options{BaseURL: cl.URL, Insecure: true})
	}, cfg)
	root.openCache()
	for _, cl := range clusters {
		if err := root.cache.Put(cl.URL, "token-"+cl.Name); err != nil {
			t.Fatal(err)
		}
	}
	win := ui.Config{Root: root}
	root.Window(&win)
	s := ui.NewSim(win, 1000, 700)
	root.Start(s.App())
	return root, s, func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); !ok(); s.Frame() {
			if time.Now().After(end) {
				t.Fatalf("no %s:\n%s", what, s.Dump())
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
}

// TestClusterDown: an unreachable cluster shows as offline, gets nothing of
// the other one's session, and does not cost it that session.
func TestClusterDown(t *testing.T) {
	up, sent := signedInServer(t)
	down, downSent := signedInServer(t)
	down.Close()
	a, b := config.Cluster{Name: "a", URL: up.URL}, config.Cluster{Name: "b", URL: down.URL}
	root, _, wait := failoverRoot(t, a, b)
	signedIn := func(name string) func() bool {
		return func() bool { on, c := root.signedIn(); return on == name && c != nil }
	}
	root.Connect(a)
	wait("session on a", signedIn("a"))

	root.Connect(b)
	wait("failure", func() bool { _, st, _ := root.snapshot(); return st == failed })
	if _, c := root.signedIn(); c != nil {
		t.Error("signed in to a cluster that is down")
	}
	if _, _, msg := root.snapshot(); msg == "" {
		t.Error("no reason shown")
	}

	root.Connect(a)
	wait("session on a again", signedIn("a"))
	if strings.Contains(sent(), "token-b") || downSent() != "" {
		t.Errorf("tokens sent: a=%q b=%q", sent(), downSent())
	}
}

// TestFailedReauth: refused credentials leave the read-only session as it was
// and do not run the write.
func TestFailedReauth(t *testing.T) {
	srv, _ := signedInServer(t)
	cl := config.Cluster{Name: "a", URL: srv.URL}
	root, s, wait := failoverRoot(t, cl)
	root.Connect(cl)
	wait("session", func() bool { _, c := root.signedIn(); return c != nil })

	ran := false
	_, before := root.signedIn()
	root.login(true, func() { ran = true })
	s.Frame()
	// The username is filled in from the session, so typing goes to Password.
	s.Type("wrong")
	s.Key(ui.KeyReturn)
	wait("refusal", func() bool { return s.Has("401") })

	_, after := root.signedIn()
	root.mu.Lock()
	write := root.write
	root.mu.Unlock()
	if ran || write || after != before || root.cache.Get(cl.URL) != "token-a" {
		t.Errorf("ran=%v write=%v same client=%v saved=%q", ran, write, after == before, root.cache.Get(cl.URL))
	}
	if !s.Has("Password") {
		t.Error("the dialog closed")
	}
}
