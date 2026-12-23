package app

import (
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/DemiCloud/DemiGlass/ui"
	"github.com/DemiCloud/kanidm-admin/internal/config"
	"github.com/DemiCloud/kanidm-admin/internal/kanidm"
)

// TestScreenshots draws the README's pictures against a dummy server, only
// when SCREENSHOT_DIR is set (make screenshots).
func TestScreenshots(t *testing.T) {
	dir := os.Getenv("SCREENSHOT_DIR")
	if dir == "" {
		t.Skip("SCREENSHOT_DIR not set")
	}

	type attrs map[string][]string
	var n int
	entry := func(name, display string, more attrs) map[string]attrs {
		n++
		a := attrs{"uuid": {fmt.Sprintf("5f0c1a2e-7b4d-4c39-9e51-%012d", n)}, "name": {name}, "spn": {name + "@idm.example.com"}}
		if display != "" {
			a["displayname"] = []string{display}
		}
		for k, v := range more {
			a[k] = v
		}
		return map[string]attrs{"attrs": a}
	}
	spn := func(names ...string) []string {
		for i := range names {
			names[i] += "@idm.example.com"
		}
		return names
	}
	soon := time.Now().Add(9 * 24 * time.Hour).UTC().Format(time.RFC3339)
	persons := []any{
		entry("alice", "Alice", attrs{"memberof": spn("developers", "idm_admins")}),
		entry("bob", "Bob", attrs{"memberof": spn("developers")}),
		entry("carol", "Carol", attrs{"memberof": spn("operations")}),
		entry("dave", "Dave", attrs{"account_expire": {soon}}),
		entry("erin", "Erin", attrs{"memberof": spn("design")}),
		entry("frank", "Frank", attrs{"memberof": spn("operations")}),
	}
	services := []any{
		entry("svc-backup", "Backup runner", nil),
		entry("svc-radius", "RADIUS service", nil),
	}
	group := func(name, about, manager string, members ...string) any {
		a := attrs{"description": {about}}
		if len(members) > 0 {
			a["member"] = spn(members...)
		}
		if manager != "" {
			a["entry_managed_by"] = spn(manager)
		}
		return entry(name, "", a)
	}
	groups := []any{
		group("design", "Product design", "erin", "erin"),
		group("developers", "Application developers", "operations", "alice", "bob"),
		group("operations", "Runs the servers", "alice", "carol", "frank"),
		group("vpn_users", "May use the VPN", "operations", "developers", "operations"),
		group("wiki_editors", "Can edit the team wiki", "developers", "developers", "design"),
	}
	clients := []any{
		entry("grafana", "Grafana", nil),
		entry("wiki", "Team wiki", nil),
	}

	answers := map[string]any{
		"/status":             true,
		"/v1/self":            map[string]any{"youare": entry("alice", "Alice", attrs{"memberof": spn("developers", "idm_admins")})},
		"/v1/person":          persons,
		"/v1/service_account": services,
		"/v1/group":           groups,
		"/v1/oauth2":          clients,
		"/v1/recycle_bin":     []any{entry("mallory", "", attrs{"class": {"person"}})},
	}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-KanIDM-Version", "1.12.4")
		if v, ok := answers[r.URL.Path]; ok {
			json.NewEncoder(w).Encode(v)
			return
		}
		w.Write([]byte(`[]`))
	}))
	defer srv.Close()

	ca := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	// A made-up session, so the overview has one to describe.
	claims := fmt.Sprintf(`{"expiry":%d,"purpose":"readonly"}`, time.Now().Add(8*time.Hour).Unix())
	token := "e30." + base64.RawURLEncoding.EncodeToString([]byte(claims)) + ".sig"

	cfg := &config.Config{Dir: t.TempDir(), StateDir: t.TempDir(), Clusters: []config.Cluster{{Name: "example", URL: "https://idm.example.com"}}}
	root := New(func(config.Cluster) (*kanidm.Client, error) {
		return kanidm.New(kanidm.Options{BaseURL: srv.URL, CAPath: ca, Token: token})
	}, cfg)
	win := ui.Config{Root: root}
	root.Window(&win)
	s := ui.NewSim(win, 1100, 620)
	root.Start(s.App())

	wait := func(text string) ui.Seen {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); ; s.Frame() {
			if seen, ok := s.Find(text); ok {
				return seen
			}
			if time.Now().After(end) {
				t.Fatalf("never saw %q:\n%s", text, s.Dump())
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	click := func(text string) {
		t.Helper()
		wait(text)
		if err := s.ClickText(text); err != nil {
			t.Fatal(err)
		}
		s.Frame()
	}
	shot := func(name string) {
		t.Helper()
		// Let late answers land, and keep the pointer out of the picture.
		for range 20 {
			time.Sleep(10 * time.Millisecond)
			s.Frame()
		}
		if err := s.PNG(filepath.Join(dir, name+".png")); err != nil {
			t.Fatal(err)
		}
	}

	wait("Signed in")
	wait("Account expiry")
	shot("overview")

	click("Users")
	wait("svc-radius")
	shot("users")

	click("Groups")
	wait("wiki_editors")
	click("View")
	click("Columns")
	click("Managed by")
	s.Key(ui.KeyEscape)
	s.Frame()
	s.Resize(1300, 620) // room for every column, so the names stay in view
	s.Frame()
	header, row := wait("Managed by"), wait("developers")
	s.Click(header.Rect.X+40, row.Rect.Y+4)
	s.Key(ui.KeyF2)
	s.Type("er")
	shot("managed-by")

	// The same pages in a terminal, as a fresh app so no state carries over.
	cfg.StateDir = t.TempDir() // forget the last tab and columns
	root = New(root.connect, cfg)
	win = ui.Config{Root: root}
	root.Window(&win)
	c := ui.NewCellSim(win, 120, 26)
	root.Start(c.App())

	find := func(text string) (col, row int) {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); ; c.Frame() {
			if col, row, ok := c.Find(text); ok {
				return col, row
			}
			if time.Now().After(end) {
				t.Fatalf("never saw %q:\n%s", text, c.Grid())
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	snap := func(name string) {
		t.Helper()
		for range 20 {
			time.Sleep(10 * time.Millisecond)
			c.Frame()
		}
		if err := c.PNG(filepath.Join(dir, name+".png")); err != nil {
			t.Fatal(err)
		}
	}

	find("Signed in")
	find("Account expiry")
	snap("tui-overview")

	c.Click(find("Users"))
	find("svc-radius")
	snap("tui-users")

	c.Click(find("Groups"))
	find("wiki_editors")
	snap("tui-groups")
}
