package app

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DemiCloud/DemiGlass/ui"
	"github.com/DemiCloud/kanidm-admin/internal/config"
	"github.com/DemiCloud/kanidm-admin/internal/kanidm"
)

func TestGraph(t *testing.T) {
	groups := []kanidm.Entry{
		{Attrs: kanidm.Attrs{"spn": {"staff@idm.example.com"}, "member": {"alice@idm.example.com", "ops@idm.example.com"}}},
		{Attrs: kanidm.Attrs{"spn": {"ops@idm.example.com"}, "member": {"alice@idm.example.com"}}},
		{Attrs: kanidm.Attrs{"spn": {"everyone@idm.example.com"}, "class": {"dyngroup"}, "member": {"bob@idm.example.com"}}},
	}
	for _, tt := range []struct {
		name string
		dot  bool
		want []string
	}{
		{"mermaid", false, []string{"graph LR", `n0["staff"]`, `n1["alice"]`, "n0 --> n1", `n2["ops"]`, "n0 --> n2", "n2 --> n1"}},
		{"graphviz", true, []string{"digraph members {", "rankdir=LR;", `n0 [label="staff"];`, `n1 [label="alice"];`, "n0 -> n1;",
			`n2 [label="ops"];`, "n0 -> n2;", "n2 -> n1;", "}"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var got []string
			for _, l := range strings.Split(strings.TrimSpace(graph(groups, tt.dot)), "\n") {
				got = append(got, strings.TrimSpace(l))
			}
			if strings.Join(got, "|") != strings.Join(tt.want, "|") {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

// A raw change asks first, saying how many entries it takes.
func TestRawEntries(t *testing.T) {
	const search = `POST /v1/raw/search`
	for _, tt := range []struct {
		name, request, found, say, button string
		op, sent                          int // the operation, and the requests made
	}{
		{name: "search", op: 0, request: `{"filter":{"pres":"class"}}`, found: `{"attrs":{"name":["ops"]}}`, say: `"ops"`, sent: 1},
		{name: "delete", op: 3, request: `{"filter":{"pres":"class"}}`, found: `{},{}`, say: "Delete 2 entries on test?", button: "Delete", sent: 2},
		{name: "nothing matches", op: 3, request: `{"filter":{"pres":"class"}}`, say: "No entry matches", sent: 1},
		{name: "create", op: 1, request: `{"entries":[]}`, say: "Create these entries on test?", button: "Create", sent: 1},
		{name: "not JSON", op: 0, request: `{`, say: "Not a JSON object"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var mu sync.Mutex
			var sent []string
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.Method == http.MethodPost:
					b, _ := io.ReadAll(r.Body)
					mu.Lock()
					defer mu.Unlock()
					sent = append(sent, r.Method+" "+r.URL.Path+" "+string(b))
					if r.URL.Path == "/v1/raw/search" {
						w.Write([]byte(`{"entries":[` + tt.found + `]}`))
					} else {
						w.Write([]byte("null"))
					}
				case r.URL.Path == "/status":
					w.Write([]byte("true"))
				case r.URL.Path == "/v1/self":
					w.Write([]byte(`{"youare":{"attrs":{"uuid":["u1"],"spn":["alice@idm.example.com"]}}}`))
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
						t.Fatalf("no %s:\n%.4000s", what, s.Dump())
					}
					time.Sleep(5 * time.Millisecond)
				}
			}
			wait("session", func() bool { _, c := root.signedIn(); return c != nil })
			v := root.newRawView("test")
			v.open()
			s.Frame()
			v.op.Selected = tt.op
			v.request = ui.NewTextArea(tt.request)
			v.run()
			wait(tt.say, func() bool {
				return strings.Contains(v.response.Text(), tt.say) || s.Has(tt.say)
			})
			if got, want := v.response.Lang() == "json", json.Valid([]byte(v.response.Text())); got != want {
				t.Errorf("answer %q coloured as %q", v.response.Text(), v.response.Lang())
			}
			if path := os.Getenv("SIM_PNG"); path != "" {
				s.Frame()
				if err := s.PNG(path + "-raw-" + tt.name + ".png"); err != nil {
					t.Fatal(err)
				}
			}
			if tt.button != "" {
				if err := s.Invoke(ui.RoleButton, tt.button); err != nil {
					t.Fatalf("%v:\n%.4000s", err, s.Dump())
				}
				wait("done", func() bool { return v.response.Text() == "Done." })
			}
			mu.Lock()
			defer mu.Unlock()
			if len(sent) != tt.sent {
				t.Fatalf("sent %q, want %d requests", sent, tt.sent)
			}
			if tt.sent > 0 && tt.op != 1 && !strings.HasPrefix(sent[0], search) {
				t.Errorf("first request %q, want a search", sent[0])
			}
		})
	}
}
