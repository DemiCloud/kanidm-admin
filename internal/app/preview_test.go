package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/DemiCloud/DemiGlass/ui"
	"github.com/DemiCloud/kanidm-admin/internal/config"
	"github.com/DemiCloud/kanidm-admin/internal/kanidm"
)

// What the server itself sends is checked in compat_preview_test.go.
func TestPreviewClaims(t *testing.T) {
	entry := func(attrs ...string) kanidm.Entry {
		e := kanidm.Entry{Attrs: kanidm.Attrs{}}
		for i := 0; i < len(attrs); i += 2 {
			e.Attrs[attrs[i]] = append(e.Attrs[attrs[i]], attrs[i+1])
		}
		return e
	}
	client := entry("name", "wiki",
		"oauth2_rs_scope_map", `staff@idm.example.com: {"openid", "email"}`,
		"oauth2_rs_sup_scope_map", `ops@idm.example.com: {"groups_name"}`,
		claimMapAttr, `role:staff@idm.example.com:;:"reader,writer"`,
		claimMapAttr, `iss:staff@idm.example.com:;:"elsewhere"`,
		claimMapAttr, `hidden:ops@idm.example.com:;:"no"`)
	alice := []string{"name", "alice", "spn", "alice@idm.example.com", "uuid", "u1", "displayname", "Alice",
		"mail", "alice@example.com", "memberof", "staff@idm.example.com"}
	groups := []kanidm.Entry{entry("name", "staff", "spn", "staff@idm.example.com", "uuid", "g1")}
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

	// What a sign-in adds, as stand-ins.
	const times = `"exp":1700000900,"iat":1700000000,`
	const ids = `"jti":"00000000-0000-0000-0000-000000000000",`
	const added = `"name":"Alice","nbf":1700000000,"nonce":"nonce",`

	tests := []struct {
		name   string
		person []string
		scopes []string
		want   string // the claims as JSON
		refuse string // or part of why there are none
	}{
		{name: "email and claim maps", person: alice, scopes: []string{"openid", "email"},
			want: `{"aud":"wiki","auth_time":1700000000,"azp":"wiki","email":"alice@example.com","email_verified":true,` + times + `"iss":"https://idm.example.com",` +
				ids + added + `"preferred_username":"alice@idm.example.com","role":["reader","writer"],"scopes":["email","openid"],"sub":"u1"}`},
		{name: "no email scope", person: alice, scopes: []string{"openid"},
			want: `{"aud":"wiki","auth_time":1700000000,"azp":"wiki",` + times + `"iss":"https://idm.example.com",` + ids + added +
				`"preferred_username":"alice@idm.example.com","role":["reader","writer"],"scopes":["openid"],"sub":"u1"}`},
		{name: "scope nobody gives", person: alice, scopes: []string{"openid", "profile"}, refuse: "grants profile to alice."},
		{name: "no scopes", person: alice, refuse: "at least one scope"},
		{name: "no openid", person: alice, scopes: []string{"email"}, refuse: "openid scope is required"},
		{name: "in no mapped group", person: []string{"name", "bob"}, scopes: []string{"openid"}, refuse: "grants openid to bob"},
		{name: "expired", person: append([]string{"account_expire", "2025-01-01T00:00:00Z"}, alice...), scopes: []string{"openid"}, refuse: "expired"},
		{name: "not yet valid", person: append([]string{"account_valid_from", "2027-01-01T00:00:00Z"}, alice...), scopes: []string{"openid"}, refuse: "not valid yet"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			claims, err := previewClaims("https://idm.example.com", client, entry(tt.person...), groups, tt.scopes, now)
			if tt.refuse != "" {
				if err == nil || !strings.Contains(err.Error(), tt.refuse) {
					t.Fatalf("error %v, want %q", err, tt.refuse)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got, _ := json.Marshal(claims); string(got) != tt.want {
				t.Errorf("got  %s\nwant %s", got, tt.want)
			}
		})
	}
}

// The preview opens from the client and answers for whoever is picked.
func TestPreviewDialog(t *testing.T) {
	for _, tt := range []struct {
		name, self string
		listed     bool // the signed-in account is a person, so the preview starts as them
	}{
		{"service account", "admin@idm.example.com", false},
		{"person", "bob@idm.example.com", true},
	} {
		t.Run(tt.name, func(t *testing.T) { testPreviewDialog(t, tt.self, tt.listed) })
	}
}

func testPreviewDialog(t *testing.T, self string, listed bool) {
	answers := map[string]string{
		"/status":    `true`,
		"/v1/self":   `{"youare":{"attrs":{"uuid":["u0"],"spn":["` + self + `"]}}}`,
		"/v1/group":  `[{"attrs":{"uuid":["g2"],"name":["staff"],"spn":["staff@idm.example.com"]}}]`,
		"/v1/person": `[{"attrs":{"uuid":["u1"],"name":["alice"],"spn":["alice@idm.example.com"],"displayname":["Alice"],"memberof":["staff@idm.example.com"]}},{"attrs":{"uuid":["u2"],"name":["bob"],"spn":["bob@idm.example.com"],"displayname":["Bob"],"memberof":["staff@idm.example.com"]}}]`,
		"/v1/oauth2": `[{"attrs":{"uuid":["c1"],"name":["wiki"],"class":["oauth2_resource_server_basic"],"oauth2_rs_scope_map":["staff@idm.example.com: {\"openid\"}"]}}]`,
		"/oauth2/openid/wiki/.well-known/openid-configuration": `{"issuer":"https://idm.example.com/oauth2/openid/wiki"}`,
	}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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

	until("sign-in", func() bool { return s.Has("Signed in") })
	for _, text := range []string{"Clients", "wiki", "Edit", "Open", "Preview token"} {
		click(text)
	}
	claims := func(who string) {
		t.Helper()
		until(who+"'s claims", func() bool { return s.Has(`"` + who + `@idm.example.com"`) })
	}
	if listed {
		claims("bob")
	} else {
		until("the question", func() bool { return s.Has("Select a user.") })
	}
	// Typing replaces whoever is shown.
	s.Type("alice")
	s.Key(ui.KeyReturn)
	claims("alice")

	// The list still offers everyone, to switch again.
	png := func(name string) {
		if dir := os.Getenv("PREVIEW_PNG"); dir != "" {
			if err := s.PNG(dir + "/" + name + ".png"); err != nil {
				t.Fatal(err)
			}
		}
	}
	png("claims")
	s.Click(828, 112) // the arrow of "View as"
	until("both people", func() bool { return s.Has("bob@idm.example.com") && s.Has("alice@idm.example.com") })
	png("list")
}
