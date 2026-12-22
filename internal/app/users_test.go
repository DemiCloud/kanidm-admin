package app

import (
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/DemiCloud/DemiGlass/ui"
	"github.com/DemiCloud/kanidm-admin/internal/config"
	"github.com/DemiCloud/kanidm-admin/internal/kanidm"
)

func TestUsersPage(t *testing.T) {
	answers := map[string]string{
		"/status":             `true`,
		"/v1/self":            `{"youare":{"attrs":{"uuid":["u0"],"spn":["admin@idm.example.com"]}}}`,
		"/v1/person":          `[{"attrs":{"uuid":["u1"],"name":["alice"],"displayname":["Alice"],"spn":["alice@idm.example.com"]}}]`,
		"/v1/service_account": `[{"attrs":{"uuid":["u2"],"name":["backup"],"displayname":["Backup job"],"spn":["backup@idm.example.com"]}}]`,
	}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(answers[r.URL.Path]))
	}))
	defer srv.Close()

	cfg := &config.Config{Clusters: []config.Cluster{{Name: "test", URL: srv.URL}}}
	root := New(func(cl config.Cluster) (*kanidm.Client, error) {
		return kanidm.New(kanidm.Options{BaseURL: cl.URL, Token: "t", Insecure: true})
	}, cfg)
	s := ui.NewSim(ui.Config{Root: root}, 1000, 700)
	root.Start(s.App())
	s.Frame()
	if err := s.ClickText("Users"); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(5 * time.Second); !s.Has("2 of 2"); s.Frame() {
		if time.Now().After(end) {
			t.Fatalf("users never loaded:\n%s", s.Dump())
		}
		time.Sleep(10 * time.Millisecond)
	}
	for _, want := range []string{"alice", "Backup job", "Person", "Service"} {
		if !s.Has(want) {
			t.Errorf("missing %q", want)
		}
	}
	if path := os.Getenv("SIM_PNG"); path != "" {
		if err := s.PNG(path); err != nil {
			t.Fatal(err)
		}
	}
}
