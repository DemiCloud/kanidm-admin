package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/DemiCloud/DemiGlass/ui"
	"github.com/DemiCloud/kanidm-admin/internal/kanidm"
)

// kindAttr tags a listed entry with the API path it came from.
const kindAttr = "_kind"

// loadKind lists entries and tags them with kind.
func loadKind(ctx context.Context, kind string, list func(context.Context) ([]kanidm.Entry, error)) ([]kanidm.Entry, error) {
	entries, err := list(ctx)
	if err != nil {
		return nil, err
	}
	for i := range entries {
		if entries[i].Attrs == nil {
			entries[i].Attrs = kanidm.Attrs{}
		}
		entries[i].Attrs[kindAttr] = []string{kind}
	}
	return entries, nil
}

func newUsersPage(r *Root) *listPage {
	p := newListPage(r, []column{
		{title: "Name", width: 170, value: attr("name"), edit: "name"},
		{title: "Type", width: 90, value: func(e kanidm.Entry) string {
			if e.Get(kindAttr) == kanidm.ServiceAccount {
				return "Service"
			}
			return "Person"
		}},
		{title: "Display name", width: 220, value: attr("displayname"), edit: "displayname"},
		{title: "POSIX", width: posixWidth, value: posixFlag, edit: "posix"},
		{title: "SPN", width: 280, value: attr("spn")},
		{title: "Email", width: 220, value: attr("mail"), edit: "mail", hidden: true},
		{title: "Legal name", width: 200, value: attr("legalname"), edit: "legalname", hidden: true},
		{title: "GID number", width: 120, value: attr("gidnumber"), edit: "gidnumber", hidden: true},
		{title: "Login shell", width: 140, value: attr("loginshell"), edit: "loginshell", hidden: true},
		{title: "Managed by", width: 220, value: attr("entry_managed_by"), edit: "entry_managed_by", hidden: true},
		{title: "Valid from", width: 190, value: attr("account_valid_from"), edit: "account_valid_from", hidden: true},
		{title: "Expires", width: 190, value: attr("account_expire"), edit: "account_expire", hidden: true},
		{title: "UUID", width: 300, value: attr("uuid"), hidden: true},
	})
	p.load = func(ctx context.Context, c *kanidm.Client) ([]kanidm.Entry, error) {
		persons, err := loadKind(ctx, kanidm.Person, c.Persons)
		if err != nil {
			return nil, err
		}
		services, err := loadKind(ctx, kanidm.ServiceAccount, c.ServiceAccounts)
		if err != nil {
			return nil, err
		}
		accounts := append(persons, services...)
		r.offerManagers(c, resolveManagers(ctx, accounts, c.Groups))
		return accounts, nil
	}
	p.keep = func(e kanidm.Entry) bool {
		return r.prefs.ServiceAccounts || e.Get(kindAttr) != kanidm.ServiceAccount
	}
	p.create = func(cluster string) []ui.MenuItem {
		return []ui.MenuItem{
			{Label: "Person", Do: func() { r.newPerson(cluster) }},
			{Label: "Service account", Do: func() { r.newServiceAccount(cluster) }},
		}
	}
	p.actions = r.userActions
	p.open, p.opens = r.openAccount, true
	return p
}

func (r *Root) newPerson(cluster string) {
	name, display := text("Name", "", "alice"), text("Display name", "", "Alice")
	r.form("New person", "Create", func() string {
		n, d := name.val(), display.val()
		if n == "" || d == "" {
			return "Name and display name are required."
		}
		r.record(cluster, "Create "+n, creation(kanidm.Person, n, func(ctx context.Context, c *kanidm.Client) error {
			return c.Create(ctx, kanidm.Person, kanidm.Attrs{"name": {n}, "displayname": {d}})
		}), nil)
		return ""
	}, name, display)
}

func (r *Root) newServiceAccount(cluster string) {
	r.withEntries(cluster, func(all []kanidm.Entry) { r.newServiceForm(cluster, all) })
}

