package app

import (
	"context"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DemiCloud/DemiGlass/ui"
	"github.com/DemiCloud/kanidm-admin/internal/kanidm"
)

// conflictFake holds one object of each collection, by its name in the API.
type conflictFake struct {
	mu     sync.Mutex
	store  map[string]kanidm.Attrs
	writes []string
}

func (f *conflictFake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if r.Method != http.MethodGet {
		b, _ := io.ReadAll(r.Body)
		f.writes = append(f.writes, r.Method+" "+r.URL.Path+" "+string(b))
		w.Write([]byte("null"))
		return
	}
	var out any
	switch {
	case strings.HasPrefix(r.URL.Path, "/scim/"):
		a := kanidm.Entry{Attrs: f.store["application"]}
		out = map[string]any{"resources": []any{map[string]any{
			"id": a.Get("uuid"), "name": a.Get("name"), "displayname": a.Get("displayname"),
			"linked_group": []any{map[string]string{"value": a.Get(kanidm.LinkedGroup)}},
		}}}
	case len(p) == 2:
		out = []kanidm.Entry{}
		if a, ok := f.store[p[1]]; ok {
			out = []kanidm.Entry{{Attrs: a}}
		}
	case len(p) == 5 && p[3] == "_attr":
		kind := p[1]
		if kind == "service_account" {
			kind = "application"
		}
		out = f.store[kind][p[4]]
	}
	_ = json.NewEncoder(w).Encode(out)
}

func (f *conflictFake) set(kind, attr string, v ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.store[kind][attr] = v
}

func (f *conflictFake) entry(kind string) kanidm.Entry {
	f.mu.Lock()
	defer f.mu.Unlock()
	return kanidm.Entry{Attrs: maps.Clone(f.store[kind])}
}

func (f *conflictFake) wrote() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.writes)
}

func newConflictFake() *conflictFake {
	named := func(uuid, name string, more kanidm.Attrs) kanidm.Attrs {
		out := kanidm.Attrs{"uuid": {uuid}, "name": {name}, "spn": {name + "@idm.example.com"}}
		maps.Copy(out, more)
		return out
	}
	return &conflictFake{store: map[string]kanidm.Attrs{
		"person": named("p1", "alice", kanidm.Attrs{"displayname": {"Alice"}, "gidnumber": {"70000"}, "loginshell": {"/bin/bash"}}),
		"group":  named("g1", "crew", kanidm.Attrs{"description": {"Crew"}, "class": {"group", "account_policy"}}),
		"oauth2": named("c1", "wiki", kanidm.Attrs{"displayname": {"Wiki"}, "image": {"abc"},
			"oauth2_rs_scope_map": {`crew@idm.example.com: {"openid"}`},
			claimMapAttr:          {`role:crew@idm.example.com:;:"reader"`}}),
		"application":  named("a1", "mail", kanidm.Attrs{"displayname": {"Mail"}, kanidm.LinkedGroup: {"crew@idm.example.com"}}),
		"sync_account": named("s1", "ipa", kanidm.Attrs{"description": {"IPA"}, kanidm.SyncYield: {"mail"}}),
		"domain":       {"uuid": {"d1"}, "image": {"abc"}, kanidm.DomainDisplayName: {"Example"}},
	}}
}

