package app

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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

// signedInSim is a signed-in app against h, and a way to wait on it.
func signedInSim(t *testing.T, suffix string, h http.HandlerFunc) (*Root, *ui.Sim, func(string, func() bool)) {
	t.Helper()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/status":
			w.Write([]byte("true"))
		case "/v1/self":
			w.Write([]byte(`{"youare":{"attrs":{"uuid":["u0"],"spn":["admin@idm.example.com"]}}}`))
		default:
			h(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	cfg := &config.Config{Dir: dir, Path: filepath.Join(dir, "config.toml"), StateDir: t.TempDir(), Clusters: []config.Cluster{{Name: "test", URL: srv.URL + suffix}}}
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
				t.Fatalf("no %s:\n%s", what, s.Dump())
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	wait("session", func() bool { return s.Has("Signed in") })
	return root, s, wait
}

func TestClusterChangeForgetsHistory(t *testing.T) {
	tests := []struct {
		name   string
		suffix string // on the stored URL; saving the form trims it
		remove bool
		kept   int
	}{
		{"saved unchanged", "", false, 1},
		{"URL changed", "/", false, 0},
		{"removed", "", true, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root, s, wait := signedInSim(t, tt.suffix, func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("[]")) })
			root.history = []*change{{cluster: "test"}}
			button := "Save"
			if tt.remove {
				button = "Remove"
				root.removeCluster("test")
			} else {
				root.editCluster("test")
			}
			s.Frame()
			if err := s.Invoke(ui.RoleButton, button); err != nil {
				t.Fatal(err)
			}
			wait("the dialog to close", func() bool { _, ok := s.FindNode(ui.RoleButton, button); return !ok })
			if len(root.history) != tt.kept {
				t.Errorf("%d changes kept, want %d", len(root.history), tt.kept)
			}
		})
	}
}

// The cluster list is where clusters are edited, nodes as chips.
func TestEditClusters(t *testing.T) {
	root, s, wait := signedInSim(t, "", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("[]")) })
	button := func(name string) {
		t.Helper()
		s.Frame()
		if err := s.Invoke(ui.RoleButton, name); err != nil {
			t.Fatalf("%v:\n%s", err, s.Dump())
		}
		s.Frame()
	}
	root.editClusters()
	s.Frame()
	if err := s.ClickText("test"); err != nil {
		t.Fatal(err)
	}
	button("Edit")
	if err := s.ClickText("optional host names"); err != nil {
		t.Fatalf("%v:\n%s", err, s.Dump())
	}
	s.Type("one.example.com two.example.com")
	button("Save")
	wait("the node chips", func() bool { return s.Has("one") && s.Has("two") })
	want := []string{"https://one.example.com", "https://two.example.com"}
	if got := root.cfg.Clusters[0].Nodes; !slices.Equal(got, want) {
		t.Errorf("nodes %q, want %q", got, want)
	}
}

func TestShortName(t *testing.T) {
	for _, c := range []struct{ node, want string }{
		{"https://one.example.com", "one"},
		{"https://one.example.com:8443", "one:8443"},
		{"one", "one"},
		{"https://192.0.2.7:8443", "192.0.2.7:8443"},
		{"https://[2001:db8::7]", "[2001:db8::7]"},
	} {
		if got := shortName(c.node); got != c.want {
			t.Errorf("shortName(%q) = %q, want %q", c.node, got, c.want)
		}
	}
}

// Settings saves what is chosen and shows the theme at once.
func TestSettings(t *testing.T) {
	root, s, wait := signedInSim(t, "", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("[]")) })
	click := func(text string) {
		t.Helper()
		s.Frame()
		if err := s.ClickText(text); err != nil {
			t.Fatalf("%v:\n%s", err, s.Dump())
		}
		s.Frame()
	}
	for _, c := range []struct{ from, to, key string }{
		{"System (default)", "High Contrast", "high-contrast"},
		{"High Contrast", "Light", "light"},
		{"Light", "System (default)", ""},
	} {
		root.settings()
		s.Frame()
		if !s.Has(c.from) {
			t.Errorf("the theme box does not show %q", c.from)
		}
		// The first arrow is the theme box's; ClickText takes the last.
		texts := s.Texts()
		arrow := texts[slices.IndexFunc(texts, func(t ui.Seen) bool { return t.Text == "▼" })].Rect
		s.Click(arrow.X+arrow.W/2, arrow.Y+arrow.H/2)
		click(c.to)
		click("Save")
		wait("the theme", func() bool { return root.cfg.GUI.Theme == c.key })
		if got := root.app.Following(); got != (c.key == "") {
			t.Errorf("%s: following the OS is %v", c.to, got)
		}
		if got := root.app.HighContrast(); c.key != "" && got != (c.key == "high-contrast") {
			t.Errorf("%s: high contrast is %v", c.to, got)
		}
		saved, err := os.ReadFile(root.cfg.Path)
		if err != nil || strings.Contains(string(saved), "[gui]") != (c.key != "") {
			t.Errorf("%s: saved %v:\n%s", c.to, err, saved)
		}
	}
}