func (r *Root) newServiceForm(cluster string, all []kanidm.Entry) {
	name, display := text("Name", "", "backup"), text("Display name", "", "Backup job")
	admins := ""
	for _, spn := range namesOf(all, "spn") {
		if short(spn) == "idm_admins" {
			admins = spn
		}
	}
	manager := managerPick(admins, "group or account", all)
	r.form("New service account", "Create", func() string {
		n, d, m := name.val(), display.val(), manager.val()
		if n == "" || d == "" || m == "" {
			return "All fields are required."
		}
		r.record(cluster, "Create "+n, creation(kanidm.ServiceAccount, n, func(ctx context.Context, c *kanidm.Client) error {
			return c.Create(ctx, kanidm.ServiceAccount, kanidm.Attrs{"name": {n}, "displayname": {d}, "entry_managed_by": {m}})
		}), nil)
		return ""
	}, name, display, manager)
}

func (r *Root) userActions(cluster string, e kanidm.Entry) []ui.MenuItem {
	do := func(label string, fn func(string, kanidm.Entry)) ui.MenuItem {
		return ui.MenuItem{Label: label, Do: func() { fn(cluster, e) }}
	}
	items := []ui.MenuItem{do("Open", r.openAccount)}
	if e.Get(kindAttr) == kanidm.Person {
		items = append(items, do("Generate Reset Link", r.resetLink), do("Reset Lockout", r.resetLockout), do("Send Test Message", r.sendTestMessage))
	}
	return append(items, ui.MenuItem{Separator: true}, do("Delete", r.deleteEntry))
}

// resetLockout lets a person try to sign in again straight away.
func (r *Root) resetLockout(cluster string, e kanidm.Entry) {
	id := e.Get("uuid")
	r.run(cluster, "Reset lockout for "+e.Get("name"), true, func(ctx context.Context, c *kanidm.Client) error {
		return c.ResetLockout(ctx, id)
	}, nil)
}

// changed returns the fields that differ from the entry, as a patch.
func changed(e kanidm.Entry, fields map[string]*input) kanidm.Attrs {
	out := kanidm.Attrs{}
	for name, in := range fields {
		if v := in.val(); v != e.Get(name) {
			out[name] = values(e, name, v)
		}
	}
	return out
}

// posixWidth fits the POSIX column's title and sort arrow.
const posixWidth = 90

// isPosix reports whether an entry has POSIX settings.
func isPosix(e kanidm.Entry) bool { return e.Get("gidnumber") != "" }

func posixFlag(e kanidm.Entry) string {
	if isPosix(e) {
		return "Yes"
	}
	return "No"
}

// shells are offered for a login shell; any other path can be typed.
var shells = []string{"/bin/bash", "/bin/sh", "/bin/zsh", "/usr/bin/fish", "/usr/sbin/nologin"}

// choices is what a cell of name offers as a drop-down; free: other text too.
func choices(name string) (items []string, free bool) {
	switch name {
	case "posix":
		return []string{"No", "Yes"}, false
	case "loginshell":
		return shells, true
	}
	return nil, false
}

// inPlace reports whether a column of name can be edited in the table. The
// other cells are read-only.
func inPlace(e kanidm.Entry, name string) bool {
	kind := e.Get(kindAttr)
	if kind == kanidm.OAuth2 {
		return name == "name" || name == "displayname" || name == "oauth2_rs_origin_landing"
	}
	switch name {
	case "name", "displayname", "description", "mail", "account_valid_from", "account_expire":
		return true
	case "legalname":
		return kind == kanidm.Person
	case "entry_managed_by":
		return kind != kanidm.Person
	case "posix": // the server does not let a service account lose it
		return !isPosix(e) || kind == kanidm.Person || kind == kanidm.Group
	case "gidnumber":
		return isPosix(e)
	case "loginshell":
		return kind != kanidm.Group && isPosix(e)
	}
	return false
}

