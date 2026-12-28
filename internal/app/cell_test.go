package app

import (
	"encoding/json"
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

// TestSaveCell checks the request behind a picked or typed cell.
func TestSaveCell(t *testing.T) {
	tests := []struct{ name, column, value, want string }{
		{"shell picked", "loginshell", "/bin/zsh", `POST /v1/person/p1/_unix {"gidnumber":70000,"shell":"/bin/zsh"}`},
		{"shell cleared", "loginshell", "", `DELETE /v1/person/p1/_attr/loginshell []`},
		{"group ID", "gidnumber", "70001", `POST /v1/person/p1/_unix {"gidnumber":70001,"shell":null}`},
		{"client, by name", "oauth2_rs_origin_landing", "https://wiki.example.com", `PATCH /v1/oauth2/wiki {"attrs":{"oauth2_rs_origin_landing":["https://wiki.example.com"]}}`},
		{"expiry", "account_expire", "2030-01-02T03:04:05Z", `PUT /v1/person/p1/_attr/account_expire ["2030-01-02T03:04:05Z"]`},
	}
	e := kanidm.Entry{Attrs: kanidm.Attrs{kindAttr: {kanidm.Person}, "uuid": {"p1"}, "name": {"alice"}, "gidnumber": {"70000"}, "loginshell": {"/bin/bash"}}}
	client := kanidm.Entry{Attrs: kanidm.Attrs{kindAttr: {kanidm.OAuth2}, "uuid": {"c1"}, "name": {"wiki"}}}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sent := make(chan string, 1)
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/status":
					w.Write([]byte(`true`))
					return
				case "/v1/self":
					w.Write([]byte(`{"youare":{"attrs":{"uuid":["u0"],"spn":["admin@idm.example.com"]}}}`))
					return
				}
				// A save reads what it replaces before it writes.
				lists := map[string]string{
					"/v1/person": `[{"attrs":{"uuid":["p1"],"name":["alice"],"gidnumber":["70000"],"loginshell":["/bin/bash"]}}]`,
					"/v1/oauth2": `[{"attrs":{"uuid":["c1"],"name":["wiki"]}}]`,
				}
				switch list, ok := lists[r.URL.Path]; {
				case r.Method != http.MethodGet:
				case ok:
					w.Write([]byte(list))
					return
				default:
					w.Write([]byte(attrFrom(lists, r.URL.Path)))
					return
				}
				if r.Method != http.MethodGet {
					b, _ := io.ReadAll(r.Body)
					select {
					case sent <- r.Method + " " + r.URL.Path + " " + string(b):
					default:
					}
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

			for end := time.Now().Add(5 * time.Second); !s.Has("Signed in"); s.Frame() {
				if time.Now().After(end) {
					t.Fatalf("never signed in:\n%s", s.Dump())
				}
				time.Sleep(10 * time.Millisecond)
			}
			entry := e
			if tt.column == "oauth2_rs_origin_landing" {
				entry = client
			}
			root.saveCell("test", entry, tt.column, tt.value)
			for end := time.Now().Add(5 * time.Second); ; s.Frame() {
				select {
				case got := <-sent:
					if got != tt.want {
						t.Errorf("sent %s, want %s", got, tt.want)
					}
					return
				default:
				}
				if time.Now().After(end) {
					t.Fatalf("nothing sent:\n%s", s.Dump())
				}
				time.Sleep(10 * time.Millisecond)
			}
		})
	}
}

// attrFrom answers the read of one attribute from a fake's lists of entries.
func attrFrom(lists map[string]string, path string) string {
	p := strings.Split(path, "/") // "", v1, kind, id, _attr, name
	if len(p) != 6 || p[4] != "_attr" {
		return ""
	}
	var all []kanidm.Entry
	_ = json.Unmarshal([]byte(lists["/v1/"+p[2]]), &all)
	for _, e := range all {
		if e.Get("uuid") == p[3] || e.Get("name") == p[3] {
			b, _ := json.Marshal(e.Attrs[p[5]])
			return string(b)
		}
	}
	return "null"
}
