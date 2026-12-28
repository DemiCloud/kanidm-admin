package app

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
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
	fakeKeyring(t, nil) // the pictures show what an encrypted log looks like
	can := canOpen
	canOpen = func() bool { return true } // as on a desktop with a browser
	t.Cleanup(func() { canOpen = can })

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
		entry("alice", "Alice", attrs{"memberof": spn("developers", "idm_admins"), "mail": {"alice@example.com"}}),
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
		group("idm_admins", "Identity administrators", "", "alice"),
		group("operations", "Runs the servers", "alice", "carol", "frank"),
		group("vpn_users", "May use the VPN", "operations", "developers", "operations"),
		group("wiki_editors", "Can edit the team wiki", "developers", "developers", "design"),
	}
	scopes := func(group string, names ...string) string {
		return group + `@idm.example.com: {"` + strings.Join(names, `", "`) + `"}`
	}
	clients := []any{
		entry("grafana", "Grafana", attrs{
			"oauth2_rs_origin_landing": {"https://grafana.example.com/"},
			"oauth2_rs_origin": {
				"https://grafana.example.com/login/generic_oauth",
				"https://grafana.example.org/login/generic_oauth",
			},
			"oauth2_strict_redirect_uri":   {"true"},
			"oauth2_prefer_short_username": {"true"},
			"oauth2_refresh_token_expiry":  {"28800"},
			"oauth2_rs_scope_map": {
				scopes("developers", "email", "groups", "openid", "profile"),
				scopes("operations", "email", "openid", "profile"),
			},
			"oauth2_rs_sup_scope_map": {scopes("idm_admins", "groups_name")},
			"oauth2_rs_claim_map": {
				`grafana_role:developers@idm.example.com:;:"Editor"`,
				`grafana_role:idm_admins@idm.example.com:;:"Admin"`,
				`teams:developers@idm.example.com:,:"platform,web"`,
			},
		}),
		entry("wiki", "Team wiki", attrs{
			"class":                    {publicClass},
			"oauth2_rs_origin_landing": {"https://wiki.example.com/"},
		}),
	}

	answers := map[string]any{
		"/status":             true,
		"/v1/self":            map[string]any{"youare": entry("alice", "Alice", attrs{"memberof": spn("developers", "idm_admins")})},
		"/v1/person":          persons,
		"/v1/service_account": services,
		"/v1/group":           groups,
		"/v1/oauth2":          clients,
		"/v1/recycle_bin":     []any{entry("mallory", "", attrs{"class": {"person"}})},
		"/oauth2/openid/grafana/.well-known/openid-configuration": map[string]any{
			"issuer": "https://idm.example.com/oauth2/openid/grafana"},
	}
	// Made-up sessions, so the overview has one to describe.
	session := func(purpose string) string {
		claims := fmt.Sprintf(`{"expiry":%d,"purpose":%s}`, time.Now().Add(8*time.Hour).Unix(), purpose)
		return "e30." + base64.RawURLEncoding.EncodeToString([]byte(claims)) + ".sig"
	}
	token := session(`"readonly"`)
	writeToken := session(fmt.Sprintf(`{"readwrite":{"expiry":%d}}`, time.Now().Add(10*time.Minute).Unix()))
	var privileged, writing atomic.Bool
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-KanIDM-Version", "1.12.4")
		deny := func() {
			w.WriteHeader(http.StatusForbidden)
			io.WriteString(w, `"accessdenied"`)
		}
		switch {
		case r.URL.Path == "/v1/auth":
			body, _ := io.ReadAll(r.Body)
			var state any
			switch {
			case bytes.Contains(body, []byte(`"init2"`)):
				privileged.Store(bytes.Contains(body, []byte(`"privileged":true`)))
				state = map[string]any{"choose": []string{"password"}}
			case bytes.Contains(body, []byte(`"begin"`)):
				state = map[string]any{"continue": []string{"password"}}
			case bytes.Contains(body, []byte("mistyped")):
				state = map[string]any{"denied": "incorrect password"}
			case privileged.Load():
				writing.Store(true)
				state = map[string]any{"success": writeToken}
			default:
				state = map[string]any{"success": token}
			}
			json.NewEncoder(w).Encode(map[string]any{"state": state})
			return
		case strings.HasSuffix(r.URL.Path, "/_basic_secret"):
			deny()
			return
		case r.Method != http.MethodGet:
			if !writing.Load() || strings.Contains(r.URL.Path, "idm_high_privilege") {
				deny()
				return
			}
			io.WriteString(w, "null")
			return
		}
		if v, ok := answers[r.URL.Path]; ok {
			json.NewEncoder(w).Encode(v)
			return
		}
		w.Write([]byte(`[]`))
	}))
	cert := exampleCert(t)
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{cert}}
	srv.StartTLS()
	defer srv.Close()
	proxyTo(t, srv.Listener.Addr().String())

	ca := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Certificate[0]}), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{Dir: t.TempDir(), StateDir: t.TempDir(), Clusters: []config.Cluster{{Name: "example", URL: "https://idm.example.com"}}}
	root := New(func(config.Cluster) (*kanidm.Client, error) {
		return kanidm.New(kanidm.Options{BaseURL: "https://idm.example.com", CAPath: ca, Token: token})
	}, cfg)
	win := ui.Config{Root: root}
	root.Window(&win)
	s := ui.NewSim(win, 1100, 760)
	root.Start(s.App())
	defer root.Close()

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

	wait("Session")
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
	s.Resize(1300, 760) // room for every column, so the names stay in view
	s.Frame()
	header, row := wait("Managed by"), wait("developers")
	s.Click(header.Rect.X+40, row.Rect.Y+4)
	s.Key(ui.KeyF2)
	s.Type("er")
	shot("managed-by")

	s.Key(ui.KeyEscape)
	s.Frame()

	s.Resize(1100, 760)
	click("Clients")
	wait("Team wiki")
	root.openClient("example", root.clients.all[0])
	wait("Client grafana")
	shot("oauth2-client")
	click("Scope maps")
	wait("operations@idm.example.com")
	shot("oauth2-scopes")
	click("Claim maps")
	wait("grafana_role")
	shot("oauth2-claims")
	click("Details")
	click("Preview token")
	wait("Simulated output")
	shot("oauth2-preview")
	for i := 0; i < 5 && s.Has("Client grafana"); i++ {
		s.Key(ui.KeyEscape)
		s.Frame()
	}

	// Fill the log by doing things: a mistyped password, a sign-in, a write
	// refused until write mode is entered, more writes and two refusals.
	logged := func(n int) {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); len(root.log.newest()) < n; s.Frame() {
			if time.Now().After(end) {
				t.Fatalf("%d events logged, want %d:\n%s", len(root.log.newest()), n, s.Dump())
			}
			time.Sleep(10 * time.Millisecond)
		}
		for range 10 {
			time.Sleep(10 * time.Millisecond)
			s.Frame()
		}
	}
	password := func(text string) {
		t.Helper()
		s.Type(text)
		s.Key(ui.KeyReturn)
		s.Frame()
	}
	write := func(what string, fn call) {
		root.run("example", what, true, fn, nil)
	}
	add := func(kind, name, attr, value string) call {
		return func(ctx context.Context, c *kanidm.Client) error { return c.AddAttr(ctx, kind, name, attr, value) }
	}
	root.signIn("Sign in", "", false, nil)
	s.Frame()
	password("mistyped")
	logged(1)
	password("correct")
	logged(2)
	write("Add to developers", add(kanidm.Group, "developers", "member", "erin@idm.example.com"))
	logged(3)
	wait("Password") // write mode is asked for, and the change tried again
	password("correct")
	logged(5)
	write("Add redirect URL to grafana", add(kanidm.OAuth2, "grafana", "oauth2_rs_origin", "https://grafana.example.com/oauth/callback"))
	logged(6)
	write("Set scope map on grafana", func(ctx context.Context, c *kanidm.Client) error {
		return c.SetScopeMap(ctx, "grafana", "operations", false, []string{"openid", "profile", "email"})
	})
	logged(7)
	write("Save erin", func(ctx context.Context, c *kanidm.Client) error {
		return c.SetAttr(ctx, kanidm.Person, "erin", "displayname", "Erin")
	})
	logged(8)
	write("Add to idm_high_privilege", add(kanidm.Group, "idm_high_privilege", "member", "frank@idm.example.com"))
	logged(9)
	s.Key(ui.KeyEscape)
	s.Frame()
	root.run("example", "Show secret", false, func(ctx context.Context, c *kanidm.Client) error {
		_, err := c.BasicSecret(ctx, "grafana")
		return err
	}, nil)
	logged(10)
	s.Key(ui.KeyEscape)
	s.Frame()
	s.Resize(1460, 760)
	click(logTitle)
	wait("Add to developers")
	time.Sleep(6 * time.Second) // let the toasts of the writes go
	shot("log")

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

	find("Session")
	find("Account expiry")
	snap("tui-overview")

	c.Click(find("Users"))
	find("svc-radius")
	snap("tui-users")

	c.Click(find("Groups"))
	find("wiki_editors")
	snap("tui-groups")

	c.Click(find("Clients"))
	find("Team wiki")
	root.openClient("example", root.clients.all[0])
	find("Client grafana")
	snap("tui-oauth2-client")
}

// exampleCert makes a self-signed certificate naming only idm.example.com.
func exampleCert(t *testing.T) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{Organization: []string{"Acme Co"}},
		DNSNames:              []string{"idm.example.com"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(365 * 24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

// proxyTo sends every HTTPS request to addr, so the client can dial the
// example host name. It works only before the process's first request, as
// net/http reads the proxy environment once.
func proxyTo(t *testing.T, addr string) {
	t.Helper()
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		up, err := net.Dial("tcp", addr)
		if err != nil {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		down, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			up.Close()
			return
		}
		io.WriteString(down, "HTTP/1.1 200 Connection established\r\n\r\n")
		go func() { io.Copy(up, down); up.Close() }()
		io.Copy(down, up)
		down.Close()
	}))
	t.Cleanup(proxy.Close)
	t.Setenv("HTTPS_PROXY", proxy.URL)
	t.Setenv("NO_PROXY", "")
}
