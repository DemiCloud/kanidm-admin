package app

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/DemiCloud/DemiGlass/ui"
	"github.com/DemiCloud/kanidm-admin/internal/config"
	"github.com/DemiCloud/kanidm-admin/internal/kanidm"
)

// TestSignInCancel: closing the dialog ends the passkey prompt.
func TestSignInCancel(t *testing.T) {
	fakeKeyring(t, nil)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		switch body := string(b); {
		case r.URL.Path == "/status":
			w.Write([]byte("true"))
		case strings.Contains(body, `"init`):
			w.Write([]byte(`{"state":{"choose":["passkey"]}}`))
		case strings.Contains(body, `"begin"`):
			w.Write([]byte(`{"state":{"continue":[{"passkey":{}}]}}`))
		default:
			w.Write([]byte("[]"))
		}
	}))
	defer srv.Close()
	cl := config.Cluster{Name: "test", URL: srv.URL}
	cfg := &config.Config{Dir: t.TempDir(), StateDir: t.TempDir(), User: "alice", Clusters: []config.Cluster{cl}}
	root := New(func(cl config.Cluster) (*kanidm.Client, error) {
		return kanidm.New(kanidm.Options{BaseURL: cl.URL, Insecure: true})
	}, cfg)
	prompted, ended := make(chan struct{}), make(chan struct{})
	root.assert = func(ctx context.Context, _ string, _ []byte) ([]byte, error) {
		close(prompted)
		<-ctx.Done()
		close(ended)
		return nil, ctx.Err()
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
	closed := func(c chan struct{}) func() bool {
		return func() bool {
			select {
			case <-c:
				return true
			default:
				return false
			}
		}
	}
	wait("sign-in prompt", func() bool { return s.Has("Sign in with passkey") })
	if err := s.ClickText("Sign in with passkey"); err != nil {
		t.Fatal(err)
	}
	wait("passkey prompt", closed(prompted))
	if err := s.ClickText("Cancel"); err != nil {
		t.Fatal(err)
	}
	wait("cancelled context", closed(ended))
}