// saveCell writes what was typed or picked in a cell.
func (r *Root) saveCell(cluster string, e kanidm.Entry, name, v string) {
	kind, id := e.Get(kindAttr), e.Get("uuid")
	v = strings.TrimSpace(v)
	if name == managedBy && v == unset {
		v = ""
	}
	what := "Save " + e.Get("name")
	if kind == kanidm.OAuth2 {
		id = e.Get("name") // this API addresses clients by name
	}
	date := name == "account_valid_from" || name == "account_expire"
	if date {
		t, err := parseTime(v)
		if err != nil {
			r.app.Alert(what, err.Error())
			return
		}
		v = t
	}
	switch {
	case name == "posix":
		switch {
		case v == "No" && isPosix(e):
			lost := "Its GID number is deleted."
			if kind == kanidm.Person {
				lost = "Its GID number, login shell and POSIX password are deleted."
			}
			r.app.ConfirmDanger("Remove POSIX", "Remove POSIX from "+e.Get("name")+" on "+cluster+"? "+lost+" Undo cannot restore this.", "Remove", func() {
				r.run(cluster, what, true, func(ctx context.Context, c *kanidm.Client) error {
					return c.UnixRemove(ctx, kind, id)
				}, nil)
			})
		case v == "Yes" && !isPosix(e):
			warn := ""
			if kind == kanidm.ServiceAccount {
				warn = " It cannot be disabled again."
			}
			r.app.ConfirmDanger("Enable POSIX", "Enable POSIX for "+e.Get("name")+" on "+cluster+"?"+warn, "Enable", func() {
				k := entryCheck(cluster, kind, e, []string{"gidnumber"}, nil)
				r.run(cluster, what, true, r.guard(k, func(ctx context.Context, c *kanidm.Client) error {
					return c.UnixExtend(ctx, kind, id, nil, "")
				}), nil)
			})
		}
		return
	case v == e.Get(name):
		return
	case v == "" && (name == "name" || name == "gidnumber"):
		r.app.Alert(what, "This cannot be empty.")
		return
	}
	save := func() {
		put := func(ctx context.Context, c *kanidm.Client) error {
			if name == "gidnumber" || name == "loginshell" && v != "" {
				num, shell := e.Get("gidnumber"), v // the number is sent so it is kept
				if name == "gidnumber" {
					num, shell = v, ""
				}
				gid, err := parseGID(num)
				if err != nil {
					return err
				}
				return c.UnixExtend(ctx, kind, id, gid, shell)
			}
			if kind == kanidm.Group || name == "loginshell" || date { // groups have no PATCH
				return setAttrs(ctx, c, e, map[string]string{name: v})
			}
			return c.Patch(ctx, kind, id, kanidm.Attrs{name: values(e, name, v)})
		}
		names := []string{name}
		if name == "loginshell" && v != "" {
			names = append(names, "gidnumber") // sent again
		}
		want := only(e, names)
		want[name] = values(e, name, v)
		put = r.guard(entryCheck(cluster, kind, e, names, want), put)
		if name == "gidnumber" || name == "loginshell" {
			r.run(cluster, what, true, put, nil)
			return
		}
		r.record(cluster, what, attrsChange(kind, e.Get("uuid"), []string{name}, put), nil)
	}
	if name != "name" {
		save()
		return
	}
	// Clicking elsewhere commits a cell, and this one changes the sign-in name.
	r.app.Confirm("Rename", "Rename "+e.Get("name")+" to "+v+" on "+cluster+"?", "Rename", save)
}

// parseTime accepts RFC 3339, "2006-01-02 15:04" or "2006-01-02" (local) and
// returns RFC 3339; "" stays "".
func parseTime(s string) (string, error) {
	if s == "" {
		return "", nil
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.Format(time.RFC3339), nil
	}
	for _, layout := range []string{"2006-01-02 15:04", "2006-01-02"} {
		if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
			return t.Format(time.RFC3339), nil
		}
	}
	return "", fmt.Errorf("%q is not a date (use YYYY-MM-DD)", s)
}

// values is s as an attribute value list: none when empty.
func values(e kanidm.Entry, name, v string) []string {
	out := []string{} // not nil: a PATCH needs [] to purge
	if v != "" {
		out = append(out, v)
	}
	// Only the first address is shown and edited; the others are kept.
	if name == "mail" && len(e.Attrs[name]) > 1 {
		for _, old := range e.Attrs[name][1:] {
			if old != v {
				out = append(out, old)
			}
		}
	}
	return out
}

