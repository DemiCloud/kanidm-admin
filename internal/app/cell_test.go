package app

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/DemiCloud/DemiGlass/ui"
	"github.com/DemiCloud/kanidm-admin/internal/config"
	"github.com/DemiCloud/kanidm-admin/internal/kanidm"
)

// TestSaveLoginShell checks the request behind a picked or cleared shell.
func TestSaveLoginShell(t *testing.T) {
	tests := []struct{ name, shell, want string }{
		{"picked", "/bin/zsh", `POST /v1/person/p1/_unix {"gidnumber":70000,"shell":"/bin/zsh"}`},
		{"cleared", "", `DELETE /v1/person/p1/_attr/loginshell []`},
	}
	e := kanidm.Entry{Attrs: kanidm.Attrs{kindAttr: {kanidm.Person}, "uuid": {"p1"}, "name": {"alice"}, "gidnumber": {"70000"}, "loginshell": {"/bin/bash"}}}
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
			root.saveCell("test", e, "loginshell", tt.shell)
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
