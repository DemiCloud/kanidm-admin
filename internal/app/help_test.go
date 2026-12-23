package app

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/DemiCloud/DemiGlass/ui"
	"github.com/DemiCloud/kanidm-admin/internal/config"
	"github.com/DemiCloud/kanidm-admin/internal/kanidm"
)

func TestHelp(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/status":
			w.Write([]byte(`true`))
		case "/v1/self":
			w.Write([]byte(`{"youare":{"attrs":{"uuid":["u0"],"spn":["admin@idm.example.com"]}}}`))
		case "/v1/oauth2":
			w.Write([]byte(`[{"attrs":{"uuid":["c1"],"name":["wiki"],"class":["oauth2_resource_server_basic"]}}]`))
		default:
			w.Write([]byte("[]"))
		}
	}))
	defer srv.Close()

	cfg := &config.Config{Dir: t.TempDir(), StateDir: t.TempDir(), Clusters: []config.Cluster{{Name: "test", URL: srv.URL}}}
	root := New(func(cl config.Cluster) (*kanidm.Client, error) {
		return kanidm.New(kanidm.Options{BaseURL: cl.URL, Token: "t", Insecure: true})
	}, cfg)
	cfgWin := ui.Config{Root: root}
	root.Window(&cfgWin)
	s := ui.NewSim(cfgWin, 1000, 700)
	root.Start(s.App())
	s.Frame()

	click := func(text string) {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); !s.Has(text); s.Frame() {
			if time.Now().After(end) {
				t.Fatalf("never saw %s:\n%s", text, s.Dump())
			}
			time.Sleep(10 * time.Millisecond)
		}
		if err := s.ClickText(text); err != nil {
			t.Fatal(err)
		}
	}
	for _, text := range []string{"Clients", "wiki", "Edit", "Open"} {
		click(text)
	}
	s.Frame()

	const tip = "a stolen code"
	if s.Has(tip) {
		t.Fatal("help shown before hovering")
	}
	if err := s.Hover("Require PKCE"); err != nil {
		t.Fatal(err)
	}
	s.Advance(time.Second)
	s.Frame()
	if !s.Has(tip) {
		t.Fatalf("no help on hover:\n%s", s.Dump())
	}

	click("Close")
	s.Frame()
	click("Help")
	click("Software bill of materials")
	s.Frame()
	if !s.Has("Kanidm Admin") {
		t.Fatalf("no bill of materials:\n%s", s.Dump())
	}
}