// setAttrs writes each attribute that differs from the entry; an empty value
// purges it. A rename goes last, so the others still find the entry.
func setAttrs(ctx context.Context, c *kanidm.Client, e kanidm.Entry, want map[string]string) error {
	kind, id := e.Get(kindAttr), e.Get("uuid")
	names := make([]string, 0, len(want))
	for n := range want {
		names = append(names, n)
	}
	sort.Slice(names, func(i, j int) bool {
		if (names[i] == "name") != (names[j] == "name") {
			return names[j] == "name"
		}
		return names[i] < names[j]
	})
	names = slices.DeleteFunc(names, func(n string) bool { return want[n] == e.Get(n) })
	for i, n := range names {
		if err := c.SetAttr(ctx, kind, id, n, values(e, n, want[n])...); err != nil {
			return partly(names[:i], names[i:], err)
		}
	}
	return nil
}

// partly says how far a save made of several requests got before err, which the
// first of left met.
func partly(saved, left []string, err error) error {
	// A part that was itself made of several requests knows the step.
	var in *partial
	if errors.As(err, &in) {
		done := slices.Concat(in.saved, in.left)
		rest := slices.DeleteFunc(slices.Clone(left), func(n string) bool { return slices.Contains(done, n) })
		saved, left, err = slices.Concat(saved, in.saved), slices.Concat(in.left, rest), in.err
	}
	return &partial{saved, left, err}
}

type partial struct {
	saved, left []string
	err         error
}

func (p *partial) Unwrap() error { return p.err }

func (p *partial) Error() string {
	var lines []string
	if len(p.saved) > 0 {
		lines = append(lines, "saved: "+strings.Join(p.saved, ", "))
	}
	switch {
	case errors.Is(p.err, kanidm.ErrUnknown):
		lines = append(lines, "may have been saved: "+p.left[0])
		if len(p.left) > 1 {
			lines = append(lines, "not sent: "+strings.Join(p.left[1:], ", "))
		}
		lines = append(lines, noAnswer)
	case len(p.saved) == 0:
		return fmt.Sprintf("%s: %v", strings.Join(p.left, ", "), p.err)
	default:
		lines = append(lines, "not confirmed: "+strings.Join(p.left, ", "), p.err.Error())
	}
	return strings.Join(lines, "\n")
}

func (r *Root) addToGroup(cluster string, e kanidm.Entry) {
	var all []kanidm.Entry
	r.run(cluster, "Load groups", false, func(ctx context.Context, c *kanidm.Client) (err error) {
		all, err = c.Groups(ctx)
		return err
	}, func() {
		var names []string
		for _, g := range all {
			if !slices.Contains(e.Attrs["directmemberof"], g.Get("spn")) {
				names = append(names, g.Get("name"))
			}
		}
		slices.Sort(names)
		groups := &ui.MultiCombo{Items: names, Placeholder: "type to filter"}
		r.form("Add "+e.Get("name")+" to groups", "Add", func() string {
			var chosen []kanidm.Entry
			for _, n := range groups.Values() {
				if i := slices.IndexFunc(all, func(g kanidm.Entry) bool { return g.Get("name") == n }); i >= 0 {
					chosen = append(chosen, all[i])
				}
			}
			if len(chosen) == 0 {
				return "Choose a group."
			}
			r.joinGroups(cluster, e.Get("uuid"), chosen)
			return ""
		}, &input{label: "Groups", multi: groups})
	})
}

// joinGroups adds the entry to the groups, one change each so that each can be
// undone. The first that fails stops the rest.
func (r *Root) joinGroups(cluster, uuid string, groups []kanidm.Entry) {
	if len(groups) == 0 {
		return
	}
	g := groups[0].Get("uuid")
	r.record(cluster, "Add to "+groups[0].Get("name"), attrsChange(kanidm.Group, g, []string{"member"}, func(ctx context.Context, c *kanidm.Client) error {
		return c.AddAttr(ctx, kanidm.Group, g, "member", uuid)
	}), func() { r.joinGroups(cluster, uuid, groups[1:]) })
}

