package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/DemiCloud/DemiBase/secret"
	"github.com/DemiCloud/DemiGlass/ui"
	"github.com/DemiCloud/kanidm-admin/internal/config"
	"github.com/DemiCloud/kanidm-admin/internal/kanidm"
)

// TestMain keeps every test off the real keyring; fakeKeyring gives one.
func TestMain(m *testing.M) {
	openKeyring = func(string) (secretStore, error) { return nil, secret.ErrUnavailable }
	os.Exit(m.Run())
}

const planted = "s3cretvalue"

var plantedJWT = "eyJhbGciOiJFUzI1NiJ9." + planted + planted + "." + planted

func TestLogErrorsCarryNothingSent(t *testing.T) {
	address := "https://alice:" + planted + "@idm.example.com/v1/x?token=" + planted
	tests := []struct {
		name string
		err  error
		want string
	}{
		{"server code", &kanidm.Error{Status: 403, Body: `"accessdenied"`}, "HTTP 403: accessdenied"},
		{"server object", &kanidm.Error{Status: 400, Body: `{"invalidattribute":"` + planted + `"}`}, "HTTP 400: invalidattribute"},
		{"server text", &kanidm.Error{Status: 500, Body: "bad password " + planted}, "HTTP 500"},
		{"redirect", &kanidm.Error{Status: 302, Body: "redirect to " + address}, "HTTP 302: redirect not followed"},
		{"transport", &url.Error{Op: "Get", URL: address, Err: errors.New(planted)}, "request failed"},
		{"refused", &url.Error{Op: "Get", URL: address, Err: syscall.ECONNREFUSED}, "connection refused"},
		{"closed", &url.Error{Op: "Post", URL: address, Err: io.EOF}, "connection closed"},
		{"file", &os.PathError{Op: "open", Path: "/home/" + planted, Err: syscall.ENOENT}, "file error: no such file"},
		{"denied", deniedError(planted), "sign-in denied"},
		{"unsupported", fmt.Errorf("unsupported credential: %s", planted), "failed"},
		{"unknown write", fmt.Errorf("%w: %s", kanidm.ErrUnknown, planted), "failed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			text, _, outcome := describe(tt.err)
			if !strings.HasPrefix(text, tt.want) {
				t.Errorf("describe = %q, want %q", text, tt.want)
			}
			if strings.Contains(text, planted) {
				t.Errorf("secret in %q", text)
			}
			if (outcome == outcomeUnknown) != errors.Is(tt.err, kanidm.ErrUnknown) {
				t.Errorf("outcome %q", outcome)
			}
		})
	}
}

func TestLogPaths(t *testing.T) {
	const id = "00000000-0000-4000-8000-000000000001"
	tests := []struct{ path, clean, shape, name, uuid string }{
		{"/v1/person/alice", "/v1/person/alice", "/v1/person/{id}", "alice", ""},
		{"/v1/group/" + id + "/_attr/member", "/v1/group/" + id + "/_attr/member", "/v1/group/{id}/_attr/member", "", id},
		{"/v1/person/alice/_ssh_pubkeys/" + planted, "/v1/person/alice/_ssh_pubkeys/{tag}", "/v1/person/{id}/_ssh_pubkeys/{id}", "alice", ""},
		{"/v1/account/" + plantedJWT, "/v1/account/{redacted}", "/v1/account/{id}", "", ""},
		{"/v1/person/alice?token=" + planted, "/v1/person/alice", "/v1/person/{id}", "alice", ""},
		{"/v1/oauth2/_basic", "/v1/oauth2/_basic", "/v1/oauth2/_basic", "", ""},
		{"/v1/oauth2/grafana/_scopemap/admins", "/v1/oauth2/grafana/_scopemap/admins", "/v1/oauth2/{id}/_scopemap/{id}", "grafana", ""},
		{"/v1/group/person", "/v1/group/person", "/v1/group/{id}", "person", ""},
		{"/v1/oauth2/grafana/_claimmap/role/status", "/v1/oauth2/grafana/_claimmap/role/status", "/v1/oauth2/{id}/_claimmap/{id}/{id}", "grafana", ""},
	}
	for _, tt := range tests {
		clean := cleanPath(tt.path)
		name, uuid := object(tt.path)
		if clean != tt.clean || pathShape(clean) != tt.shape || name != tt.name || uuid != tt.uuid {
			t.Errorf("%s: clean %q, shape %q, object %q %q", tt.path, clean, pathShape(clean), name, uuid)
		}
	}
}

