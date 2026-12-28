package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/DemiCloud/DemiGlass/ui"
	"github.com/DemiCloud/kanidm-admin/internal/kanidm"
)

// undoFake keeps entries by "collection/uuid", with features and certificates.
type undoFake struct {
	mu       sync.Mutex
	entries  map[string]kanidm.Attrs
	deleted  map[string]kanidm.Attrs
	features map[string]bool
	certs    map[string]string // uuid to PEM
	fail     string            // "METHOD /path" that answers 500
	writes   []string
}

func newUndoFake() *undoFake {
	return &undoFake{
		entries: map[string]kanidm.Attrs{
			"group/g1": {"uuid": {"g1"}, "name": {"crew"}, "description": {"x"}, "mail": {"x@example.com"}},
			"oauth2/c1": {"uuid": {"c1"}, "name": {"wiki"}, "displayname": {"Wiki"},
				"oauth2_rs_scope_map": {`crew@idm.example.com: {"openid"}`}},
		},
		deleted:  map[string]kanidm.Attrs{},
		features: map[string]bool{"f1": false},
		certs:    map[string]string{},
	}
}

func (f *undoFake) find(kind, id string) (string, kanidm.Attrs) {
	for key, a := range f.entries {
		k, _, _ := strings.Cut(key, "/")
		if k == kind && (slices.Contains(a["uuid"], id) || slices.Contains(a["name"], id)) {
			return key, a
		}
	}
	return "", nil
}

func (f *undoFake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b, _ := io.ReadAll(r.Body)
	line := r.Method + " " + r.URL.Path
	if r.Method != http.MethodGet {
		f.writes = append(f.writes, line)
	}
	if line == f.fail {
		http.Error(w, "boom", http.StatusInternalServerError)
		return
	}
	reply := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	missing := func() { http.Error(w, `"nomatchingentries"`, http.StatusNotFound) }
	p := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	switch {
	case strings.HasPrefix(r.URL.Path, "/scim/"):
		if r.Method == http.MethodGet {
			reply(map[string]any{"resources": []any{map[string]any{"id": "f1", "name": "f1", "enabled": f.features["f1"]}}})
			return
		}
		f.features[p[len(p)-2]] = string(b) == "true"
		reply(nil)
		return
	case p[1] == "raw": // removes the certificate
		clear(f.certs)
		reply(nil)
		return
	case p[1] == "recycle_bin" && len(p) > 2:
		a, ok := f.deleted[p[2]]
		if !ok {
			missing()
			return
		}
		f.entries[a["kind"][0]+"/"+p[2]] = a
		delete(f.deleted, p[2])
		reply(nil)
		return
	case len(p) >= 4 && p[3] == "_certificate":
		switch r.Method {
		case http.MethodGet:
			out := []kanidm.Entry{}
			for id, pem := range f.certs {
				out = append(out, kanidm.Entry{Attrs: kanidm.Attrs{"uuid": {id}, "certificate": {pem}}})
			}
			reply(out)
			return
		case http.MethodPost:
			var in kanidm.Entry
			_ = json.Unmarshal(b, &in)
			f.certs["cert1"] = in.Get("certificate")
		case http.MethodDelete:
			delete(f.certs, p[4])
		}
		reply(nil)
		return
	}
	kind := p[1]
	if len(p) == 2 {
		if r.Method == http.MethodPost {
			var in kanidm.Entry
			_ = json.Unmarshal(b, &in)
			id := "new-" + in.Get("name")
			in.Attrs["uuid"] = []string{id}
			f.entries[kind+"/"+id] = in.Attrs
			reply(nil)
			return
		}
		out := []kanidm.Entry{}
		for key, a := range f.entries {
			if strings.HasPrefix(key, kind+"/") {
				out = append(out, kanidm.Entry{Attrs: a})
			}
		}
		reply(out)
		return
	}
	key, a := f.find(kind, p[2])
	switch {
	case a == nil:
		missing()
		return
	case len(p) == 3 && r.Method == http.MethodGet:
		reply(kanidm.Entry{Attrs: a})
		return
	case len(p) == 3 && r.Method == http.MethodDelete:
		a["kind"] = []string{kind}
		f.deleted[a["uuid"][0]] = a
		delete(f.entries, key)
	case len(p) == 3:
		var in kanidm.Entry
		_ = json.Unmarshal(b, &in)
		maps.Copy(a, in.Attrs)
	case len(p) == 5 && p[3] == "_scopemap":
		var v []string
		_ = json.Unmarshal(b, &v)
		a["oauth2_rs_scope_map"] = []string{p[4] + `@idm.example.com: {"` + strings.Join(v, `", "`) + `"}`}
	case len(p) == 5 && p[3] == "_attr":
		var v []string
		_ = json.Unmarshal(b, &v)
		switch r.Method {
		case http.MethodGet:
			reply(a[p[4]])
			return
		case http.MethodPost:
			a[p[4]] = append(slices.Clone(a[p[4]]), v...)
		case http.MethodPut:
			a[p[4]] = v
		case http.MethodDelete:
			if len(v) == 0 {
				delete(a, p[4])
			} else {
				a[p[4]] = without(a[p[4]], v)
			}
		}
	}
	reply(nil)
}

