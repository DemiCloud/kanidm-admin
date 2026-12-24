package app

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/DemiCloud/DemiGlass/ui"
	"github.com/DemiCloud/kanidm-admin/internal/config"
	"github.com/DemiCloud/kanidm-admin/internal/kanidm"
)

// TestServerQueues opens the message queue and the feature switches and acts
// on a row.
func TestServerQueues(t *testing.T) {
	tests := []struct {
		name, list, row, action, confirm, button, want string
		old                                            bool // the server lacks the route
	}{
		{name: "waiting message", list: messagesTitle, row: "bob@example.com", action: "Mark as Sent",
			confirm: "It will not be delivered.", button: "Mark as sent", want: "POST /scim/v1/Message/m2/_sent "},
		{name: "sent message", list: messagesTitle, row: "alice@example.com", action: "Send Again",
			want: "POST /scim/v1/Message/m1/_resend "},
		{name: "resend on an old server", list: messagesTitle, row: "alice@example.com", action: "Send Again",
			old: true, confirm: kanidm.ErrNoResend.Error()},
		{name: "feature", list: featuresTitle, row: "account_signup_feature", action: "Enable",
			confirm: "Enable account_signup_feature on test?", button: "Enable", want: "POST /scim/v1/Feature/f1/_enable true"},
		{name: "no features", list: featuresTitle, old: true, confirm: "This server has no feature switches"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var mu sync.Mutex
			var writes []string
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case tt.old && (r.Method == http.MethodPost || r.URL.Path == "/scim/v1/Feature"):
					http.Error(w, "Route not found", http.StatusNotFound)
				case r.Method == http.MethodPost:
					b, _ := io.ReadAll(r.Body)
					mu.Lock()
					defer mu.Unlock()
					writes = append(writes, r.Method+" "+r.URL.Path+" "+string(b))
				case r.URL.Path == "/status":
					w.Write([]byte("true"))
				case r.URL.Path == "/v1/self":
					w.Write([]byte(`{"youare":{"attrs":{"uuid":["u1"],"spn":["alice@idm.example.com"]}}}`))
				case r.URL.Path == "/scim/v1/Message":
					w.Write([]byte(`{"resources":[
						{"id":"m1","mail_destination":[{"value":"alice@example.com"}],"message_template":{"TestMessageV1":{}},"send_after":"2030-01-02T03:04:05Z","sent_at":"2030-01-02T03:04:06Z"},
						{"id":"m2","mail_destination":[{"value":"bob@example.com"}],"message_template":{"TestMessageV1":{}},"send_after":"2030-01-02T03:04:05Z"}]}`))
				case r.URL.Path == "/scim/v1/Feature":
					w.Write([]byte(`{"resources":[{"id":"f1","name":"account_signup_feature","description":"Account signup."}]}`))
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
			wait("session", func() bool { _, c := root.signedIn(); return c != nil })
			list := root.messageList
			if tt.list == featuresTitle {
				list = root.featureList
			}
			m := list("test")
			openManager(root, tt.list, 760, m)
			has(tt.list)
			if tt.row != "" {
				has(tt.row)
				row := slices.IndexFunc(m.items, func(i item) bool { return slices.Contains(i.cols, tt.row) })
				items := m.menu(row) // ui.Sim cannot right-click
				i := slices.IndexFunc(items, func(i ui.MenuItem) bool { return i.Label == tt.action })
				if i < 0 {
					t.Fatalf("row %d offers no %q: %v", row, tt.action, items)
				}
				items[i].Do()
				s.Frame()
			}
			if tt.confirm != "" {
				wait(tt.confirm, func() bool { return regexp.MustCompile(regexp.QuoteMeta(tt.confirm)).MatchString(s.Dump()) })
			}
			if path := os.Getenv("SIM_PNG"); path != "" {
				s.Frame()
				if err := s.PNG(path + "-" + strconv.Itoa(len(tt.name)) + ".png"); err != nil {
					t.Fatal(err)
				}
			}
			if tt.button != "" {
				has(tt.button)
				if err := s.Invoke(ui.RoleButton, tt.button); err != nil {
					t.Fatalf("%v:\n%.4000s", err, s.Dump())
				}
			}
			if tt.want == "" {
				return
			}
			wait("write", func() bool { mu.Lock(); defer mu.Unlock(); return len(writes) > 0 })
			mu.Lock()
			defer mu.Unlock()
			if writes[0] != tt.want {
				t.Errorf("sent %q, want %q", writes, tt.want)
			}
		})
	}
}
