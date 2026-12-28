package app

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DemiCloud/DemiGlass/ui"
	"github.com/DemiCloud/kanidm-admin/internal/config"
	"github.com/DemiCloud/kanidm-admin/internal/kanidm"
)

// TestSessions: a service account's sessions are listed newest first, the app's own is
// marked, and only revoking that one asks for a new sign-in.
func TestSessions(t *testing.T) {
	token := "h." + base64.RawURLEncoding.EncodeToString([]byte(`{"session_id":"mine","purpose":"readonly"}`)) + ".s"
	tests := []struct {
		name, row string // a cell of the row to revoke
		id        string
		own       bool
		left      bool // the cluster is left before the server refuses
	}{
		{"another", "Read/Write", "other", false, false},
		{"own", "This session", "mine", true, false},
		{"refused after leaving", "Read/Write", "other", false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var mu sync.Mutex
			var deleted string
			release := make(chan struct{})
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				switch {
				case r.Method == http.MethodDelete:
					deleted = r.URL.Path
					if tt.left {
						mu.Unlock()
						<-release
						mu.Lock()
						w.WriteHeader(http.StatusBadRequest)
					}
				case r.URL.Path == "/status":
					w.Write([]byte("true"))
				case deleted != "" && tt.own:
					w.WriteHeader(http.StatusUnauthorized)
				case r.URL.Path == "/v1/self":
					w.Write([]byte(`{"youare":{"attrs":{"uuid":["u1"],"spn":["alice@idm.example.com"]}}}`))
				case r.URL.Path == "/v1/account/u1/_user_auth_token":
					w.Write([]byte(`[{"session_id":"mine","state":"neverexpires","issued_at":1600000000,"purpose":"readonly"},` +
						`{"session_id":"other","state":{"expiresat":1800000000},"issued_at":1700000000,"purpose":"readwrite"}]`))
				default:
					w.Write([]byte("[]"))
				}
			}))
			defer srv.Close()
			cfg := &config.Config{Dir: t.TempDir(), StateDir: t.TempDir(), Clusters: []config.Cluster{{Name: "test", URL: srv.URL}}}
			root := New(func(cl config.Cluster) (*kanidm.Client, error) {
				return kanidm.New(kanidm.Options{BaseURL: cl.URL, Token: token, Insecure: true})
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
			has := func(text string) { t.Helper(); wait(text, func() bool { return s.Has(text) }) }
			// clickLast clicks the last such text, which is in the top dialog.
			clickLast := func(text string) {
				t.Helper()
				has(text)
				all := regexp.MustCompile(`"`+text+`"@(\d+),(\d+)`).FindAllStringSubmatch(s.Dump(), -1)
				if all == nil {
					t.Fatalf("no %q:\n%s", text, s.Dump())
				}
				x, _ := strconv.Atoi(all[len(all)-1][1])
				y, _ := strconv.Atoi(all[len(all)-1][2])
				s.Click(int32(x)+4, int32(y)+4)
				s.Frame()
			}
			wait("session", func() bool { _, c := root.signedIn(); return c != nil })

			root.openAccount("test", kanidm.Entry{Attrs: kanidm.Attrs{kindAttr: {kanidm.ServiceAccount}, "uuid": {"u1"}, "name": {"alice"}}})
			wait("Sessions tab", func() bool { _, ok := s.FindNode(ui.RoleTab, sessionsTitle); return ok })
			if err := s.Invoke(ui.RoleTab, sessionsTitle); err != nil {
				t.Fatal(err)
			}
			has("This session")
			if dump := s.Dump(); strings.Index(dump, `"Read/Write"`) > strings.Index(dump, `"Read"`) {
				t.Errorf("not newest first:\n%s", dump)
			}
			if path := os.Getenv("SIM_PNG"); path != "" {
				if err := s.PNG(path); err != nil {
					t.Fatal(err)
				}
			}
			clickLast(tt.row)
			s.Key(ui.KeyDelete)
			has("Revoke this session")
			if got := s.Has("sign this app out"); got != tt.own {
				t.Errorf("warns of signing out: %v, want %v\n%s", got, tt.own, s.Dump())
			}
			clickLast("Revoke") // the confirmation's
			wait("delete", func() bool { mu.Lock(); defer mu.Unlock(); return deleted != "" })
			mu.Lock()
			if want := "/v1/account/u1/_user_auth_token/" + tt.id; deleted != want {
				t.Errorf("deleted %q, want %q", deleted, want)
			}
			mu.Unlock()
			if tt.left {
				root.Disconnect()
				close(release)
				has("Revoke session failed on test")
				return
			}
			if tt.own {
				has("Session expired")
				return
			}
			has("Revoke session: done")
			if s.Has("Session expired") {
				t.Error("asked to sign in again")
			}
		})
	}
}

// Only service accounts have the tab: nobody else sees a person's sessions.
func TestSessionsTabForServiceAccounts(t *testing.T) {
	root := New(nil, &config.Config{})
	s := ui.NewSim(ui.Config{Root: formRoot{&formView{}}}, 1000, 700)
	root.app, root.users = s.App(), &listPage{}
	root.newAccountDialog("test", kanidm.Entry{Attrs: kanidm.Attrs{kindAttr: {kanidm.ServiceAccount}, "uuid": {"u2"}, "name": {"backup"}}}, nil)
	s.Frame()
	if _, ok := s.FindNode(ui.RoleTab, sessionsTitle); !ok {
		t.Error("no Sessions tab")
	}
	if _, ok := s.FindNode(ui.RoleTab, radiusTitle); ok {
		t.Error("has a RADIUS tab")
	}
	s.Key(ui.KeyEscape) // close it: its tab would be found below
	s.Frame()
	root.newAccountDialog("test", kanidm.Entry{Attrs: kanidm.Attrs{kindAttr: {kanidm.Person}, "uuid": {"u1"}, "name": {"alice"}}}, nil)
	s.Frame()
	if _, ok := s.FindNode(ui.RoleTab, sessionsTitle); ok {
		t.Error("a person has a Sessions tab")
	}
}
