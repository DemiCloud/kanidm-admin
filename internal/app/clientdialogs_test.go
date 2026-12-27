package app

import (
	"bytes"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DemiCloud/DemiGlass/ui"
	"github.com/DemiCloud/kanidm-admin/internal/config"
	"github.com/DemiCloud/kanidm-admin/internal/kanidm"
)

// The client dialog shows a client in tabs and writes what they say.
func TestClientDialogs(t *testing.T) {
	answers := map[string]string{
		"/status":    `true`,
		"/v1/group":  `[{"attrs":{"uuid":["g1"],"name":["developers"],"spn":["developers@idm.example.com"]}},{"attrs":{"uuid":["g2"],"name":["staff"],"spn":["staff@idm.example.com"]}}]`,
		"/v1/self":   `{"youare":{"attrs":{"uuid":["u0"],"spn":["admin@idm.example.com"]}}}`,
		"/v1/oauth2": `[{"attrs":{"uuid":["c1"],"name":["wiki"],"class":["oauth2_resource_server_basic"],"image":["abc"],"displayname":["Team wiki"],"oauth2_rs_scope_map":["staff@idm.example.com: {\"openid\", \"email\"}"],"oauth2_rs_claim_map":["role:team@idm.example.com:;:\"reader,writer\""]}}]`,
	}
	var picture bytes.Buffer
	if err := png.Encode(&picture, image.NewRGBA(image.Rect(0, 0, 4, 4))); err != nil {
		t.Fatal(err)
	}
	answers["/ui/images/oauth2/wiki"] = picture.String()
	var mu sync.Mutex
	var writes []string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			b, _ := io.ReadAll(r.Body)
			mu.Lock()
			writes = append(writes, r.Method+" "+r.URL.Path+" "+string(b))
			mu.Unlock()
		}
		body, ok := answers[r.URL.Path]
		if !ok {
			body = "[]"
		}
		w.Write([]byte(body))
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

	until := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); !ok(); s.Frame() {
			if time.Now().After(end) {
				t.Fatalf("never saw %s:\n%s", what, s.Dump())
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	click := func(text string) {
		t.Helper()
		until(text, func() bool { return s.Has(text) })
		if err := s.ClickText(text); err != nil {
			t.Fatal(err)
		}
	}
	wrote := func(part string) {
		t.Helper()
		until("a write with "+part, func() bool {
			mu.Lock()
			defer mu.Unlock()
			return slices.ContainsFunc(writes, func(w string) bool { return strings.Contains(w, part) })
		})
	}
	tab := func(name string) {
		t.Helper()
		if err := s.Invoke(ui.RoleTab, name); err != nil {
			t.Fatal(err)
		}
		s.Frame()
	}

	until("sign-in", func() bool { return s.Has("Signed in") })
	click("Clients")
	click("wiki")
	click("Edit")
	click("Open")

	until("the switch", func() bool { _, ok := s.FindNode(ui.RoleSwitch, "Require PKCE"); return ok })
	if err := s.Invoke(ui.RoleSwitch, "Require PKCE"); err != nil {
		t.Fatal(err)
	}
	s.Frame()
	click("Save")
	wrote(`PATCH /v1/oauth2/wiki {"attrs":{"oauth2_allow_insecure_client_disable_pkce":["true"]}}`)

	// Scopes are chips: known ones and the application's own.
	tab("Scope maps")
	until("the scope chips", func() bool { return s.Has("openid") && s.Has("email") })
	click("Add")
	until("the group list", func() bool { return s.Has("type to filter") })
	s.Type("devel")
	click("developers@idm.example.com")
	s.Frame()
	click("pick or type")
	s.Type("openid admin") // the last one is left half typed
	s.Click(150, 213)      // outside, which closes the list
	s.Frame()
	click("Save")
	wrote(`POST /v1/oauth2/wiki/_scopemap/developers@idm.example.com ["openid","admin"]`)

	// An existing map is edited in place: one write, with no removal.
	until("the map again", func() bool { return s.Has("staff@idm.example.com") })
	click("staff@idm.example.com")
	s.Frame()
	click("Edit")
	s.Frame()
	s.Type("profile ")
	s.Click(150, 213) // outside, which closes the list
	s.Frame()
	click("Save")
	wrote(`POST /v1/oauth2/wiki/_scopemap/staff@idm.example.com ["openid","email","profile"]`)

	tab("Claim maps")
	until("the claim map", func() bool { return s.Has("reader") && s.Has("writer") && s.Has("array") })
	click("team@idm.example.com")
	s.Frame()
	click("Edit")
	s.Frame()
	s.Type("admin ")
	s.Click(150, 213) // outside, which closes the list
	s.Frame()
	click("Save")
	wrote(`POST /v1/oauth2/wiki/_claimmap/role/team@idm.example.com ["reader","writer","admin"]`)
	wrote(`POST /v1/oauth2/wiki/_claimmap/role "array"`)

	file := filepath.Join(t.TempDir(), "logo.png")
	if err := os.WriteFile(file, picture.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	tab("Image")
	until("the fetched image", func() bool { return root.images["abc"].img != nil })
	if s.Has("No image") || s.Has("Loading...") {
		t.Fatalf("image not shown:\n%s", s.Dump())
	}
	// A dropped link fills the field, taking the first line, and a dropped file
	// replaces it.
	drop := func(on string, data ui.DragData) {
		t.Helper()
		if err := s.DropOnText(on, data); err != nil {
			t.Fatal(err)
		}
		s.Frame()
	}
	link := "https://idm.example.com/logo.png"
	drop("All attributes", ui.DragData{Text: link})
	if s.Has(link) {
		t.Fatalf("link dropped outside the image taken:\n%s", s.Dump())
	}
	drop("Path or URL, or drop one here", ui.DragData{Text: link + "\nA title"})
	if !s.Has(link) || s.Has("A title") {
		t.Fatalf("dropped link not taken:\n%s", s.Dump())
	}
	// A browser drops an image with its link's address too; the image wins.
	drop(link, ui.DragData{Files: []string{file}, Text: link})
	if s.Has(link) {
		t.Fatalf("dropped file not taken:\n%s", s.Dump())
	}
	click("Upload")
	wrote("POST /v1/oauth2/wiki/_image ")
	until("the field to clear", func() bool { return s.Has("Path or URL, or drop one here") })

	click("Remove")
	until("the question", func() bool { return s.Has("cannot be undone") || s.Has("It cannot be") })
	if err := s.Invoke(ui.RoleButton, "Remove"); err != nil {
		t.Fatal(err)
	}
	wrote("DELETE /v1/oauth2/wiki/_image")
}