// with runs fn under the fake's lock.
func (f *undoFake) with(fn func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn()
}

func (f *undoFake) client(t *testing.T) *kanidm.Client {
	t.Helper()
	srv := httptest.NewTLSServer(f)
	t.Cleanup(srv.Close)
	c, err := kanidm.New(kanidm.Options{BaseURL: srv.URL, Insecure: true})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func createPerson(ctx context.Context, c *kanidm.Client) error {
	return c.Create(ctx, kanidm.Person, kanidm.Attrs{"name": {"bob"}})
}

// A failed undo stays in the history; one that can never work does not.
func TestUndoHistory(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name string
		err  error // what the undo answers
		kept int
	}{
		{"succeeds", nil, 0},
		{"server error", &kanidm.Error{Status: 500, Body: "boom"}, 1},
		{"no answer", kanidm.ErrUnknown, 1},
		{"changed since", errChangedSince, 0},
		{"partly, then changed", partly([]string{"a"}, []string{"b"}, errChangedSince), 0},
		{"entry gone", &kanidm.Error{Status: 404, Body: `"nomatchingentries"`}, 0},
		{"client gone", errClientGone, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r, s, wait := signedInSim(t, "", newUndoFake().ServeHTTP)
			calls := 0
			ch := &change{cluster: "test", what: "x", back: func(context.Context, *kanidm.Client) error {
				calls++
				return tt.err
			}}
			r.history = []*change{ch}
			_ = r.once(ch)(ctx, nil)
			wait("the history", func() bool { return len(r.history) == tt.kept })
			// A second run of the same undo does not write again once done.
			_ = r.once(ch)(ctx, nil)
			want := 2
			if tt.err == nil {
				want = 1
			}
			if calls != want {
				t.Errorf("ran %d times, want %d", calls, want)
			}
			s.Frame()
		})
	}
}

func TestUndoPressedTwice(t *testing.T) {
	r, s, wait := signedInSim(t, "", newUndoFake().ServeHTTP)
	release := make(chan struct{})
	var mu sync.Mutex
	calls := 0
	r.history = []*change{{cluster: "test", what: "x", back: func(context.Context, *kanidm.Client) error {
		mu.Lock()
		calls++
		mu.Unlock()
		<-release
		return nil
	}}}
	r.undo()
	s.Frame()
	if err := s.Invoke(ui.RoleButton, "Undo"); err != nil {
		t.Fatal(err)
	}
	s.Frame()
	r.undo()
	wait("the notice", func() bool { return s.Has("Undo already in progress") })
	close(release)
	wait("the end", func() bool { return len(r.history) == 0 })
	mu.Lock()
	defer mu.Unlock()
	if calls != 1 {
		t.Errorf("ran %d times", calls)
	}
}