// sshKeys lists the keys of the account that now returns, as last loaded.
func (r *Root) sshKeys(cluster string, now func() kanidm.Entry) *manager {
	kind, id := now().Get(kindAttr), now().Get("uuid")
	return r.newManager(cluster, "Add SSH Key", []ui.Column{{Title: "Label", Width: 160}, {Title: "Key", Width: 460}},
		func(ctx context.Context, c *kanidm.Client) ([]item, error) {
			keys, err := c.Attr(ctx, kind, id, "ssh_publickey")
			var out []item
			for _, k := range keys {
				tag, key, _ := strings.Cut(k, ": ")
				out = append(out, item{tag, []string{tag, key}})
			}
			return out, err
		},
		func() {
			tag, key := text("Label", "", "laptop"), text("Public key", "", "ssh-ed25519 AAAA...")
			r.form("Add SSH key", "Add", func() string {
				t, k := tag.val(), key.val()
				if t == "" || k == "" {
					return "Label and key are required."
				}
				r.record(cluster, "Add SSH key to "+now().Get("name"), sshKeyChange(kind, id, t, func(ctx context.Context, c *kanidm.Client) error {
					return c.AddSSHKey(ctx, kind, id, t, k)
				}), nil)
				return ""
			}, tag, key)
		},
		func(tag string) {
			r.app.ConfirmDanger("Remove SSH key", "Remove the key \""+tag+"\" from "+now().Get("name")+" on "+cluster+"?", "Remove", func() {
				r.record(cluster, "Remove SSH key from "+now().Get("name"), sshKeyChange(kind, id, tag, func(ctx context.Context, c *kanidm.Client) error {
					return c.DeleteSSHKey(ctx, kind, id, tag)
				}), nil)
			})
		})
}

func parseGID(s string) (*uint32, error) {
	if s == "" {
		return nil, nil
	}
	n, err := strconv.ParseUint(s, 10, 32)
	if err != nil {
		return nil, fmt.Errorf("%q is not a group ID number", s)
	}
	v := uint32(n)
	return &v, nil
}

func (r *Root) unixPassword(cluster string, e kanidm.Entry) {
	pass, again := secretText("New password"), secretText("Again")
	r.form("POSIX password of "+e.Get("name")+" (empty removes it)", "Save", func() string {
		p := pass.field.Text
		if p != again.field.Text {
			return "The passwords differ."
		}
		set := func() {
			r.run(cluster, "Set POSIX password", true, func(ctx context.Context, c *kanidm.Client) error {
				return c.SetUnixPassword(ctx, e.Get("uuid"), p)
			}, nil)
		}
		if p != "" {
			set()
			return ""
		}
		r.app.ConfirmDanger("Remove POSIX password", "Remove the POSIX password of "+e.Get("name")+" on "+cluster+"? It can no longer be used to sign in. It cannot be undone.", "Remove", set)
		return ""
	}, pass, again)
}

// parseHours turns a number of hours into seconds; "" is 0.
func parseHours(s string) (int, error) {
	if s == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(s)
	if err != nil || n <= 0 || n > 24*365 {
		return 0, fmt.Errorf("%q is not a number of hours", s)
	}
	return n * 3600, nil
}

// globalURL is the cluster's user-facing address, never a node's.
func (r *Root) globalURL(cluster string) string {
	cl, _ := r.cfg.Cluster(cluster)
	return strings.TrimRight(cl.URL, "/")
}

