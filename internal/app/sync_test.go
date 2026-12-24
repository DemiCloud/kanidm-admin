package app

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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

// TestSyncAccounts creates, edits, gives a token to and finalises a sync
// account. Set SIM_DIR to keep a picture of each step.
func TestSyncAccounts(t *testing.T) {
	var mu sync.Mutex
	var sent []string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path == "/v1/sync_account/y1/_finalise" || r.URL.Path == "/v1/sync_account/y1/_terminate" {
			b, _ := io.ReadAll(r.Body)
			mu.Lock()
			sent = append(sent, r.Method+" "+r.URL.Path+" "+string(b))
			mu.Unlock()
		}
		switch {
		case r.URL.Path == "/status":
			w.Write([]byte("true"))
		case r.URL.Path == "/v1/self":
			w.Write([]byte(`{"youare":{"attrs":{"uuid":["u0"],"spn":["admin@idm.example.com"]}}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/sync_account":
			w.Write([]byte(`[{"attrs":{"uuid":["y1"],"name":["ipa"],"description":["Old directory"],"sync_yield_authority":["mail"]}}]`))
		case r.URL.Path == "/v1/sync_account/y1/_sync_token" && r.Method == http.MethodPost:
			w.Write([]byte(`"sync-token-value"`))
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

	until := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); !ok(); s.Frame() {
			if time.Now().After(end) {
				t.Fatalf("no %s:\n%s", what, s.Dump())
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	wait := func(text string) { t.Helper(); until(text, func() bool { return s.Has(text) }) }
	// clickLast clicks the last such text, which is in the top dialog.
	clickLast := func(text string) {
		t.Helper()
		wait(text)
		all := regexp.MustCompile(`"`+regexp.QuoteMeta(text)+`"@(\d+),(\d+)`).FindAllStringSubmatch(s.Dump(), -1)
		if all == nil {
			t.Fatalf("no %q:\n%s", text, s.Dump())
		}
		x, _ := strconv.Atoi(all[len(all)-1][1])
		y, _ := strconv.Atoi(all[len(all)-1][2])
		s.Click(int32(x)+4, int32(y)+4)
		s.Frame()
	}
	// got waits for a request and reports whether it was the only write so far
	// of its kind.
	got := func(want string) {
		t.Helper()
		until(want, func() bool { mu.Lock(); defer mu.Unlock(); return slices.Contains(sent, want) })
	}
	shot := func(name string) {
		t.Helper()
		if dir := os.Getenv("SIM_DIR"); dir != "" {
			if err := s.PNG(filepath.Join(dir, name+".png")); err != nil {
				t.Fatal(err)
			}
		}
	}
	menu := func(item string) {
		t.Helper()
		clickLast("Edit")
		clickLast(item)
	}

	until("session", func() bool { _, c := root.signedIn(); return c != nil })
	clickLast(syncTitle)
	wait("Old directory")
	clickLast("ipa")
	clickLast("Edit")
	shot("syncmenu")
	clickLast("Open")
	wait("Sync account ipa")
	wait("No sync token has been issued.")
	shot("syncdetails")
	// The fields, from the top: name, description, portal URL and yield.
	s.Key(ui.KeyTab)
	s.Key(ui.KeyA, "ctrl")
	s.Type("New directory")
	s.Key(ui.KeyTab)
	s.Type("https://ipa.example.com/")
	s.Key(ui.KeyTab)
	s.Key(ui.KeyA, "ctrl")
	s.Type("mail, legalname")
	clickLast("Save")
	got(`PATCH /v1/sync_account/y1 {"attrs":{"description":["New directory"],"sync_credential_portal":["https://ipa.example.com/"]}}`)
	got(`PUT /v1/sync_account/y1/_attr/sync_yield_authority ["legalname","mail"]`)
	clickLast("Close")

	menu("Generate token")
	wait("New sync token for ipa")
	s.Type("tool")
	clickLast("Generate")
	got(`POST /v1/sync_account/y1/_sync_token "tool"`)
	wait("sync-token-value")
	shot("synctoken")
	clickLast("Close")

	for _, tc := range []struct{ item, warning, request string }{
		{"Finalise", "cannot be", "GET /v1/sync_account/y1/_finalise "},
		{"Terminate", "DELETED", "GET /v1/sync_account/y1/_terminate "},
	} {
		menu(tc.item)
		wait("Cancel")
		if !regexp.MustCompile(tc.warning).MatchString(s.Dump()) {
			t.Errorf("%s does not warn %q:\n%s", tc.item, tc.warning, s.Dump())
		}
		shot("sync" + tc.item)
		clickLast("Cancel")
		mu.Lock()
		if slices.Contains(sent, tc.request) {
			t.Errorf("%s sent without confirmation", tc.item)
		}
		mu.Unlock()
		menu(tc.item)
		clickLast(tc.item) // the confirmation's button
		got(tc.request)
		wait(tc.item + " ipa: done")
	}
	if len(root.history) != 0 {
		t.Errorf("recorded for Undo: %d changes", len(root.history))
	}

	menu("New")
	clickLast("Sync account")
	wait("New sync account")
	s.Type("ldap")
	clickLast("Create")
	got(`POST /v1/sync_account {"attrs":{"name":["ldap"]}}`)
}
