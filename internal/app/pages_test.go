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
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DemiCloud/DemiGlass/ui"
	"github.com/DemiCloud/kanidm-admin/internal/config"
	"github.com/DemiCloud/kanidm-admin/internal/kanidm"
)

// TestPages drives every tab and a dialog of each shape against a fake
// server. Set SIM_DIR to keep a picture of each step.
func TestPages(t *testing.T) {
	answers := map[string]string{
		"/status":  `true`,
		"/v1/self": `{"youare":{"attrs":{"uuid":["u0"],"spn":["admin@idm.example.com"]}}}`,
		"/v1/group": `[{"attrs":{"uuid":["g1"],"name":["developers"],"spn":["developers@idm.example.com"],"member":["ops@idm.example.com","alice@idm.example.com"]}},
			{"attrs":{"uuid":["g2"],"name":["ops"],"spn":["ops@idm.example.com"],"gidnumber":["70002"],"member":["bob@idm.example.com"]}},
			{"attrs":{"uuid":["00000000-0000-0000-0000-000000000001"],"name":["idm_admins"],"spn":["idm_admins@idm.example.com"],"memberof":["idm_high_privilege@idm.example.com"]}}]`,
		"/v1/group/g1/_attr/member": `["alice@idm.example.com","ops@idm.example.com"]`,
		"/v1/oauth2":                `[{"attrs":{"uuid":["c1"],"name":["wiki"],"displayname":["Team wiki"],"oauth2_rs_scope_map":["developers@idm.example.com: {\"openid\", \"email\"}"]}}]`,
		"/v1/person": `[{"attrs":{"uuid":["p1"],"name":["alice"],"displayname":["Alice"],"spn":["alice@idm.example.com"],"account_expire":["2020-01-02T00:00:00Z"],"directmemberof":["ops@idm.example.com"],"memberof":["ops@idm.example.com","developers@idm.example.com"]}},
			{"attrs":{"uuid":["p2"],"name":["erin"],"displayname":["Erin"],"spn":["erin@idm.example.com"],"gidnumber":["70001"],"loginshell":["/bin/zsh"]}}]`,
		"/v1/person/p1/_credential/_update_intent":   `{"token":"abcde-fghij-klmno-pqrst","expiry_time":1798761600}`,
		"/v1/recycle_bin":                            `[{"attrs":{"uuid":["d1"],"name":["carol"],"class":["person"]}}]`,
		"/v1/service_account":                        `[{"attrs":{"uuid":["s1"],"name":["backup"],"displayname":["Backup job"],"spn":["backup@idm.example.com"]}}]`,
		"/v1/person/p1/_credential/_status":          `{"creds":[{"uuid":"k1","type_":{"PasswordMfa":[["authenticator"],[],8]}}]}`,
		"/v1/person/p1/_attr/passkeys":               `["yubikey"]`,
		"/v1/person/p1/_attr/attested_passkeys":      `[]`,
		"/v1/service_account/s1/_credential/_status": `{"creds":[{"uuid":"k2","type_":"GeneratedPassword"}]}`,
		"/v1/person/p1/_attr/ssh_publickey":          `["laptop: ssh-ed25519 AAAAexample alice@example.com"]`,
		"/v1/person/p1/_certificate":                 `[{"attrs": {"certificate": ["ab\n-----BEGIN CERTIFICATE-----\nMIIBdTCCARugAwIBAgIUGuTSbRESbeR7FVGfL3GI/dbJ7HEwCgYIKoZIzj0EAwIw\nEDEOMAwGA1UEAwwFYWxpY2UwHhcNMjYxMjI0MDkwOTM3WhcNMjcwMTIzMDkwOTM3\nWjAQMQ4wDAYDVQQDDAVhbGljZTBZMBMGByqGSM49AgEGCCqGSM49AwEHA0IABDJR\n92nrdGcLgSiTbxLOkyYXUsL9le35CphGsEsHcTe13EgtIcWXU+AId5toMrCpXJyk\nHziFhY0GyCNlVx0/vJ+jUzBRMB0GA1UdDgQWBBRk91jhDaSCj2XC4YI5jE82nXHW\nyTAfBgNVHSMEGDAWgBRk91jhDaSCj2XC4YI5jE82nXHWyTAPBgNVHRMBAf8EBTAD\nAQH/MAoGCCqGSM49BAMCA0gAMEUCIQDjv7pGA2qBuMWcBXktA1uzcK68x2omBBW5\ncawxXAbYfgIgBZFe0hD+KRBAgsGSS71f+fLOIp70IUuRKlDyXrTfsN0=\n-----END CERTIFICATE-----\n"], "uuid": ["c1"]}}]`,
		"/v1/person/p1/_radius":                      `"abcde-radius"`,
		"/v1/service_account/s1/_api_token":          `[{"token_id":"t1","label":"nightly","issued_at":1700000000,"purpose":"readwrite"}]`,
	}
	var mu sync.Mutex
	var created, patched, added, described, expiryCleared, expirySet, unixRemoved string
	var joined []string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/v1/group" {
			b, _ := io.ReadAll(r.Body)
			mu.Lock()
			created = string(b)
			mu.Unlock()
		}
		if r.Method == http.MethodPost && r.URL.Path == "/v1/group/g1/_attr/member" {
			b, _ := io.ReadAll(r.Body)
			mu.Lock()
			added = string(b)
			mu.Unlock()
			r.Body = io.NopCloser(strings.NewReader(string(b)))
		}
		if r.Method == http.MethodPatch && r.URL.Path == "/v1/person/p1" {
			b, _ := io.ReadAll(r.Body)
			mu.Lock()
			patched = string(b)
			mu.Unlock()
		}
		if r.Method == http.MethodDelete && r.URL.Path == "/v1/person/p1/_attr/account_expire" {
			mu.Lock()
			expiryCleared = r.Method
			mu.Unlock()
		}
		if r.Method != http.MethodGet && r.Method != http.MethodDelete && r.URL.Path == "/v1/person/p1/_attr/account_expire" {
			b, _ := io.ReadAll(r.Body)
			mu.Lock()
			expirySet = string(b)
			mu.Unlock()
		}
		if r.URL.Path == "/v1/raw/modify" {
			mu.Lock()
			unixRemoved = r.URL.Path
			mu.Unlock()
		}
		if r.URL.Path == "/v1/group/g1/_attr/description" && r.Method != http.MethodGet {
			b, _ := io.ReadAll(r.Body)
			mu.Lock()
			described = string(b)
			mu.Unlock()
		}
		if r.Method == http.MethodPost && (r.URL.Path == "/v1/group/g1/_attr/member" || r.URL.Path == "/v1/group/00000000-0000-0000-0000-000000000001/_attr/member") {
			b, _ := io.ReadAll(r.Body)
			mu.Lock()
			joined = append(joined, r.URL.Path+" "+string(b))
			mu.Unlock()
		}
		body, ok := answers[r.URL.Path]
		if !ok && r.Method == http.MethodGet {
			body = attrFrom(answers, r.URL.Path)
		}
		mu.Lock()
		if unixRemoved != "" && r.URL.Path == "/v1/person" {
			body = strings.Replace(body, `"gidnumber":["70001"],"loginshell":["/bin/zsh"]`, `"loginshell":[]`, 1)
		}
		mu.Unlock()
		w.Write([]byte(body))
	}))
	defer srv.Close()

	cfg := &config.Config{Dir: t.TempDir(), StateDir: t.TempDir(), Clusters: []config.Cluster{{Name: "test", URL: srv.URL}}}
	root := New(func(cl config.Cluster) (*kanidm.Client, error) {
		return kanidm.New(kanidm.Options{BaseURL: cl.URL, Token: "t", Insecure: true})
	}, cfg)
	root.Insecure = true
	cfgWin := ui.Config{Root: root}
	root.Window(&cfgWin)
	s := ui.NewSim(cfgWin, 1000, 700)
	root.Start(s.App())
	s.Frame()

	wait := func(text string) {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); !s.Has(text); s.Frame() {
			if time.Now().After(end) {
				t.Fatalf("never saw %q:\n%s", text, s.Dump())
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	// tab picks a tab: its title is the first such text on screen.
	tab := func(title string) {
		t.Helper()
		m := regexp.MustCompile(`"` + title + `"@(\d+),(\d+)`).FindStringSubmatch(s.Dump())
		if m == nil {
			t.Fatalf("no tab %q in %s", title, s.Dump())
		}
		x, _ := strconv.Atoi(m[1])
		y, _ := strconv.Atoi(m[2])
		s.Click(int32(x)+4, int32(y)+4)
	}
	click := func(text string) {
		t.Helper()
		wait(text)
		if err := s.ClickText(text); err != nil {
			t.Fatal(err)
		}
	}
	// clickLast clicks the last such text, which is the one in the top dialog.
	clickLast := func(text string) {
		t.Helper()
		wait(text)
		all := regexp.MustCompile(`"`+regexp.QuoteMeta(text)+`"@(\d+),(\d+)`).FindAllStringSubmatch(s.Dump(), -1)
		if all == nil {
			t.Fatalf("no %q in %s", text, s.Dump())
		}
		x, _ := strconv.Atoi(all[len(all)-1][1])
		y, _ := strconv.Atoi(all[len(all)-1][2])
		s.Click(int32(x)+4, int32(y)+4)
		s.Frame()
	}
	shot := func(name string) {
		t.Helper()
		if dir := os.Getenv("SIM_DIR"); dir != "" {
			if err := s.PNG(filepath.Join(dir, name+".png")); err != nil {
				t.Fatal(err)
			}
		}
	}

	wait("Session")
	wait("admin@idm.example.com")
	wait("Online")
	wait(insecureWarning)
	wait("Not verified")
	wait("Account expiry")
	wait("expired")
	shot("overview")

	var opened string
	open, can := openURL, canOpen
	openURL, canOpen = func(u string) error { opened = u; return nil }, func() bool { return true }
	defer func() { openURL, canOpen = open, can }()
	s.Frame()
	link, ok := s.FindNode(ui.RoleLink, srv.URL)
	if !ok {
		t.Fatalf("no cluster URL link:\n%s", s.Tree())
	}
	s.Click(link.R.X+link.R.W/2, link.R.Y+link.R.H/2)
	s.Frame()
	if opened != srv.URL {
		t.Fatalf("clicking the URL opened %q", opened)
	}

	tab("Groups")
	wait("2 of 2") // the built-in group is hidden
	click("View")
	click("Show built-in entries")
	wait("3 of 3")
	wait("idm_admins")
	wait("Yes") // marked as privileged
	click("View")
	click("Columns")
	wait("UUID")
	shot("columns")
	click("UUID")
	wait("00000000-0000-0000-0000-000000000001")
	click("developers")
	shot("groups")
	click("Edit")
	click("Open")
	wait("Group developers")
	shot("groupdetails")
	posixTabbed := func() bool {
		_, ok := s.FindNode(ui.RoleTab, "POSIX")
		return ok
	}
	invoke := func(role ui.Role, name string) {
		t.Helper()
		if err := s.Invoke(role, name); err != nil {
			t.Fatal(err)
		}
	}
	if posixTabbed() {
		t.Error("a POSIX tab without POSIX")
	}
	invoke(ui.RoleSwitch, "POSIX")
	invoke(ui.RoleTab, "POSIX")
	wait("GID number")
	wait("Save")
	shot("grouposix")
	invoke(ui.RoleTab, "Details")
	invoke(ui.RoleSwitch, "POSIX")
	if posixTabbed() {
		t.Error("the POSIX tab stayed")
	}
	s.Key(ui.KeyTab)
	s.Type("builds things")
	click("Save") // stays open
	for end := time.Now().Add(5 * time.Second); ; s.Frame() {
		mu.Lock()
		got := described
		mu.Unlock()
		if got != "" {
			if want := `["builds things"]`; got != want {
				t.Errorf("description %s, want %s", got, want)
			}
			break
		}
		if time.Now().After(end) {
			t.Fatalf("description never saved:\n%s", s.Dump())
		}
		time.Sleep(10 * time.Millisecond)
	}
	s.Key(ui.KeyTab, "ctrl")
	wait("alice@idm.example.com")
	shot("members")
	click("Add Member")
	wait("Add a member to developers")
	wait("type to filter")
	s.Type("idm")
	wait("idm_admins")
	shot("memberpick")
	s.Key(ui.KeyReturn)
	s.Frame()
	click("Add")
	for end := time.Now().Add(5 * time.Second); ; s.Frame() {
		mu.Lock()
		got := added
		mu.Unlock()
		if got != "" {
			if want := `["idm_admins"]`; got != want {
				t.Errorf("added %s, want %s", got, want)
			}
			break
		}
		if time.Now().After(end) {
			t.Fatalf("member never added:\n%s", s.Dump())
		}
		time.Sleep(10 * time.Millisecond)
	}
	s.Key(ui.KeyTab, "ctrl")
	s.Frame()
	shot("policy")
	label, ok := s.Find("Minimum credential") // other drop-downs read "(unset)" too
	if !ok {
		t.Fatal("no minimum credential field")
	}
	s.Click(label.Rect.X+200, label.Rect.Y+label.Rect.H/2)
	wait("attested_passkey")
	shot("policydrop")
	s.Key(ui.KeyEscape)
	s.Frame()
	s.Key(ui.KeyTab, "ctrl")
	wait("Attribute")
	shot("attributes")
	click("Close")
	s.Key(ui.KeyEscape)
	s.Frame()
	click("ops")
	click("Edit")
	click("Open")
	wait("Group ops")
	invoke(ui.RoleSwitch, "POSIX")
	clickLast("Save")
	wait("Remove POSIX from ops on test?")
	clickLast("Cancel")
	s.Frame()
	if !posixTabbed() {
		t.Errorf("no POSIX tab after Cancel:\n%s", s.Tree())
	}
	mu.Lock()
	if unixRemoved != "" {
		t.Errorf("POSIX removed without confirmation: %s", unixRemoved)
	}
	mu.Unlock()
	clickLast("Close")
	click("View")
	click("Group tree")
	wait("developers")
	shot("tree")

	click("Edit")
	click("New")
	click("Group")
	wait("unset: server default") // opens once the names are loaded
	shot("newgroup")
	s.Type("testers")
	click("Create")
	for end := time.Now().Add(5 * time.Second); ; s.Frame() {
		mu.Lock()
		got := created
		mu.Unlock()
		if got != "" {
			if want := `{"attrs":{"name":["testers"]}}`; got != want {
				t.Errorf("created %s, want %s", got, want)
			}
			break
		}
		if time.Now().After(end) {
			t.Fatalf("group never created:\n%s", s.Dump())
		}
		time.Sleep(10 * time.Millisecond)
	}

	tab("Clients")
	click("wiki")
	shot("clients")
	click("Edit")
	click("Open")
	wait("Display name")
	shot("clientdetails")
	if err := s.Invoke(ui.RoleTab, "Scope maps"); err != nil {
		t.Fatal(err)
	}
	wait("openid") // each scope is its own chip
	wait("email")
	shot("scopemaps")
	click("Close")

	tab("Users")
	click("alice") // a rename asks first
	s.Key(ui.KeyF2)
	s.Type("alicia")
	s.Key(ui.KeyReturn)
	wait("Rename alice to alicia on test?")
	mu.Lock()
	if patched != "" {
		t.Errorf("renamed without confirmation: %s", patched)
	}
	mu.Unlock()
	shot("rename")
	s.Key(ui.KeyEscape)
	s.Frame()

	click("Alice") // then F2 edits the cell in place
	s.Key(ui.KeyF2)
	s.Type("Alice Liddell")
	shot("celledit")
	s.Key(ui.KeyReturn)
	for end := time.Now().Add(5 * time.Second); ; s.Frame() {
		mu.Lock()
		got := patched
		mu.Unlock()
		if got != "" {
			if want := `{"attrs":{"displayname":["Alice Liddell"]}}`; got != want {
				t.Errorf("patched %s, want %s", got, want)
			}
			break
		}
		if time.Now().After(end) {
			t.Fatalf("cell never saved:\n%s", s.Dump())
		}
		time.Sleep(10 * time.Millisecond)
	}
	// The fake server keeps no state, so there is nothing to undo: add one.
	root.history = append(root.history, &change{cluster: "test", what: "Save alice"})
	s.Key(ui.KeyZ, "ctrl")
	wait(`Undo "Save alice" on test?`)
	s.Key(ui.KeyEscape)
	s.Frame()
	tab("No") // alice's POSIX cell is a drop-down, and enabling asks first
	s.Key(ui.KeyF2)
	s.Frame()
	shot("posixdrop")
	click("Yes")
	wait("Enable POSIX for alice on test?")
	shot("posixconfirm")
	s.Key(ui.KeyEscape)
	s.Frame()

	spn := func() { click("alice@idm.example.com") }
	spn() // a read-only cell: neither a second click nor Enter opens anything
	spn()
	s.Key(ui.KeyReturn)
	s.Frame()
	if s.Has("Cancel") || s.Has("Close") {
		t.Errorf("a read-only cell opened a popup:\n%s", s.Dump())
	}
	shot("readonly")

	// received waits for the server to have been sent something.
	received := func(what string, v *string) string {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); ; s.Frame() {
			mu.Lock()
			got := *v
			mu.Unlock()
			if got != "" {
				return got
			}
			if time.Now().After(end) {
				t.Fatalf("%s never sent:\n%s", what, s.Dump())
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	mu.Lock()
	patched = ""
	mu.Unlock()
	click("alice")
	click("Edit")
	click("Open")
	wait("Person alice")
	shot("persondetails")
	// Off and on again keeps the day, so the time of day is not rewritten.
	invoke(ui.RoleSwitch, "Expires")
	shot("expiryoff")
	invoke(ui.RoleSwitch, "Expires")
	invoke(ui.RoleSwitch, "Valid from")
	clickLast("Save")
	wait("Choose a date for Valid from")
	shot("nodate")
	clickLast("OK")
	invoke(ui.RoleSwitch, "Valid from")
	s.Key(ui.KeyTab) // wherever focus is, the name field is clicked next
	clickLast("Alice")
	s.Key(ui.KeyA, "ctrl")
	s.Type("Alice L")
	clickLast("Save")
	if got, want := received("detail", &patched), `{"attrs":{"displayname":["Alice L"]}}`; got != want {
		t.Errorf("patched %s, want %s", got, want)
	}
	for range 10 {
		time.Sleep(10 * time.Millisecond)
		s.Frame()
	}
	mu.Lock()
	if expirySet != "" || expiryCleared != "" {
		t.Errorf("an unchanged date was written: %q %q", expirySet, expiryCleared)
	}
	mu.Unlock()

	// A typed day is saved by a click on Save, with nothing else first.
	date := func() {
		t.Helper()
		for _, n := range s.Nodes() {
			if n.Role == ui.RoleEdit && strings.HasPrefix(n.Value, "20") && len(n.Value) == 10 {
				s.Click(n.R.X+4, n.R.Y+4)
				return
			}
		}
		t.Fatalf("no date:\n%s", s.Tree())
	}
	// Text that is no date is refused, not replaced by the day before.
	date()
	s.Type("20301399")
	s.Key(ui.KeyReturn)
	clickLast("Save")
	wait("is not a date")
	shot("baddate")
	clickLast("OK")
	s.Frame()

	date()
	shot("calendar")
	s.Type("20300115")
	s.Key(ui.KeyReturn)
	clickLast("Save")
	day := time.Date(2030, 1, 15, 0, 0, 0, 0, time.Local).Format(time.RFC3339)
	if got, want := received("new expiry", &expirySet), `["`+day+`"]`; got != want {
		t.Errorf("expiry %s, want %s", got, want)
	}
	s.Frame()

	invoke(ui.RoleSwitch, "Expires")
	clickLast("Save")
	wait("never expires")
	shot("clearexpiry")
	mu.Lock()
	if expiryCleared != "" {
		t.Error("expiry cleared without confirmation")
	}
	mu.Unlock()
	clickLast("Save")
	received("clearing the expiry", &expiryCleared)
	s.Frame()

	s.Key(ui.KeyTab, "ctrl")
	wait("via ops")
	shot("persongroups")
	// Several groups at once, each picked by typing.
	click("Add to Group")
	wait("Add alice to groups")
	s.Type("devel")
	s.Key(ui.KeyReturn)
	s.Type("idm")
	s.Key(ui.KeyReturn)
	s.Key(ui.KeyEscape) // closes the list, not the dialog
	s.Frame()
	shot("addgroups")
	mu.Lock()
	joined = nil
	mu.Unlock()
	clickLast("Add")
	for end := time.Now().Add(5 * time.Second); ; s.Frame() {
		mu.Lock()
		got := slices.Clone(joined)
		mu.Unlock()
		if len(got) == 2 {
			want := []string{`/v1/group/g1/_attr/member ["p1"]`, `/v1/group/00000000-0000-0000-0000-000000000001/_attr/member ["p1"]`}
			if !slices.Equal(got, want) {
				t.Errorf("joined %q, want %q", got, want)
			}
			break
		}
		if time.Now().After(end) {
			t.Fatalf("groups never joined: %q\n%s", got, s.Dump())
		}
		time.Sleep(10 * time.Millisecond)
	}
	s.Frame()
	s.Key(ui.KeyTab, "ctrl")
	wait("Generate Reset Link")
	wait("8 unused")
	wait("authenticator")
	wait("yubikey")
	shot("credentials")
	s.Key(ui.KeyTab, "ctrl")
	wait("laptop")
	shot("sshkeys")
	s.Key(ui.KeyTab, "ctrl")
	wait("CN=alice")
	shot("certificates")
	s.Key(ui.KeyTab, "ctrl")
	wait("A RADIUS secret is set.")
	shot("radius")
	click("Show secret")
	wait("RADIUS secret of alice")
	wait("abcde-radius")
	shot("radiussecret")
	clickLast("Close")
	click("Regenerate")
	wait("Regenerate RADIUS secret")
	clickLast("Cancel")
	s.Frame()
	s.Key(ui.KeyTab, "ctrl")
	wait("Attribute")
	shot("personattributes")
	clickLast("Close")

	s.Key(ui.KeyEscape) // lets go of Ctrl, which would add to the selection
	s.Frame()
	click("backup")
	click("Edit")
	click("Open")
	wait("Service account backup")
	wait("Managed by")
	shot("servicedetails")
	s.Key(ui.KeyTab, "ctrl")
	s.Frame()
	s.Key(ui.KeyTab, "ctrl")
	wait("nightly")
	click("Add API Token")
	wait("New API token")
	s.Type("ci")
	invoke(ui.RoleSwitch, "Expires")
	shot("newtoken")
	clickLast("Create")
	wait("Choose a date for Expires")
	clickLast("Cancel")
	wait("Generated")
	shot("servicecredentials")
	clickLast("Close")
	s.Key(ui.KeyEscape)
	s.Frame()

	click("erin")
	click("Edit")
	click("Open")
	wait("Person erin")
	if !posixTabbed() {
		t.Fatalf("no POSIX tab:\n%s", s.Tree())
	}
	invoke(ui.RoleTab, "POSIX")
	wait("Login shell")
	wait("POSIX password")
	shot("posixtab")
	invoke(ui.RoleTab, "All attributes")
	wait("Attribute")
	invoke(ui.RoleTab, "Details")
	invoke(ui.RoleSwitch, "POSIX")
	if posixTabbed() {
		t.Error("the POSIX tab stayed")
	}
	// Cancelling the removal leaves the account and the dialog as they were.
	clickLast("Save")
	wait("Remove POSIX from erin on test?")
	shot("posixremove")
	clickLast("Cancel")
	s.Frame()
	if !posixTabbed() {
		t.Errorf("no POSIX tab after Cancel:\n%s", s.Tree())
	}
	mu.Lock()
	if unixRemoved != "" {
		t.Errorf("POSIX removed without confirmation: %s", unixRemoved)
	}
	mu.Unlock()
	// Confirmed, the switch goes off with the reload.
	invoke(ui.RoleSwitch, "POSIX")
	clickLast("Save")
	wait("Remove POSIX from erin on test?")
	clickLast("Remove")
	received("POSIX removal", &unixRemoved)
	for end := time.Now().Add(5 * time.Second); posixTabbed(); s.Frame() {
		if time.Now().After(end) {
			t.Fatalf("the POSIX tab stayed after removal:\n%s", s.Tree())
		}
		time.Sleep(10 * time.Millisecond)
	}
	clickLast("Close")
	s.Key(ui.KeyEscape)
	s.Frame()

	click("alice")
	click("Edit")
	click("Generate Reset Link")
	click("Create")
	wait("Copy link")
	s.Frame() // the dialog takes the QR code's size from the frame before
	if s.Has("Enlarge the window") {
		t.Errorf("no room for the QR code:\n%s", s.Dump())
	}
	shot("resetlink")
	click("Close")

	tab("Recycle bin")
	click("carol")
	click("Edit")
	click("Details")
	shot("details")
	click("Close")
	shot("recycle")
	tab("Overview")
	wait("Session")

	click("View")
	shot("viewmenu")
	s.Key(ui.KeyEscape)
	click("Settings")
	click("Edit clusters…")
	wait("Add Cluster")
	shot("clusters")
	click("Add Cluster")
	wait("Nodes")
	shot("addcluster")
	click("Cancel")
	click("Close")
	click("Settings")
	shot("settingsmenu")
	click("Settings…")
	wait("Keep me signed in")
	shot("settings")
	click("Cancel")
	click("Help")
	click("Connection status")
	wait("Answering")
	shot("status")
	click("OK")
	tab("Overview")
	wait("Session")
	wait("OAuth2 clients")
	shot("overview")

	// The window size, tab, View choices and shown column come back.
	s.Resize(1200, 800)
	tab("Groups")
	s.Close() // saves, as closing the window does
	again := New(root.connect, cfg)
	win := ui.Config{Root: again}
	again.Window(&win)
	if s := win.State; s.Width != 1200 || s.Height != 800 {
		t.Errorf("window size %dx%d, want 1200x800", s.Width, s.Height)
	}
	again.Start(ui.NewSim(win, 1000, 700).App())
	if got := again.tabs.Titles[again.tabs.Selected]; got != "Groups" {
		t.Errorf("tab %q, want Groups", got)
	}
	if !again.prefs.BuiltIns || !again.prefs.GroupTree || !again.prefs.ServiceAccounts {
		t.Errorf("view not restored: %+v", again.prefs)
	}
	for _, c := range again.groups.table.Columns {
		if c.Title == "UUID" && c.Hidden {
			t.Error("shown column is hidden again")
		}
	}
}

func TestPosixTab(t *testing.T) {
	for _, tc := range []struct {
		name     string
		from     string // the current tab
		on       bool
		had      bool
		titles   string
		now      string
		switched bool
	}{
		{"added", "Details", true, false, "Details,Groups,POSIX,All", "Details", false},
		{"added before the current", "All", true, false, "Details,Groups,POSIX,All", "All", false},
		{"already there", "POSIX", true, true, "Details,Groups,POSIX,All", "POSIX", false},
		{"removed after the current", "Groups", false, true, "Details,Groups,All", "Groups", false},
		{"removed before the current", "All", false, true, "Details,Groups,All", "All", false},
		{"removed while current", "POSIX", false, true, "Details,Groups,All", "Details", true},
		{"never there", "Groups", false, false, "Details,Groups,All", "Groups", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tabs := ui.Tabs{Titles: []string{"Details", "Groups", "All"}, Pages: make([]ui.View, 3)}
			if tc.had {
				posixTab(&tabs, true, nil)
			}
			tabs.Selected = slices.Index(tabs.Titles, tc.from)
			switched := posixTab(&tabs, tc.on, nil)
			if got := strings.Join(tabs.Titles, ","); got != tc.titles || len(tabs.Pages) != len(tabs.Titles) {
				t.Errorf("titles %s with %d pages, want %s", got, len(tabs.Pages), tc.titles)
			}
			if got := tabs.Titles[tabs.Selected]; got != tc.now || switched != tc.switched {
				t.Errorf("on %s (switched %v), want %s (%v)", got, switched, tc.now, tc.switched)
			}
		})
	}
}