func (r *Root) resetLink(cluster string, e kanidm.Entry) {
	hours := text("Valid for (hours)", "", "empty: server default")
	r.form("Password reset link for "+e.Get("name"), "Create", func() string {
		ttl, err := parseHours(hours.val())
		if err != nil {
			return err.Error()
		}
		var tok kanidm.ResetToken
		base := r.globalURL(cluster) // the cluster may be edited meanwhile
		r.mint(cluster, "Create reset link", false, func(ctx context.Context, c *kanidm.Client) (err error) {
			tok, err = c.ResetIntent(ctx, e.Get("uuid"), ttl)
			return err
		}, func() {
			link := base + "/ui/reset?token=" + url.QueryEscape(tok.Token)
			r.reveal("Reset link for "+e.Get("name")+" on "+r.clusterLabel(cluster), "link", link,
				"Send this to "+e.Get("name")+" privately: the link can set the account's credentials. Expires "+unixTime(tok.Expiry)+".")
		})
		return ""
	}, hours)
}

func (r *Root) resetEmail(cluster string, e kanidm.Entry) {
	email := text("Email", "", "empty: the person's address")
	hours := text("Valid for (hours)", "", "empty: server default")
	r.form("Email a reset link to "+e.Get("name"), "Send", func() string {
		ttl, err := parseHours(hours.val())
		if err != nil {
			return err.Error()
		}
		to := email.val()
		r.run(cluster, "Send reset link", true, func(ctx context.Context, c *kanidm.Client) error {
			return c.ResetIntentEmail(ctx, e.Get("uuid"), ttl, to)
		}, nil)
		return ""
	}, email, hours)
}

func unixTime(s int64) string { return time.Unix(s, 0).Format("2006-01-02 15:04") }

// accessLabel words the purpose of a session or API token. A
// privilegecapable session is read-only until its owner authenticates again,
// and a token without a purpose is read-only.
func accessLabel(purpose string) string {
	switch purpose {
	case "", "readonly", "privilegecapable":
		return "Read"
	case "readwrite":
		return "Read/Write"
	}
	return purpose
}

// apiTokens lists the tokens of the account that now returns, as last loaded.
func (r *Root) apiTokens(cluster string, now func() kanidm.Entry) *manager {
	id := now().Get("uuid")
	cols := []ui.Column{{Title: "Type", Width: 100}, {Title: "Label", Width: 190}, {Title: "Access", Width: 100}, {Title: "Issued", Width: 150}, {Title: "Expires", Width: 150}}
	return r.newManager(cluster, "Add API Token", cols,
		func(ctx context.Context, c *kanidm.Client) ([]item, error) {
			tokens, err := c.APITokens(ctx, id)
			var out []item
			for _, t := range tokens {
				expiry := "Never"
				if t.Expiry != nil {
					expiry = unixTime(*t.Expiry)
				}
				out = append(out, item{t.TokenID, []string{"API token", t.Label, accessLabel(t.Purpose), unixTime(t.Issued), expiry}})
			}
			return out, err
		},
		func() {
			label := text("Label", "", "backup host")
			expiry := dateInput("Expires", "")
			write := toggle("Can write", false).help("Allow changes.")
			r.form("New API token", "Create", func() string {
				l := label.val()
				if l == "" {
					return "A label is required."
				}
				if msg := expiry.dateError(); msg != "" {
					return msg
				}
				when, err := parseTime(expiry.val())
				if err != nil {
					return err.Error()
				}
				var unix int64
				if when != "" {
					t, _ := time.Parse(time.RFC3339, when)
					unix = t.Unix()
				}
				var secret string
				rw := write.sw.On
				r.mint(cluster, "Create API token", true, func(ctx context.Context, c *kanidm.Client) (err error) {
					secret, err = c.NewAPIToken(ctx, id, l, unix, rw)
					return err
				}, func() {
					r.reveal("API token "+l+" on "+r.clusterLabel(cluster), "token", secret, "Shown only once. Store it now.")
				})
				return ""
			}, label, expiry, write)
		},
		func(tokenID string) {
			r.app.ConfirmDanger("Destroy API token", "Destroy this token of "+now().Get("name")+" on "+cluster+"? Whatever uses it stops working. It cannot be undone.", "Destroy", func() {
				r.run(cluster, "Destroy API token", true, func(ctx context.Context, c *kanidm.Client) error {
					return c.DeleteAPIToken(ctx, id, tokenID)
				}, nil)
			})
		})
}