// logRoot is a root signed in to a server that fails what its handler says.
func logRoot(t *testing.T, stateDir string, h http.HandlerFunc) (*Root, *ui.Sim) {
	t.Helper()
	srv := httptest.NewTLSServer(h)
	t.Cleanup(srv.Close)
	cfg := &config.Config{Dir: t.TempDir(), StateDir: stateDir, Clusters: []config.Cluster{{Name: "test", URL: srv.URL}}}
	root := New(func(cl config.Cluster) (*kanidm.Client, error) {
		return kanidm.New(kanidm.Options{BaseURL: cl.URL, Token: "t", Insecure: true})
	}, cfg)
	root.Version = "1.0.0"
	win := ui.Config{Root: root}
	root.Window(&win)
	s := ui.NewSim(win, 1000, 700)
	root.Start(s.App())
	t.Cleanup(root.Close)
	waitFor(t, s, func() bool {
		root.mu.Lock()
		defer root.mu.Unlock()
		return root.who != ""
	})
	return root, s
}

func waitFor(t *testing.T, s *ui.Sim, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		s.Frame()
		if ok() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out\n" + s.Dump())
		}
	}
}

func logServer(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-KANIDM-VERSION", "1.5.0")
	switch {
	case r.URL.Path == "/status":
		io.WriteString(w, "true")
	case r.URL.Path == "/v1/self":
		io.WriteString(w, `{"youare":{"attrs":{"spn":["admin@idm.example.com"],"name":["admin"],"uuid":["u"]}}}`)
	case r.Method == http.MethodDelete:
		w.WriteHeader(http.StatusOK)
	case r.Method != http.MethodGet:
		body, _ := io.ReadAll(r.Body)
		w.WriteHeader(http.StatusBadRequest)
		w.Write(body) // echoes what was sent
	default:
		io.WriteString(w, "[]")
	}
}

func TestLogRecords(t *testing.T) {
	root, s := logRoot(t, t.TempDir(), logServer)
	events := func() []logEvent { return root.log.newest() }
	if n := len(events()); n != 0 {
		t.Fatalf("%d events after reads only: %+v", n, events())
	}
	root.run("test", "Delete alice", true, func(ctx context.Context, c *kanidm.Client) error {
		return c.Delete(ctx, kanidm.Person, "alice")
	}, nil)
	waitFor(t, s, func() bool { return len(events()) == 1 })
	root.run("test", "Set password", true, func(ctx context.Context, c *kanidm.Client) error {
		return c.SetAttr(ctx, kanidm.Person, "bob", "displayname", planted)
	}, nil)
	waitFor(t, s, func() bool { return len(events()) == 2 })
	root.run("test", "Save file", false, func(context.Context, *kanidm.Client) error {
		return &os.PathError{Op: "open", Path: "/home/" + planted, Err: syscall.EACCES}
	}, nil)
	waitFor(t, s, func() bool { return len(events()) == 3 })

	all := events()
	ok, refused, local := all[2], all[1], all[0]
	if ok.Outcome != outcomeOK || ok.Level != "info" || ok.Method != "DELETE" || ok.Name != "alice" ||
		ok.Operation != "Delete alice" || ok.Cluster != "test" || ok.Account != "admin@idm.example.com" ||
		ok.ServerVersion != "1.5.0" || ok.AppVersion != "1.0.0" || ok.Status != 200 {
		t.Errorf("write: %+v", ok)
	}
	if refused.Outcome != outcomeRefused || refused.Level != "warn" || refused.Status != 400 || refused.Name != "bob" {
		t.Errorf("refused: %+v", refused)
	}
	if local.Outcome != outcomeFailed || local.Operation != "Save file" {
		t.Errorf("local: %+v", local)
	}
	data, _ := json.Marshal(all)
	if bytes.Contains(data, []byte(planted)) {
		t.Errorf("secret in %s", data)
	}

	report := root.diagnosticReport("window")
	for _, private := range []string{"alice", "bob", "admin", "test", "example.com", "127.0.0.1", planted} {
		if strings.Contains(report, private) {
			t.Errorf("%q in report:\n%s", private, report)
		}
	}
	for _, want := range []string{"Server version: 1.5.0", "Keyring: unavailable", "/v1/person/{id}/_attr/displayname"} {
		if !strings.Contains(report, want) {
			t.Errorf("no %q in report:\n%s", want, report)
		}
	}
}

