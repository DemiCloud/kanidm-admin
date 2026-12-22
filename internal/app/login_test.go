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

// TestSignInPrompt: a first sign-in and an expired session ask differently.
func TestSignInPrompt(t *testing.T) {
	tests := []struct {
		name  string
		token string
		self  int
		want  string
	}{
		{"never signed in", "", http.StatusOK, "Sign in"},
		{"expired", "old", http.StatusUnauthorized, "Session expired"},
		{"check failed", "old", http.StatusBadGateway, "Sign in"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/status" {
					w.Write([]byte("true"))
					return
				}
				w.WriteHeader(tt.self)
			}))
			defer srv.Close()
			cfg := &config.Config{Dir: t.TempDir(), StateDir: t.TempDir(), Clusters: []config.Cluster{{Name: "test", URL: srv.URL}}}
			root := New(func(cl config.Cluster) (*kanidm.Client, error) {
				return kanidm.New(kanidm.Options{BaseURL: cl.URL, Token: tt.token, Insecure: true})
			}, cfg)
			win := ui.Config{Root: root}
			root.Window(&win)
			s := ui.NewSim(win, 1000, 700)
			root.Start(s.App())
			for end := time.Now().Add(5 * time.Second); !s.Has("Password"); s.Frame() {
				if time.Now().After(end) {
					t.Fatalf("no sign-in dialog:\n%s", s.Dump())
				}
				time.Sleep(10 * time.Millisecond)
			}
			if !s.Has(tt.want) || s.Has("Session expired") != (tt.want == "Session expired") {
				t.Errorf("want %q:\n%s", tt.want, s.Dump())
			}
		})
	}
}