// An undo that failed part way, or whose answer was lost, can be run again.
func TestUndoRetry(t *testing.T) {
	ctx := context.Background()
	put := func(attr, v string) call {
		return func(ctx context.Context, c *kanidm.Client) error {
			return c.SetAttr(ctx, kanidm.Group, "g1", attr, v)
		}
	}
	both := func(a, b call) call {
		return func(ctx context.Context, c *kanidm.Client) error { return errors.Join(a(ctx, c), b(ctx, c)) }
	}
	tests := []struct {
		name string
		do   reversible
		fail string // during the first undo
		lost func(*undoFake)
	}{
		{name: "second attribute fails",
			do:   attrsChange(kanidm.Group, "g1", []string{"description", "mail"}, both(put("description", "d"), put("mail", "m@example.com"))),
			fail: "PUT /v1/group/g1/_attr/mail"},
		{name: "feature switched back, answer lost",
			do: func(ctx context.Context, c *kanidm.Client) (call, error) {
				return setFeature("f1", true)(ctx, c)
			},
			fail: "POST /scim/v1/Feature/f1/_enable",
			lost: func(f *undoFake) { f.features["f1"] = false }},
		{name: "revived, answer lost",
			do: deletion(kanidm.Group, "g1", func(ctx context.Context, c *kanidm.Client) error {
				return c.Delete(ctx, kanidm.Group, "g1")
			}),
			fail: "POST /v1/recycle_bin/g1/_revive",
			lost: func(f *undoFake) { f.entries["group/g1"] = f.deleted["g1"]; delete(f.deleted, "g1") }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newUndoFake()
			c := f.client(t)
			back, err := tt.do(ctx, c)
			if err != nil || back == nil {
				t.Fatal("not undoable:", err)
			}
			f.with(func() { f.fail = tt.fail })
			if err := back(ctx, c); err == nil || hopeless(err) {
				t.Fatalf("first undo: %v", err)
			}
			f.with(func() {
				f.fail = ""
				if tt.lost != nil {
					tt.lost(f)
				}
			})
			if err := back(ctx, c); err != nil {
				t.Errorf("retry: %v", err)
			}
		})
	}
}

func TestUndoRefused(t *testing.T) {
	ctx := context.Background()
	create := func(ctx context.Context, c *kanidm.Client) (call, error) {
		return creation(kanidm.Person, "bob", createPerson)(ctx, c)
	}
	tests := []struct {
		name  string
		do    reversible
		other func(*undoFake)
		want  error
	}{
		{"created, untouched", create, func(*undoFake) {}, nil},
		{"created, server attribute moved", create, func(f *undoFake) { f.entries["person/new-bob"]["memberof"] = []string{"x"} }, nil},
		{"created, changed", create, func(f *undoFake) { f.entries["person/new-bob"]["displayname"] = []string{"B"} }, errChangedSince},
		{"created, renamed", create, func(f *undoFake) { f.entries["person/new-bob"]["name"] = []string{"rob"} }, errChangedSince},
		{"feature switched by another", func(ctx context.Context, c *kanidm.Client) (call, error) {
			return setFeature("f1", true)(ctx, c)
		}, func(f *undoFake) { f.features["f1"] = false }, errChangedSince},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newUndoFake()
			c := f.client(t)
			back, err := tt.do(ctx, c)
			if err != nil || back == nil {
				t.Fatal("not undoable:", err)
			}
			f.with(func() { tt.other(f); f.writes = nil })
			if err := back(ctx, c); !errors.Is(err, tt.want) {
				t.Fatalf("undo: %v, want %v", err, tt.want)
			}
			f.with(func() {
				if tt.want != nil && len(f.writes) > 0 {
					t.Errorf("wrote %v", f.writes)
				}
			})
		})
	}
}

// Undoing the changes made to a created entry, newest first, leaves it as
// created; one that was not undone here stops undoing the creation.
func TestUndoCreateAfterEdit(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name string
		undo bool
		want error
	}{
		{"edit undone", true, nil},
		{"edit kept", false, errChangedSince},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := newUndoFake().client(t)
			created, err := creation(kanidm.Person, "bob", createPerson)(ctx, c)
			if err != nil || created == nil {
				t.Fatal("not undoable:", err)
			}
			edited, err := attrsChange(kanidm.Person, "new-bob", []string{"displayname"}, func(ctx context.Context, c *kanidm.Client) error {
				return c.SetAttr(ctx, kanidm.Person, "new-bob", "displayname", "Bob")
			})(ctx, c)
			if err != nil || edited == nil {
				t.Fatal("not undoable:", err)
			}
			if tt.undo {
				if err := edited(ctx, c); err != nil {
					t.Fatal(err)
				}
			}
			if err := created(ctx, c); !errors.Is(err, tt.want) {
				t.Errorf("undo create: %v, want %v", err, tt.want)
			}
		})
	}
}