func TestLogTab(t *testing.T) {
	root, s := logRoot(t, t.TempDir(), logServer)
	root.log.add(logEvent{Level: "info", Operation: "Delete alice", Outcome: outcomeOK})
	for i, title := range root.tabs.Titles {
		if title == logTitle {
			root.tabs.Select(i)
		}
	}
	s.Frame()
	for _, want := range []string{logNotice, "Delete alice", "Kept in memory only."} {
		if !s.Has(want) {
			t.Fatalf("no %q\n%s", want, s.Dump())
		}
	}
	s.ClickText("Delete alice")
	s.Key(ui.KeyReturn)
	s.Frame()
	if !s.Has("Application log event") || !s.Has("Copy") {
		t.Fatalf("no event dialog\n%s", s.Dump())
	}
	s.Key(ui.KeyEscape)
	s.Frame()

	path := filepath.Join(t.TempDir(), "log.json")
	root.logs.write(path)
	var out []logEvent
	waitFor(t, s, func() bool {
		data, err := os.ReadFile(path)
		return err == nil && json.Unmarshal(data, &out) == nil
	})
	if len(out) != 1 || out[0].Operation != "Delete alice" {
		t.Errorf("export: %+v", out)
	}
}

func TestLogPersistence(t *testing.T) {
	tests := []struct {
		name    string
		keyring error
		storage logStorage
		reload  int
	}{
		{"keyring", nil, logKept, logLimit},
		{"no keyring", secret.ErrUnavailable, logMemory, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fakeKeyring(t, tt.keyring)
			dir := t.TempDir()
			first := &appLog{}
			first.start(dir)
			for i := range logLimit + 5 {
				first.add(logEvent{Operation: fmt.Sprint(i), Outcome: outcomeOK})
			}
			first.flush()
			if _, storage := first.state(); storage != tt.storage {
				t.Errorf("storage %d", storage)
			}
			again := &appLog{}
			again.start(dir)
			again.flush() // waits for the file to be read
			got := again.newest()
			if len(got) != tt.reload {
				t.Fatalf("%d events read back, want %d", len(got), tt.reload)
			}
			if len(got) > 0 && got[0].Operation != fmt.Sprint(logLimit+4) {
				t.Errorf("newest is %q", got[0].Operation)
			}
			again.clear()
			again.flush()
			third := &appLog{}
			third.start(dir)
			third.flush()
			if n := len(third.newest()); n != 0 {
				t.Errorf("%d events after clear", n)
			}
			// The fake keyring holds values itself: nothing may be on disk.
			if files, _ := os.ReadDir(dir); len(files) != 0 {
				t.Errorf("files written: %v", files)
			}
		})
	}
}

func TestLogSignIn(t *testing.T) {
	refused := &kanidm.Error{Status: 401, Body: planted}
	tests := []struct {
		name, user, account, outcome string
		err                          error
	}{
		{"accepted", "alice", "alice", outcomeOK, nil},
		{"wrong password", "alice", "alice", outcomeRefused, deniedError(planted)},
		// The name may be a password typed in the wrong field.
		{"not begun", planted, "", outcomeRefused, &startError{refused}},
		{"spaces", "two " + planted, "", outcomeOK, nil},
	}
	for _, tt := range tests {
		r := &Root{log: &appLog{}}
		r.logSignIn("test", 0, tt.user, false, 0, tt.err)
		e := r.log.newest()[0]
		data, _ := json.Marshal(e)
		if e.Account != tt.account || e.Outcome != tt.outcome || e.Operation != "Sign in" || bytes.Contains(data, []byte(planted)) {
			t.Errorf("%s: %s", tt.name, data)
		}
	}
}
