package app

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/DemiCloud/DemiGlass/ui"
	"github.com/DemiCloud/kanidm-admin/internal/config"
	"github.com/DemiCloud/kanidm-admin/internal/kanidm"
)

// A list offers, on a right-click, what can be done with the row.
func TestManagerMenu(t *testing.T) {
	do := func(string) {}
	for _, tt := range []struct {
		name string
		m    manager
		row  int
		want []string
	}{
		{"remove", manager{remove: do}, 0, []string{"Remove"}},
		{"named", manager{remove: do, removeName: "Revoke"}, 0, []string{"Revoke"}},
		{"edit", manager{edit: do, remove: do}, 0, []string{"Edit", "Remove"}},
		{"more", manager{remove: do, more: func(string) []ui.MenuItem {
			return []ui.MenuItem{{Label: "Generate New Password"}}
		}}, 0, []string{"Generate New Password", "Remove"}},
		{"read-only", manager{}, 0, nil},
		{"empty space", manager{remove: do}, -1, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tt.m.items = []item{{key: "a"}}
			var got []string
			for _, i := range tt.m.menu(tt.row) {
				got = append(got, i.Label)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

// An account that may not see a password still gets the rest of the tab.
func TestCredentialsTabWithHiddenPassword(t *testing.T) {
	for _, tt := range []struct {
		kind, tab, row string
	}{
		{kanidm.Person, "Credentials", "laptop"},
		{kanidm.ServiceAccount, "Credentials", "nightly"},
	} {
		t.Run(tt.kind, func(t *testing.T) {
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.URL.Path == "/status":
					w.Write([]byte("true"))
				case r.URL.Path == "/v1/self":
					w.Write([]byte(`{"youare":{"attrs":{"uuid":["u1"],"spn":["admin@idm.example.com"]}}}`))
				case strings.HasSuffix(r.URL.Path, "/_credential/_status"):
					w.WriteHeader(http.StatusInternalServerError)
					w.Write([]byte(`{"missingattribute":"displayname"}`))
				case strings.HasSuffix(r.URL.Path, "/_attr/passkeys"):
					w.Write([]byte(`["laptop"]`))
				case strings.HasSuffix(r.URL.Path, "/_attr/attested_passkeys"):
					w.Write([]byte("null"))
				case strings.HasSuffix(r.URL.Path, "/_api_token"):
					w.Write([]byte(`[{"token_id":"t1","label":"nightly","issued_at":1700000000,"purpose":"readonly"}]`))
				default:
					w.Write([]byte("[]"))
				}
			}))
			defer srv.Close()
			cfg := &config.Config{Dir: t.TempDir(), StateDir: t.TempDir(), Clusters: []config.Cluster{{Name: "test", URL: srv.URL}}}
			root := New(func(cl config.Cluster) (*kanidm.Client, error) {
				return kanidm.New(kanidm.Options{BaseURL: cl.URL, Token: "t", Insecure: true})
			}, cfg)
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
			wait("session", func() bool { _, c := root.signedIn(); return c != nil })

			root.openAccount("test", kanidm.Entry{Attrs: kanidm.Attrs{kindAttr: {tt.kind}, "uuid": {"u2"}, "name": {"backup"}}})
			wait("dialog", func() bool { _, ok := s.FindNode(ui.RoleTab, tt.tab); return ok })
			if err := s.Invoke(ui.RoleTab, tt.tab); err != nil {
				t.Fatal(err)
			}
			wait(tt.row, func() bool { return s.Has(tt.row) })
			wait("password row", func() bool { return s.Has(passwordHidden) })
			if tt.kind == kanidm.Person && !s.Has("Generate Reset Link") {
				t.Errorf("no reset link button:\n%s", s.Dump())
			}
			if s.Has("Load failed") {
				t.Errorf("reports a failure:\n%s", s.Dump())
			}
			if tt.kind == kanidm.ServiceAccount {
				if err := s.Invoke(ui.RoleButton, "Generate Password"); err != nil {
					t.Fatal(err)
				}
				wait("unsure question", func() bool {
					return strings.Contains(s.Dump(), "If it already has")
				})
			}
		})
	}
}