func TestGroupRenameAsks(t *testing.T) {
	var mu sync.Mutex
	var writes []string
	root, s, wait := signedInSim(t, "", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			b, _ := io.ReadAll(r.Body)
			mu.Lock()
			writes = append(writes, r.Method+" "+r.URL.Path+" "+string(b))
			mu.Unlock()
			w.Write([]byte("null"))
			return
		}
		if strings.HasSuffix(r.URL.Path, "/_attr/name") {
			w.Write([]byte(`["crew"]`))
			return
		}
		w.Write([]byte("[]"))
	})
	wrote := func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(writes)
	}
	root.newGroupDialog("test", kanidm.Entry{Attrs: kanidm.Attrs{"uuid": {"g1"}, "name": {"crew"}}}, nil)
	s.Frame()
	if err := s.ClickText("crew"); err != nil {
		t.Fatal(err)
	}
	s.Type("x")
	for _, answer := range []string{"Cancel", "Rename"} {
		if err := s.Invoke(ui.RoleButton, "Save"); err != nil {
			t.Fatal(err)
		}
		wait("the question", func() bool { _, ok := s.FindNode(ui.RoleButton, "Rename"); return ok })
		if got := wrote(); len(got) > 0 {
			t.Fatalf("wrote before the answer: %v", got)
		}
		if err := s.Invoke(ui.RoleButton, answer); err != nil {
			t.Fatal(err)
		}
		s.Frame()
	}
	wait("the rename", func() bool {
		return slices.ContainsFunc(wrote(), func(w string) bool { return strings.Contains(w, "/_attr/name") })
	})
}

// Undo of a claim or scope map writes to the name the client has by then, and
// keeps claim values that hold spaces whole.
func TestUndoMapsAfterRename(t *testing.T) {
	name, join, values, scopes := "wiki", ";", []string{"team lead", "writer"}, []string{"openid"}
	var writes []string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/v1/group/") {
			v := "g1"
			if strings.HasSuffix(r.URL.Path, "/name") {
				v = "team"
			}
			json.NewEncoder(w).Encode([]string{v})
			return
		}
		if r.Method == http.MethodGet {
			json.NewEncoder(w).Encode([]kanidm.Entry{{Attrs: kanidm.Attrs{
				"uuid": {"c1"}, "name": {name},
				claimMapAttr:          {`role:team@idm.example.com:` + join + `:"` + strings.Join(values, ",") + `"`},
				"oauth2_rs_scope_map": {`team@idm.example.com: {"` + strings.Join(scopes, `", "`) + `"}`},
			}}})
			return
		}
		b, _ := io.ReadAll(r.Body)
		writes = append(writes, r.Method+" "+r.URL.Path+" "+string(b))
		switch {
		case strings.HasSuffix(r.URL.Path, "/_claimmap/role/team"):
			json.Unmarshal(b, &values)
		case strings.Contains(r.URL.Path, "/_scopemap/"):
			json.Unmarshal(b, &scopes)
		}
		w.Write([]byte("null"))
	}))
	defer srv.Close()
	c, err := kanidm.New(kanidm.Options{BaseURL: srv.URL, Insecure: true})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	tests := []struct {
		name string
		do   reversible
		undo []string
	}{
		{"claim map", claimMapChange("c1", "role", "team", func(ctx context.Context, c *kanidm.Client) error {
			return c.SetClaimMap(ctx, name, "role", "team", []string{"reader"})
		}), []string{
			`POST /v1/oauth2/renamed/_claimmap/role/team ["team lead","writer"]`,
			`POST /v1/oauth2/renamed/_claimmap/role "array"`,
		}},
		{"scope map", scopeMapChange("c1", "team", false, func(ctx context.Context, c *kanidm.Client) error {
			return c.SetScopeMap(ctx, name, "team", false, []string{"email"})
		}), []string{`POST /v1/oauth2/renamed/_scopemap/team ["openid"]`}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			name = "wiki"
			back, err := tt.do(ctx, c)
			if err != nil || back == nil {
				t.Fatal("not undoable:", err)
			}
			name, writes = "renamed", nil
			if err := back(ctx, c); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(writes, tt.undo) {
				t.Errorf("undo wrote %q, want %q", writes, tt.undo)
			}
		})
	}
}

func TestSetTokenCaching(t *testing.T) {
	token := func(purpose string) string {
		enc := base64.RawURLEncoding.EncodeToString
		return enc([]byte(`{}`)) + "." + enc([]byte(`{"session_id":"s","purpose":`+purpose+`}`)) + ".sig"
	}
	until := func(d time.Duration) string {
		return `{"readwrite":{"expiry":` + strconv.FormatInt(time.Now().Add(d).Unix(), 10) + `}}`
	}
	tests := []struct {
		name   string
		token  string
		write  bool
		cached bool
	}{
		{"read-only", token(`"readonly"`), false, true},
		{"asked for write", token(`"readonly"`), true, false},
		{"can write now", token(until(time.Hour)), false, false},
		{"write window over", token(until(-time.Hour)), false, true},
		{"may re-authenticate", token(`{"readwrite":{"expiry":null}}`), false, true},
		{"not a session token", "opaque", false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fakeKeyring(t, nil)
			root, s, _ := signedInSim(t, "", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("[]")) })
			root.cache = newTokenCache(t.TempDir(), nil)
			root.setToken(tt.token, tt.write)
			s.Frame()
			if got, want := s.Has("Sign-in not saved"), !tt.write && !tt.cached; got != want {
				t.Errorf("notice shown = %v, want %v", got, want)
			}
			if got := root.cache.Get(root.cacheKey()) == tt.token; got != tt.cached {
				t.Errorf("cached = %v, want %v", got, tt.cached)
			}
		})
	}
}

func TestImageSize(t *testing.T) {
	for _, tt := range []struct {
		w, h  int
		large bool
	}{{1024, 1024, false}, {1025, 1, true}, {1, 1025, true}} {
		var b bytes.Buffer
		if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, tt.w, tt.h))); err != nil {
			t.Fatal(err)
		}
		if got := tooLarge(b.Bytes()); got != tt.large {
			t.Errorf("tooLarge(%dx%d) = %v", tt.w, tt.h, got)
		}
		if p := decodePreview(b.Bytes()); (p.img == nil) != tt.large {
			t.Errorf("decodePreview(%dx%d): %q", tt.w, tt.h, p.note)
		}
	}
}