// ownSession reports whether id is the session the app is signed in with.
func (r *Root) ownSession(id string) bool {
	_, c := r.signedIn()
	if c == nil {
		return false
	}
	s, ok := kanidm.ParseSession(c.Token())
	return ok && id != "" && s.ID == id
}

// sessions lists the login sessions of the account that now returns, newest
// first.
func (r *Root) sessions(cluster string, now func() kanidm.Entry) *manager {
	id := now().Get("uuid")
	cols := []ui.Column{{Title: "Issued", Width: 150}, {Title: "Expires", Width: 150}, {Title: "Access", Width: 150}, {Title: "Current", Width: 110}}
	m := r.newManager(cluster, "", cols,
		func(ctx context.Context, c *kanidm.Client) ([]item, error) {
			list, err := c.AuthSessions(ctx, id)
			slices.SortStableFunc(list, func(a, b kanidm.AuthSession) int { return cmp.Compare(b.Issued, a.Issued) })
			own, _ := kanidm.ParseSession(c.Token())
			var out []item
			for _, s := range list {
				expiry, current := "Never", ""
				switch {
				case s.State.Revoked:
					expiry = "Revoked"
				case s.State.Expiry != 0:
					expiry = unixTime(s.State.Expiry)
				}
				if s.SessionID == own.ID {
					current = "This session"
				}
				out = append(out, item{s.SessionID, []string{unixTime(s.Issued), expiry, accessLabel(s.Purpose), current}})
			}
			return out, err
		},
		nil,
		func(sessionID string) {
			msg := "Revoke this session of " + now().Get("name") + " on " + cluster + "?"
			if r.ownSession(sessionID) {
				msg += "\nThis app is using it: revoking it may sign this app out."
			}
			msg += "\nIt cannot be undone."
			r.app.ConfirmDanger("Revoke session", msg, "Revoke", func() {
				// Not run as a change: after the app's own session, a reload
				// would only be rejected.
				r.run(cluster, "Revoke session", false, func(ctx context.Context, c *kanidm.Client) error {
					err := c.DeleteAuthSession(ctx, id, sessionID)
					// Not run as a change, so a failure asks for the reload.
					if err != nil && !kanidm.Rejected(err) && !kanidm.NeedsWrite(err) {
						r.app.Post(func() { r.gen++ })
					}
					if err != nil {
						return writeError{err}
					}
					return nil
				}, func() {
					// Looked up again: entering write mode replaces the session.
					if r.ownSession(sessionID) {
						r.expired(func() { r.gen++ })
						return
					}
					r.gen++
					r.app.Toast("Revoke session: done")
				})
			})
		})
	m.removeName = "Revoke"
	// The server answers with an empty list, not an error.
	m.none = "None visible. Sign-ins with an API token are not listed here."
	return m
}

func (r *Root) generatePassword(cluster string, e kanidm.Entry, question string) {
	name := e.Get("name")
	r.app.ConfirmDanger("Generate password", question, "Generate", func() {
		var secret string
		r.mint(cluster, "Generate password", true, func(ctx context.Context, c *kanidm.Client) (err error) {
			secret, err = c.GeneratePassword(ctx, e.Get("uuid"))
			return err
		}, func() {
			r.reveal("Password of "+name+" on "+r.clusterLabel(cluster), "password", secret, "Shown only once. Store it now.")
		})
	})
}

// deleteEntry deletes any kind of entry after a confirmation.
func (r *Root) deleteEntry(cluster string, e kanidm.Entry) {
	kind, id, name := e.Get(kindAttr), e.Get("uuid"), e.Get("name")
	r.app.ConfirmDanger("Delete "+name, "Delete "+name+" ("+e.Get("spn")+") from "+cluster+"?", "Delete", func() {
		if kind == kanidm.OAuth2 {
			id = name // this API addresses clients by name
		}
		r.record(cluster, "Delete "+name, deletion(kind, e.Get("uuid"), func(ctx context.Context, c *kanidm.Client) error {
			return c.Delete(ctx, kind, id)
		}), nil)
	})
}
