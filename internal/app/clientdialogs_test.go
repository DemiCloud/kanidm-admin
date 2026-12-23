package app

import (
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

// The client dialogs open from the Edit menu and write what they say.
func TestClientDialogs(t *testing.T) {
	answers := map[string]string{
		"/status":    `true`,
		"/v1/self":   `{"youare":{"attrs":{"uuid":["u0"],"spn":["admin@idm.example.com"]}}}`,
		"/v1/oauth2": `[{"attrs":{"uuid":["c1"],"name":["wiki"],"class":["oauth2_resource_server_basic"],"image":["abc"],"oauth2_rs_claim_map":["role:team@idm.example.com:;:\"reader,writer\""]}}]`,
	}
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
	menu := func(item string) {
		t.Helper()
		click("Edit")
		click(item)
	}

	until("sign-in", func() bool { return s.Has("Signed in") })
	click("Clients")
	click("wiki")

	menu("Settings")
	until("the switch", func() bool { _, ok := s.FindNode(ui.RoleSwitch, "Require PKCE"); return ok })
	if err := s.Invoke(ui.RoleSwitch, "Require PKCE"); err != nil {
		t.Fatal(err)
	}
	s.Frame()
	click("Save")
	wrote(`PATCH /v1/oauth2/wiki {"attrs":{"oauth2_allow_insecure_client_disable_pkce":["true"]}}`)

	menu("Claim maps")
	until("the claim map", func() bool { return s.Has("reader, writer") && s.Has("array") })
	click("Close")

	file := filepath.Join(t.TempDir(), "logo.png")
	if err := os.WriteFile(file, []byte("png"), 0o600); err != nil {
		t.Fatal(err)
	}
	menu("Set image")
	until("the image field", func() bool { return s.Has("Browse...") })
	s.Type(file)
	click("Upload")
	wrote("POST /v1/oauth2/wiki/_image ")

	menu("Remove image")
	click("Remove")
	wrote("DELETE /v1/oauth2/wiki/_image")
}