func TestSaveConflicts(t *testing.T) {
	type env struct {
		f    *conflictFake
		r    *Root
		s    *ui.Sim
		wait func(string, func() bool)
	}
	act := func(t *testing.T, e env, role ui.Role, name string) {
		t.Helper()
		var n ui.Node
		ok := false
		for i := 0; i < 400 && !ok; i++ {
			e.s.Frame()
			if n, ok = e.s.FindNode(role, name); !ok {
				time.Sleep(5 * time.Millisecond)
			}
		}
		if !ok {
			t.Fatalf("no %s:\n%s", name, e.s.Tree())
		}
		if role == ui.RoleEdit { // a field takes text once clicked
			e.s.Click(n.R.X+n.R.W/2, n.R.Y+n.R.H/2)
		} else if err := e.s.Invoke(role, name); err != nil {
			t.Fatal(err)
		}
		e.s.Frame()
	}
	typeIn := func(t *testing.T, e env, label, text string) {
		t.Helper()
		act(t, e, ui.RoleEdit, label)
		e.s.Type(text)
		e.s.Frame()
	}
	press := func(name string) func(*testing.T, env) {
		return func(t *testing.T, e env) { t.Helper(); act(t, e, ui.RoleButton, name) }
	}
	person := func(e env) kanidm.Entry {
		p := e.f.entry("person")
		p.Attrs[kindAttr] = []string{kanidm.Person}
		return p
	}
	manager := func(t *testing.T, e env, m *manager) {
		t.Helper()
		e.wait("the list", func() bool { return len(m.items) > 0 })
		m.edit(m.items[0].key)
		e.s.Frame()
	}

	type save = func(*testing.T, env)
	tests := []struct {
		name string
		// open edits a form and returns what saves it.
		open                 func(*testing.T, env) save
		kind, changed, other string
		to                   string
	}{
		{"table cell", func(t *testing.T, e env) save {
			p := person(e)
			return func(t *testing.T, e env) { e.r.saveCell("test", p, "displayname", "Alice L") }
		}, "person", "displayname", "description", "Al"},
		{"shell cell, number sent again", func(t *testing.T, e env) save {
			p := person(e)
			return func(t *testing.T, e env) { e.r.saveCell("test", p, "loginshell", "/bin/zsh") }
		}, "person", "gidnumber", "description", "70009"},
		{"enable POSIX", func(t *testing.T, e env) save {
			e.f.set("person", "gidnumber")
			e.r.saveCell("test", person(e), "posix", "Yes")
			return press("Enable")
		}, "person", "gidnumber", "description", "70009"},
		{"person dialog", func(t *testing.T, e env) save {
			e.r.openAccount("test", person(e))
			typeIn(t, e, "Display name", "x")
			return press("Save")
		}, "person", "displayname", "description", "Al"},
		{"group details", func(t *testing.T, e env) save {
			e.r.newGroupDialog("test", e.f.entry("group"), nil)
			typeIn(t, e, "Description", "x")
			return press("Save")
		}, "group", "description", "mail", "Other"},
		{"account policy", func(t *testing.T, e env) save {
			g := e.f.entry("group")
			return func(t *testing.T, e env) {
				e.r.savePolicy("test", g, map[string]string{policy[0].attr: "600"}, nil)
			}
		}, "group", policy[0].attr, "description", "900"},
		{"OAuth2 client", func(t *testing.T, e env) save {
			e.r.openClient("test", e.f.entry("oauth2"))
			typeIn(t, e, "Display name", "x")
			return press("Save")
		}, "oauth2", "displayname", "description", "Other"},
		{"client image", func(t *testing.T, e env) save {
			e.r.removeImage("test", e.f.entry("oauth2"))
			return press("Remove")
		}, "oauth2", "image", "description", "def"},
		{"scope map", func(t *testing.T, e env) save {
			manager(t, e, e.r.scopeMaps("test", e.f.entry("oauth2"), false))
			e.wait("the form", func() bool { return e.s.Has("Save") })
			e.s.Type("email")
			e.s.Key(ui.KeyReturn)
			return press("Save")
		}, "oauth2", "oauth2_rs_scope_map", "displayname", `crew@idm.example.com: {"groups"}`},
		{"claim map", func(t *testing.T, e env) save {
			manager(t, e, e.r.claimMaps("test", e.f.entry("oauth2")))
			e.wait("the form", func() bool { return e.s.Has("Save") })
			e.s.Type("writer")
			e.s.Key(ui.KeyReturn)
			return press("Save")
		}, "oauth2", claimMapAttr, "displayname", `role:crew@idm.example.com:;:"admin"`},
		{"application", func(t *testing.T, e env) save {
			e.r.editApplication("test", e.f.entry("application"))
			typeIn(t, e, "Display name", "x")
			return press("Save")
		}, "application", "displayname", "description", "Post"},
		{"sync account", func(t *testing.T, e env) save {
			e.r.openSync("test", e.f.entry("sync_account"))
			typeIn(t, e, "Description", "x")
			return press("Save")
		}, "sync_account", "description", kanidm.SyncPortal, "Other"},
		{"sync yield list", func(t *testing.T, e env) save {
			e.r.openSync("test", e.f.entry("sync_account"))
			typeIn(t, e, "Yielded attributes", " legalname")
			return press("Save")
		}, "sync_account", kanidm.SyncYield, "description", "displayname"},
		{"domain settings", func(t *testing.T, e env) save {
			e.r.openDomain("test")
			e.wait("the settings", func() bool { return e.s.Has("Example") })
			typeIn(t, e, "Display name", "x")
			return press("Save")
		}, "domain", kanidm.DomainDisplayName, kanidm.DomainLDAPBaseDN, "Other"},
		{"domain image", func(t *testing.T, e env) save {
			e.r.openDomain("test")
			act(t, e, ui.RoleTab, "Image")
			act(t, e, ui.RoleButton, "Remove")
			return press("Remove")
		}, "domain", "image", kanidm.DomainDisplayName, "def"},
	}
	for _, tt := range tests {
		for _, concurrent := range []bool{true, false} {
			name, attr := tt.name+"/unrelated change", tt.other
			if concurrent {
				name, attr = tt.name+"/concurrent change", tt.changed
			}
			t.Run(name, func(t *testing.T) {
				f := newConflictFake()
				r, s, wait := signedInSim(t, "", f.ServeHTTP)
				r.write = true
				e := env{f, r, s, wait}
				save := tt.open(t, e)
				f.set(tt.kind, attr, tt.to)
				save(t, e)
				wait("an outcome", func() bool { return s.Has(errStale.Error()) || len(f.wrote()) > 0 })
				switch got := f.wrote(); {
				case concurrent && (len(got) > 0 || !s.Has(errStale.Error())):
					t.Errorf("wrote %v over a change", got)
				case !concurrent && len(got) == 0:
					t.Errorf("not saved:\n%s", s.Dump())
				}
			})
		}
	}
}