// Entries are kept by uuid: a new one of the same name is left alone.
func TestUndoByUUID(t *testing.T) {
	ctx := context.Background()
	recreate := func(f *undoFake) {
		delete(f.entries, "group/g1")
		f.entries["group/g2"] = kanidm.Attrs{"uuid": {"g2"}, "name": {"crew"}, "member": {"u1"}}
	}
	tests := []struct {
		name string
		do   func(*Root, *kanidm.Client) (call, error)
	}{
		{"add to group", func(r *Root, _ *kanidm.Client) (call, error) {
			r.joinGroups("test", "u1", []kanidm.Entry{{Attrs: kanidm.Attrs{"uuid": {"g1"}, "name": {"crew"}}}})
			return nil, nil
		}},
		{"scope map", func(_ *Root, c *kanidm.Client) (call, error) {
			return scopeMapChange("c1", "crew", false, func(ctx context.Context, c *kanidm.Client) error {
				return c.SetScopeMap(ctx, "wiki", "crew", false, []string{"email"})
			})(ctx, c)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newUndoFake()
			r, _, wait := signedInSim(t, "", f.ServeHTTP)
			_, c := r.signedIn()
			back, err := tt.do(r, c)
			if err != nil {
				t.Fatal(err)
			}
			if back == nil {
				wait("the record", func() bool { return len(r.history) == 1 })
				back = r.history[0].back
			}
			f.with(func() { recreate(f); f.writes = nil })
			if err := back(ctx, c); err == nil || !hopeless(err) {
				t.Errorf("undo: %v", err)
			}
			f.with(func() {
				if len(f.writes) > 0 {
					t.Errorf("wrote %v", f.writes)
				}
			})
		})
	}
}

// A table cell of an OAuth2 client can be undone.
func TestUndoClientCell(t *testing.T) {
	f := newUndoFake()
	r, _, wait := signedInSim(t, "", f.ServeHTTP)
	r.write = true
	e := kanidm.Entry{Attrs: kanidm.Attrs{"uuid": {"c1"}, "name": {"wiki"}, "displayname": {"Wiki"}, kindAttr: {kanidm.OAuth2}}}
	r.saveCell("test", e, "displayname", "Docs")
	wait("the record", func() bool { return len(r.history) == 1 })
	_, c := r.signedIn()
	if err := r.history[0].back(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	f.with(func() {
		if got := f.entries["oauth2/c1"]["displayname"]; !slices.Equal(got, []string{"Wiki"}) {
			t.Errorf("displayname %v", got)
		}
	})
}

// A change that was saved but cannot be undone says so.
func TestUndoUnavailableNotice(t *testing.T) {
	tests := []struct{ name, fail string }{
		{"read before fails", "GET /v1/group/g1/_attr/description"},
		{"entry cannot be read back", "GET /v1/person/bob/_attr/uuid"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newUndoFake()
			r, s, wait := signedInSim(t, "", f.ServeHTTP)
			f.with(func() { f.fail = tt.fail })
			if strings.Contains(tt.fail, "person") {
				r.record("test", "Create bob", creation(kanidm.Person, "bob", createPerson), nil)
			} else {
				r.record("test", "Edit", attrsChange(kanidm.Group, "g1", []string{"description"},
					func(ctx context.Context, c *kanidm.Client) error {
						return c.SetAttr(ctx, kanidm.Group, "g1", "description", "d")
					}), nil)
			}
			what := "Edit"
			if strings.Contains(tt.fail, "person") {
				what = "Create bob"
			}
			wait("the notice", func() bool { return s.Has(what + ": saved, but cannot be undone") })
			if len(r.history) != 0 {
				t.Error("recorded")
			}
		})
	}
}

// Certificates: an undo that already happened is not repeated.
func TestUndoCertificateTwice(t *testing.T) {
	ctx := context.Background()
	const pem = "-----BEGIN CERTIFICATE-----\nAAAA\n-----END CERTIFICATE-----"
	tests := []struct {
		name string
		had  bool
		do   func() reversible
	}{
		{"add", false, func() reversible { return addCertificate("u1", pem) }},
		{"remove", true, func() reversible { return removeCertificate("u1", "cert1") }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newUndoFake()
			if tt.had {
				f.certs["cert1"] = pem
			}
			c := f.client(t)
			back, err := tt.do()(ctx, c)
			if err != nil || back == nil {
				t.Fatal("not undoable:", err)
			}
			if err := back(ctx, c); err != nil {
				t.Fatal(err)
			}
			f.with(func() { f.writes = nil })
			if err := back(ctx, c); err != nil || len(f.writes) > 0 {
				t.Errorf("again: %v, wrote %v", err, f.writes)
			}
		})
	}
}
