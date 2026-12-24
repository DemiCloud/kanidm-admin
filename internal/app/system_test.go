package app

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DemiCloud/DemiGlass/ui"
	"github.com/DemiCloud/kanidm-admin/internal/config"
	"github.com/DemiCloud/kanidm-admin/internal/kanidm"
)

func TestLines(t *testing.T) {
	tests := []struct {
		in   string
		want []string
	}{
		{"", nil},
		{"\n \n", nil},
		{"one\ntwo words\r\n a,b \none", []string{"one", "two words", "a,b"}},
	}
	for _, tt := range tests {
		if got := lines(tt.in); !slices.Equal(got, tt.want) {
			t.Errorf("lines(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

// TestSystemLists opens the dialogs from the Edit menu; the badlist is large,
// searched, added to and removed from.
func TestSystemLists(t *testing.T) {
	tests := []struct {
		name, menu string
		visible    bool
	}{
		{"badlist", "Password badlist…", true},
		{"badlist hidden", "Password badlist…", false},
		{"denied names", "Denied names…", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var mu sync.Mutex
			var writes []string
			values := []string{"reserved"}
			for i := range 5000 {
				values = append(values, "password"+strconv.Itoa(10000+i))
			}
			body, err := json.Marshal([]kanidm.Entry{{Attrs: kanidm.Attrs{kanidm.BadlistPassword: values, kanidm.DeniedName: {"reserved"}}}})
			if err != nil {
				t.Fatal(err)
			}
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.Method == http.MethodPost || r.Method == http.MethodDelete:
					b, _ := io.ReadAll(r.Body)
					mu.Lock()
					defer mu.Unlock()
					writes = append(writes, r.Method+" "+r.URL.Path+" "+string(b))
				case r.URL.Path == "/status":
					w.Write([]byte("true"))
				case r.URL.Path == "/v1/system" && tt.visible:
					w.Write(body)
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
			has := func(text string) { t.Helper(); wait(text, func() bool { return s.Has(text) }) }
			// click clicks the last such text, which is in what is on top.
			click := func(text string) {
				t.Helper()
				has(text)
				all := regexp.MustCompile(`"`+regexp.QuoteMeta(text)+`"@(\d+),(\d+)`).FindAllStringSubmatch(s.Dump(), -1)
				if all == nil {
					t.Fatalf("no %q:\n%.4000s", text, s.Dump())
				}
				x, _ := strconv.Atoi(all[len(all)-1][1])
				y, _ := strconv.Atoi(all[len(all)-1][2])
				s.Click(int32(x)+4, int32(y)+4)
				s.Frame()
			}
			png := func(suffix string) {
				if path := os.Getenv("SIM_PNG"); path != "" {
					s.Frame()
					if err := s.PNG(path + "-" + strings.ReplaceAll(tt.name, " ", "-") + suffix + ".png"); err != nil {
						t.Fatal(err)
					}
				}
			}
			sent := func(want string) {
				t.Helper()
				wait("write", func() bool { mu.Lock(); defer mu.Unlock(); return len(writes) > 0 })
				mu.Lock()
				defer mu.Unlock()
				if !slices.Equal(writes, []string{want}) {
					t.Errorf("sent %q, want %q", writes, want)
				}
				writes = nil
			}
			noChanges := func() {
				t.Helper()
				if s.Has("Remove") || s.Has("Add") {
					t.Errorf("offers changes:\n%.4000s", s.Dump())
				}
			}
			wait("session", func() bool { _, c := root.signedIn(); return c != nil })
			click("Edit")
			click(tt.menu)

			if !tt.visible {
				has(systemHidden)
				noChanges()
				png("")
				return
			}
			has("reserved")
			if strings.HasPrefix(tt.menu, "Denied") {
				has(deniedReadOnly)
				noChanges()
				png("")
				return
			}
			has("5001")
			png("")

			click("Add")
			has("One password per line.")
			s.Type("first one")
			s.Key(40) // Return
			s.Frame()
			s.Type("second,two")
			s.Frame()
			png("-add")
			click("Add")
			sent(`POST /v1/system/_attr/badlist_password ["first one","second,two"]`)

			has("5001")
			click("Search")
			s.Type("d14999")
			has("1 of 5001")
			click("password14999")
			click("d14999")
			s.Key(ui.KeyDelete) // in the search box it edits text
			s.Frame()
			if s.Has("from the password badlist") {
				t.Fatalf("Delete in the search box asked to remove:\n%.4000s", s.Dump())
			}
			s.Type("d14999")
			has("1 of 5001")
			click("password14999")
			s.Key(ui.KeyDelete)
			has("Remove password14999 from the password badlist on test?")
			click("Remove")
			sent(`DELETE /v1/system/_attr/badlist_password ["password14999"]`)
		})
	}
}