// The check itself: what counts as a change.
func TestGuard(t *testing.T) {
	tests := []struct {
		name   string
		loaded []string
		server [][]string // before each save; nil: as the last one left it
		saves  []string   // the value each writes, all from the same loaded view
		stale  []bool
	}{
		{"same set, other order", []string{"a", "b"}, [][]string{{"b", "a"}}, []string{"c"}, []bool{false}},
		{"value added", []string{"a"}, [][]string{{"a", "b"}}, []string{"c"}, []bool{true}},
		{"checked again on retry", []string{"a"}, [][]string{{"z"}, nil}, []string{"c", "c"}, []bool{true, true}},
		{"own save, view not reloaded", []string{"a"}, [][]string{{"a"}, nil, nil}, []string{"b", "c", "d"}, []bool{false, false, false}},
		{"changed after own save", []string{"a"}, [][]string{{"a"}, {"z"}}, []string{"b", "c"}, []bool{false, true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := &Root{}
			var server []string
			for i, value := range tt.saves {
				if tt.server[i] != nil {
					server = tt.server[i]
				}
				k := check{cluster: "test", object: "u1", loaded: kanidm.Attrs{"mail": tt.loaded}, want: kanidm.Attrs{"mail": {value}},
					read: func(context.Context, *kanidm.Client) (kanidm.Attrs, error) {
						return kanidm.Attrs{"mail": server}, nil
					}}
				err := r.guard(k, func(context.Context, *kanidm.Client) error {
					server = []string{value}
					return nil
				})(context.Background(), nil)
				if (err == errStale) != tt.stale[i] {
					t.Errorf("save %d: %v", i+1, err)
				}
			}
		})
	}
}
