//go:build compat

// Undo against a throwaway server: see scripts/compat.sh.

package app

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"maps"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/DemiCloud/kanidm-admin/internal/kanidm"
)

func compatSignIn(t *testing.T, ctx context.Context, name, passwordEnv string) *kanidm.Client {
	t.Helper()
	base := os.Getenv("KANIDM_COMPAT_URL")
	u, err := url.Parse(base)
	if err != nil || u.Hostname() != "localhost" && u.Hostname() != "127.0.0.1" {
		t.Fatalf("KANIDM_COMPAT_URL must be a throwaway server on loopback, got %q", base)
	}
	password, err := os.ReadFile(os.Getenv(passwordEnv))
	if err != nil {
		t.Fatal(err)
	}
	c, err := kanidm.New(kanidm.Options{BaseURL: base, CAPath: os.Getenv("KANIDM_COMPAT_CA")})
	if err != nil {
		t.Fatal(err)
	}
	a, _, err := c.StartAuth(ctx, name, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = a.Begin(ctx, "password"); err != nil {
		t.Fatal(err)
	}
	st, err := a.Cred(ctx, "password", strings.TrimSpace(string(password)))
	if err != nil || !st.Finished {
		t.Fatalf("sign-in: %v %s", err, st.Denied)
	}
	return c.WithToken(st.Token)
}

func TestCompatUndo(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	c := compatSignIn(t, ctx, "idm_admin", "KANIDM_COMPAT_PASSWORD_FILE")
	admin := compatSignIn(t, ctx, "admin", "KANIDM_COMPAT_ADMIN_PASSWORD_FILE")

	do := func(what string, with *kanidm.Client, r reversible) call {
		t.Helper()
		back, err := r(ctx, with)
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		if back == nil {
			t.Fatalf("%s: not undoable", what)
		}
		return back
	}
	undo := func(what string, with *kanidm.Client, back call) {
		t.Helper()
		if err := back(ctx, with); err != nil {
			t.Fatalf("undo %s: %v", what, err)
		}
		t.Log("ok", what)
	}
	uuidOf := func(kind, name string) string {
		t.Helper()
		v, err := c.Attr(ctx, kind, name, "uuid")
		if err != nil || len(v) != 1 {
			t.Fatalf("uuid of %s: %v %v", name, v, err)
		}
		return v[0]
	}
	want := func(kind, id, attr string, values ...string) {
		t.Helper()
		got, err := c.Attr(ctx, kind, id, attr)
		if err != nil || !sameValues(got, values) {
			t.Fatalf("%s of %s: got %v %v, want %v", attr, id, got, err, values)
		}
	}
	person := func(name string) reversible {
		return creation(kanidm.Person, name, func(ctx context.Context, c *kanidm.Client) error {
			return c.Create(ctx, kanidm.Person, kanidm.Attrs{"name": {name}, "displayname": {"Carol"}})
		})
	}

	// create, then delete it again
	undo("create", c, do("create", c, person("dave")))
	if v, _ := c.Attr(ctx, kanidm.Person, "dave", "uuid"); len(v) != 0 {
		t.Fatal("dave was not deleted")
	}

	do("create carol", c, person("carol"))
	carol := uuidOf(kanidm.Person, "carol")
	if err := c.Create(ctx, kanidm.Group, kanidm.Attrs{"name": {"crew"}}); err != nil {
		t.Fatal(err)
	}
	crew := uuidOf(kanidm.Group, "crew")

	// attributes, with one that was unset and a rename
	edit := kanidm.Attrs{"name": {"caroline"}, "displayname": {"Caroline"}, "mail": {"carol@example.com"}}
	back := do("edit", c, attrsChange(kanidm.Person, carol, []string{"displayname", "mail", "name"},
		func(ctx context.Context, c *kanidm.Client) error { return c.Patch(ctx, kanidm.Person, carol, edit) }))
	undo("edit", c, back)
	want(kanidm.Person, carol, "name", "carol")
	want(kanidm.Person, carol, "displayname", "Carol")
	want(kanidm.Person, carol, "mail")

	expiry := attrsChange(kanidm.Person, carol, []string{"account_expire"}, func(ctx context.Context, c *kanidm.Client) error {
		return c.SetAttr(ctx, kanidm.Person, carol, "account_expire", "2030-01-02T03:04:05+00:00")
	})
	undo("validity", c, do("validity", c, expiry))
	want(kanidm.Person, carol, "account_expire")

	// a later change by someone else is kept
	stale := do("stale", c, attrsChange(kanidm.Person, carol, []string{"displayname"}, func(ctx context.Context, c *kanidm.Client) error {
		return c.SetAttr(ctx, kanidm.Person, carol, "displayname", "Mine")
	}))
	if err := c.SetAttr(ctx, kanidm.Person, carol, "displayname", "Theirs"); err != nil {
		t.Fatal(err)
	}
	if err := stale(ctx, c); !errors.Is(err, errChangedSince) {
		t.Fatalf("stale undo: %v", err)
	}
	want(kanidm.Person, carol, "displayname", "Theirs")

	// membership, both ways; other members stay
	add := do("add member", c, attrsChange(kanidm.Group, crew, []string{"member"}, func(ctx context.Context, c *kanidm.Client) error {
		return c.AddAttr(ctx, kanidm.Group, crew, "member", "carol")
	}))
	undo("add member", c, add)
	want(kanidm.Group, crew, "member")
	if err := c.AddAttr(ctx, kanidm.Group, crew, "member", "carol"); err != nil {
		t.Fatal(err)
	}
	remove := do("remove member", c, attrsChange(kanidm.Group, crew, []string{"member"}, func(ctx context.Context, c *kanidm.Client) error {
		return c.RemoveAttr(ctx, kanidm.Group, crew, "member", "carol@localhost")
	}))
	undo("remove member", c, remove)
	want(kanidm.Group, crew, "member", "carol@localhost")

	// enabling account policy is undone with its class, unless the policy
	// holds more by then
	classes := func() []string {
		t.Helper()
		v, err := c.Attr(ctx, kanidm.Group, crew, "class")
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	enable := withPolicyClass(crew, attrsChange(kanidm.Group, crew, []string{"authsession_expiry"}, func(ctx context.Context, c *kanidm.Client) error {
		if err := c.AddAttr(ctx, kanidm.Group, crew, "class", "account_policy"); err != nil {
			return err
		}
		return c.SetAttr(ctx, kanidm.Group, crew, "authsession_expiry", "3600")
	}))
	undo("account policy", c, do("account policy", c, enable))
	want(kanidm.Group, crew, "authsession_expiry")
	if slices.Contains(classes(), "account_policy") {
		t.Fatalf("class still there: %v", classes())
	}
	back = do("account policy again", c, enable)
	if err := c.SetAttr(ctx, kanidm.Group, crew, "privilege_expiry", "600"); err != nil {
		t.Fatal(err)
	}
	undo("account policy with more", c, back)
	if !slices.Contains(classes(), "account_policy") {
		t.Fatal("class removed from a group that still has a policy")
	}
	if err := c.SetAttr(ctx, kanidm.Group, crew, "privilege_expiry"); err != nil {
		t.Fatal(err)
	}

	// SSH keys
	const key = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIMKmH7A3D1PbKNc0X1RY1uPVlvyAHBo7Yn6pXbZb8Y2n carol@example.com"
	added := do("add key", c, sshKeyChange(kanidm.Person, carol, "laptop", func(ctx context.Context, c *kanidm.Client) error {
		return c.AddSSHKey(ctx, kanidm.Person, carol, "laptop", key)
	}))
	removed := do("remove key", c, sshKeyChange(kanidm.Person, carol, "laptop", func(ctx context.Context, c *kanidm.Client) error {
		return c.DeleteSSHKey(ctx, kanidm.Person, carol, "laptop")
	}))
	undo("remove key", c, removed)
	undo("add key", c, added)
	want(kanidm.Person, carol, "ssh_publickey")

	// OAuth2 client: create, edit, redirects, scope maps, delete
	created := do("create client", c, creation(kanidm.OAuth2, "notes", func(ctx context.Context, c *kanidm.Client) error {
		return c.CreateOAuth2(ctx, false, kanidm.Attrs{
			"name": {"notes"}, "displayname": {"Notes"},
			"oauth2_rs_origin_landing": {"https://notes.example.com"}, "oauth2_strict_redirect_uri": {"true"},
		})
	}))
	all, err := c.OAuth2Clients(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var notes string
	for _, e := range all {
		if e.Get("name") == "notes" {
			notes = e.Get("uuid")
		}
	}
	client := func(attr string, values ...string) {
		t.Helper()
		e, err := clientEntry(ctx, c, notes)
		if err != nil || !sameValues(e.Attrs[attr], values) {
			t.Fatalf("%s: got %v %v, want %v", attr, e.Attrs[attr], err, values)
		}
	}

	back = do("edit client", c, attrsChange(kanidm.OAuth2, notes, []string{"displayname", "name"}, func(ctx context.Context, c *kanidm.Client) error {
		return c.Patch(ctx, kanidm.OAuth2, "notes", kanidm.Attrs{"name": {"pad"}, "displayname": {"Pad"}})
	}))
	undo("edit client", c, back)
	client("name", "notes")
	client("displayname", "Notes")

	const uri = "https://notes.example.com/callback"
	redirect := do("redirect", c, attrsChange(kanidm.OAuth2, notes, []string{"oauth2_rs_origin"}, func(ctx context.Context, c *kanidm.Client) error {
		return c.AddAttr(ctx, kanidm.OAuth2, "notes", "oauth2_rs_origin", uri)
	}))
	undo("redirect", c, redirect)
	client("oauth2_rs_origin")

	mapped := do("set scope map", c, scopeMapChange(notes, "crew@localhost", false, func(ctx context.Context, c *kanidm.Client) error {
		return c.SetScopeMap(ctx, "notes", "crew@localhost", false, []string{"profile", "openid"})
	}))
	edited := do("edit scope map", c, scopeMapChange(notes, "crew@localhost", false, func(ctx context.Context, c *kanidm.Client) error {
		return c.SetScopeMap(ctx, "notes", "crew@localhost", false, []string{"email", "openid"})
	}))
	if e, err := clientEntry(ctx, c, notes); err != nil {
		t.Fatal(err)
	} else if got := strings.Join(e.Attrs["oauth2_rs_scope_map"], " "); len(e.Attrs["oauth2_rs_scope_map"]) != 1 || !strings.Contains(got, "email") || strings.Contains(got, "profile") {
		t.Fatalf("scope maps after an edit: %q %v, want the old one replaced", got, err)
	}
	undo("edit scope map", c, edited)
	unmapped := do("remove scope map", c, scopeMapChange(notes, "crew@localhost", false, func(ctx context.Context, c *kanidm.Client) error {
		return c.DeleteScopeMap(ctx, "notes", "crew@localhost", false)
	}))
	undo("remove scope map", c, unmapped)
	undo("set scope map", c, mapped)
	client("oauth2_rs_scope_map")

	setClaim := func(join string, values ...string) call {
		return func(ctx context.Context, c *kanidm.Client) error {
			if err := c.SetClaimMap(ctx, "notes", "role", "crew@localhost", values); err != nil {
				return err
			}
			return c.SetClaimJoin(ctx, "notes", "role", join)
		}
	}
	claims := func() []string {
		t.Helper()
		e, err := clientEntry(ctx, c, notes)
		if err != nil {
			t.Fatal(err)
		}
		return e.Attrs[claimMapAttr]
	}
	claimed := do("set claim map", c, claimMapChange(notes, "role", "crew@localhost", setClaim("ssv", "writer", "reader")))
	first := claims()
	changed := do("change claim map", c, claimMapChange(notes, "role", "crew@localhost", setClaim("csv", "admin")))
	if got := strings.Join(claims(), " "); len(claims()) != 1 || !strings.Contains(got, "admin") || strings.Contains(got, "writer") {
		t.Fatalf("claim maps after an edit: %q, want the old values replaced", got)
	}
	undo("change claim map", c, changed)
	if got := claims(); !sameValues(got, first) {
		t.Fatalf("claim maps after undo: %v, want %v", got, first)
	}
	undo("set claim map", c, claimed)
	client(claimMapAttr)

	// the image reads back as it was sent
	var picture bytes.Buffer
	if err := png.Encode(&picture, image.NewRGBA(image.Rect(0, 0, 4, 4))); err != nil {
		t.Fatal(err)
	}
	if err := c.SetImage(ctx, "notes", "logo.png", picture.Bytes()); err != nil {
		t.Fatal(err)
	}
	if got, err := c.Image(ctx, "notes"); err != nil || !bytes.Equal(got, picture.Bytes()) {
		t.Fatalf("image: %d bytes, %v, want the %d sent", len(got), err, picture.Len())
	}
	if err := c.DeleteImage(ctx, "notes"); err != nil {
		t.Fatal(err)
	}

	// deletes come back from the recycle bin
	for _, d := range []struct{ kind, uuid, id string }{{kanidm.Person, carol, carol}, {kanidm.Group, crew, crew}, {kanidm.OAuth2, notes, "notes"}} {
		gone := do("delete "+d.kind, c, deletion(d.kind, d.uuid, func(ctx context.Context, c *kanidm.Client) error {
			return c.Delete(ctx, d.kind, d.id)
		}))
		undo("delete "+d.kind, admin, gone)
	}
	client("name", "notes")
	undo("create client", c, created)
}

// TestCompatUndoCreate checks that the server changes nothing by itself in a
// new entry that would stop undoing its creation.
func TestCompatUndoCreate(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	c := compatSignIn(t, ctx, "idm_admin", "KANIDM_COMPAT_PASSWORD_FILE")
	admin := compatSignIn(t, ctx, "admin", "KANIDM_COMPAT_ADMIN_PASSWORD_FILE")
	// Longer than the server takes to run what it defers.
	const settle = 3 * time.Second

	entry := func(kind string, attrs kanidm.Attrs) func(string) call {
		return func(name string) call {
			return func(ctx context.Context, c *kanidm.Client) error {
				in := kanidm.Attrs{"name": {name}}
				maps.Copy(in, attrs)
				return c.Create(ctx, kind, in)
			}
		}
	}
	tests := []struct {
		kind   string
		create func(name string) call
		attr   string // edited, then undone
	}{
		{kanidm.Person, entry(kanidm.Person, kanidm.Attrs{"displayname": {"Frank"}}), "displayname"},
		{kanidm.ServiceAccount, entry(kanidm.ServiceAccount, kanidm.Attrs{"displayname": {"Job"}, "entry_managed_by": {"idm_admins"}}), "displayname"},
		{kanidm.Group, entry(kanidm.Group, nil), "description"},
		{kanidm.OAuth2, func(name string) call {
			return func(ctx context.Context, c *kanidm.Client) error {
				return c.CreateOAuth2(ctx, false, kanidm.Attrs{
					"name": {name}, "displayname": {"Board"},
					"oauth2_rs_origin_landing": {"https://board.example.com"}, "oauth2_strict_redirect_uri": {"true"},
				})
			}
		}, "displayname"},
	}
	for i, tt := range tests {
		for _, then := range []string{"at once", "edit undone", "delete undone"} {
			t.Run(tt.kind+"/"+then, func(t *testing.T) {
				name := "undo" + strconv.Itoa(i) + strings.ReplaceAll(then, " ", "")
				created, err := creation(tt.kind, name, tt.create(name))(ctx, c)
				if err != nil || created == nil {
					t.Fatal("create not undoable:", err)
				}
				time.Sleep(settle)
				id := name
				var uuid string
				if tt.kind == kanidm.OAuth2 {
					all, err := c.OAuth2Clients(ctx)
					if err != nil {
						t.Fatal(err)
					}
					for _, e := range all {
						if e.Get("name") == name {
							uuid = e.Get("uuid")
						}
					}
					id = uuid
				} else {
					v, err := c.Attr(ctx, tt.kind, name, "uuid")
					if err != nil || len(v) != 1 {
						t.Fatal("uuid:", v, err)
					}
					uuid, id = v[0], v[0]
				}
				var back call
				switch then {
				case "edit undone":
					back, err = attrsChange(tt.kind, id, []string{tt.attr}, func(ctx context.Context, c *kanidm.Client) error {
						if tt.kind == kanidm.OAuth2 {
							return c.Patch(ctx, tt.kind, name, kanidm.Attrs{tt.attr: {"Edited"}})
						}
						return c.SetAttr(ctx, tt.kind, id, tt.attr, "Edited")
					})(ctx, c)
				case "delete undone":
					back, err = deletion(tt.kind, uuid, func(ctx context.Context, c *kanidm.Client) error {
						if tt.kind == kanidm.OAuth2 {
							return c.Delete(ctx, tt.kind, name)
						}
						return c.Delete(ctx, tt.kind, uuid)
					})(ctx, c)
				}
				if then != "at once" {
					if err != nil || back == nil {
						t.Fatal("not undoable:", err)
					}
					with := c
					if then == "delete undone" {
						with = admin
					}
					if err := back(ctx, with); err != nil {
						t.Fatal("undo:", err)
					}
					time.Sleep(settle)
				}
				if err := created(ctx, c); err != nil {
					now, _ := entryRef{tt.kind, uuid}.read(ctx, c)
					t.Fatalf("undo create: %v; now %v", err, slices.Sorted(maps.Keys(now)))
				}
				if now, err := (entryRef{tt.kind, uuid}).read(ctx, c); err != nil || now != nil {
					t.Error("not deleted:", err)
				}
			})
		}
	}
}

// TestCompatAccess checks what the server says about inherited membership.
func TestCompatAccess(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	c := compatSignIn(t, ctx, "idm_admin", "KANIDM_COMPAT_PASSWORD_FILE")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(c.Create(ctx, kanidm.Person, kanidm.Attrs{"name": {"erin"}, "displayname": {"Erin"}}))
	must(c.Create(ctx, kanidm.Group, kanidm.Attrs{"name": {"inner"}}))
	must(c.Create(ctx, kanidm.Group, kanidm.Attrs{"name": {"outer"}}))
	must(c.AddAttr(ctx, kanidm.Group, "inner", "member", "erin"))
	must(c.AddAttr(ctx, kanidm.Group, "outer", "member", "inner"))
	must(c.AddAttr(ctx, kanidm.Group, "idm_people_admins", "member", "outer"))
	// "Managed by" arrives as a UUID; it is shown, and saved back, as an SPN
	must(c.Create(ctx, kanidm.ServiceAccount, kanidm.Attrs{"name": {"robot"}, "displayname": {"Robot"}, "entry_managed_by": {"idm_admins"}}))
	services, err := c.ServiceAccounts(ctx)
	must(err)
	resolveManagers(ctx, services, c.Groups)
	for _, s := range services {
		if s.Get("name") == "robot" {
			if got := s.Get(managedBy); got != "idm_admins@localhost" {
				t.Errorf("managed by: got %q", got)
			}
			must(c.SetAttr(ctx, kanidm.ServiceAccount, "robot", managedBy, s.Get(managedBy)))
		}
	}
	people, err := c.Persons(ctx)
	must(err)
	groups, err := c.Groups(ctx)
	must(err)
	got := map[string][2]string{}
	for _, p := range people {
		if p.Get("name") == "erin" {
			for _, row := range accessRows(p, groups) {
				got[row[0]] = [2]string{row[1], row[2]}
			}
		}
	}
	for name, want := range map[string][2]string{
		"inner":             {"direct", "Yes"},
		"outer":             {"via inner", "Yes"},
		"idm_people_admins": {"via outer", "Yes"},
		"idm_all_persons":   {"direct", ""},
	} {
		if got[name] != want {
			t.Errorf("%s: got %q, want %q", name, got[name], want)
		}
	}
}
