package app

import (
	"context"
	"fmt"
	"maps"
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
			{Label: "Person...", Do: func() { r.newPerson(cluster) }},
			{Label: "Service account...", Do: func() { r.newServiceAccount(cluster) }},
		}
	}
	p.actions = r.userActions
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
	items := []ui.MenuItem{
		do("Edit...", r.editAccount),
		do("Validity...", r.editValidity),
		do("Add to group...", r.addToGroup),
		do("Access...", r.access),
		do("SSH keys...", r.sshKeys),
		do("POSIX...", r.posix),
		{Separator: true},
	}
	if e.Get(kindAttr) == kanidm.Person {
		items = append(items,
			do("Password reset link...", r.resetLink),
			do("Email reset link...", r.resetEmail),
			do("Credential status...", r.credentials),
			do("POSIX password...", r.unixPassword),
		)
	} else {
		items = append(items,
			do("API tokens...", r.apiTokens),
			do("Generate password...", r.generatePassword),
		)
	}
	return append(items, ui.MenuItem{Separator: true}, do("Delete...", r.deleteEntry))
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

func (r *Root) editAccount(cluster string, e kanidm.Entry) {
	if e.Get(kindAttr) == kanidm.Person { // nothing to pick: persons manage themselves
		r.editAccountForm(cluster, e, nil)
		return
	}
	r.withEntries(cluster, func(all []kanidm.Entry) { r.editAccountForm(cluster, e, all) })
}

func (r *Root) editAccountForm(cluster string, e kanidm.Entry, all []kanidm.Entry) {
	labels := [][2]string{{"name", "Name"}, {"displayname", "Display name"}, {"mail", "Email (first)"}}
	if e.Get(kindAttr) == kanidm.Person {
		labels = append(labels, [2]string{"legalname", "Legal name"})
	} else {
		labels = append(labels, [2]string{"entry_managed_by", "Managed by"})
	}
	kind, id := e.Get(kindAttr), e.Get("uuid")
	byName := map[string]*input{}
	var inputs []*input
	for _, f := range labels {
		in := text(f[1], e.Get(f[0]), "")
		if f[0] == managedBy {
			in = managerPick(e.Get(f[0]), "", all)
		}
		byName[f[0]], inputs = in, append(inputs, in)
	}
	var unix *input // offered while the account has no POSIX settings
	if !isPosix(e) {
		unix = toggle("POSIX", false)
		inputs = append(inputs, unix)
	}
	r.form("Edit "+e.Get("name"), "Save", func() string {
		patch := changed(e, byName)
		enable := unix != nil && unix.sw.On
		if len(patch) == 0 && !enable {
			return ""
		}
		if v, ok := patch["name"]; ok && len(v) == 0 {
			return "Name cannot be empty."
		}
		save := func(ctx context.Context, c *kanidm.Client) error {
			if len(patch) > 0 {
				if err := c.Patch(ctx, kind, id, patch); err != nil {
					return err
				}
			}
			if !enable {
				return nil
			}
			err := c.UnixExtend(ctx, kind, id, nil, "")
			if err != nil && len(patch) > 0 {
				return partly(slices.Sorted(maps.Keys(patch)), []string{"POSIX"}, err)
			}
			return err
		}
		do := attrsChange(kind, id, slices.Sorted(maps.Keys(patch)), save)
		if enable {
			do = func(ctx context.Context, c *kanidm.Client) (call, error) { return nil, save(ctx, c) }
		}
		r.record(cluster, "Save "+e.Get("name"), do, nil)
		return ""
	}, inputs...)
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
			r.app.ConfirmDanger("Remove POSIX", "Remove POSIX from "+e.Get("name")+" on "+cluster+"? "+lost, "Remove", func() {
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
				r.run(cluster, what, true, func(ctx context.Context, c *kanidm.Client) error {
					return c.UnixExtend(ctx, kind, id, nil, "")
				}, nil)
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
		if name == "gidnumber" || name == "loginshell" {
			r.run(cluster, what, true, put, nil)
			return
		}
		r.record(cluster, what, attrsChange(kind, id, []string{name}, put), nil)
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

// partly says how far a save made of several requests got before err. What is
// left may include a request the server applied but did not answer.
func partly(saved, left []string, err error) error {
	if len(saved) == 0 {
		return fmt.Errorf("%s: %w", strings.Join(left, ", "), err)
	}
	return fmt.Errorf("saved: %s\nnot confirmed: %s\n%w", strings.Join(saved, ", "), strings.Join(left, ", "), err)
}

func (r *Root) editValidity(cluster string, e kanidm.Entry) {
	from := text("Valid from", e.Get("account_valid_from"), "YYYY-MM-DD, empty: always")
	to := text("Expires", e.Get("account_expire"), "YYYY-MM-DD, empty: never")
	r.form("Validity of "+e.Get("name"), "Save", func() string {
		f, err := parseTime(from.val())
		if err != nil {
			return err.Error()
		}
		t, err := parseTime(to.val())
		if err != nil {
			return err.Error()
		}
		r.record(cluster, "Set validity", attrsChange(e.Get(kindAttr), e.Get("uuid"), []string{"account_valid_from", "account_expire"}, func(ctx context.Context, c *kanidm.Client) error {
			return setAttrs(ctx, c, e, map[string]string{"account_valid_from": f, "account_expire": t})
		}), nil)
		return ""
	}, from, to)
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
		group := pick("Group", "", "type to filter", names)
		r.form("Add "+e.Get("name")+" to a group", "Add", func() string {
			g := group.val()
			if g == "" {
				return "Choose a group."
			}
			r.record(cluster, "Add to "+g, attrsChange(kanidm.Group, g, []string{"member"}, func(ctx context.Context, c *kanidm.Client) error {
				return c.AddAttr(ctx, kanidm.Group, g, "member", e.Get("uuid"))
			}), nil)
			return ""
		}, group)
	})
}

func (r *Root) sshKeys(cluster string, e kanidm.Entry) {
	kind, id, name := e.Get(kindAttr), e.Get("uuid"), e.Get("name")
	r.manage("SSH keys of "+name, []ui.Column{{Title: "Label", Width: 160}, {Title: "Key", Width: 460}},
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
				r.record(cluster, "Add SSH key", sshKeyChange(kind, id, t, func(ctx context.Context, c *kanidm.Client) error {
					return c.AddSSHKey(ctx, kind, id, t, k)
				}), nil)
				return ""
			}, tag, key)
		},
		func(tag string) {
			r.app.ConfirmDanger("Remove SSH key", "Remove the key \""+tag+"\" from "+name+" on "+cluster+"?", "Remove", func() {
				r.record(cluster, "Remove SSH key", sshKeyChange(kind, id, tag, func(ctx context.Context, c *kanidm.Client) error {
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

// posix enables POSIX attributes on an account or group, or changes them.
func (r *Root) posix(cluster string, e kanidm.Entry) {
	kind, id := e.Get(kindAttr), e.Get("uuid")
	gid := text("GID number", e.Get("gidnumber"), "empty: chosen by the server")
	inputs := []*input{gid}
	var shell *input
	if kind != kanidm.Group {
		shell = suggest("Login shell", e.Get("loginshell"), "/bin/bash", shells)
		inputs = append(inputs, shell)
	}
	r.form("POSIX settings of "+e.Get("name"), "Save", func() string {
		g, err := parseGID(gid.val())
		if err != nil {
			return err.Error()
		}
		sh := ""
		if shell != nil {
			sh = shell.val()
		}
		r.run(cluster, "Set POSIX", true, func(ctx context.Context, c *kanidm.Client) error {
			return c.UnixExtend(ctx, kind, id, g, sh)
		}, nil)
		return ""
	}, inputs...)
}

func (r *Root) unixPassword(cluster string, e kanidm.Entry) {
	pass, again := secretText("New password"), secretText("Again")
	r.form("POSIX password of "+e.Get("name")+" (empty removes it)", "Save", func() string {
		p := pass.field.Text
		if p != again.field.Text {
			return "The passwords differ."
		}
		r.run(cluster, "Set POSIX password", true, func(ctx context.Context, c *kanidm.Client) error {
			return c.SetUnixPassword(ctx, e.Get("uuid"), p)
		}, nil)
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
		r.run(cluster, "Create reset link", false, func(ctx context.Context, c *kanidm.Client) (err error) {
			tok, err = c.ResetIntent(ctx, e.Get("uuid"), ttl)
			return err
		}, func() {
			link := r.globalURL(cluster) + "/ui/reset?token=" + url.QueryEscape(tok.Token)
			r.reveal("Reset link for "+e.Get("name"), "link", link,
				"Send this to "+e.Get("name")+" privately: anyone with the link can set the account's credentials. It expires "+unixTime(tok.Expiry)+".")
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

func (r *Root) credentials(cluster string, e kanidm.Entry) {
	var creds []kanidm.Credential
	r.run(cluster, "Credential status", false, func(ctx context.Context, c *kanidm.Client) (err error) {
		creds, err = c.Credentials(ctx, e.Get("uuid"))
		return err
	}, func() {
		var b strings.Builder
		for _, cr := range creds {
			b.WriteString(string(cr.Type) + "\n")
		}
		if len(creds) == 0 {
			b.WriteString("No credentials.")
		}
		r.listing("Credentials of "+e.Get("name"), b.String())
	})
}

func unixTime(s int64) string { return time.Unix(s, 0).Format("2006-01-02 15:04") }

func (r *Root) apiTokens(cluster string, e kanidm.Entry) {
	id, name := e.Get("uuid"), e.Get("name")
	cols := []ui.Column{{Title: "Label", Width: 200}, {Title: "Access", Width: 100}, {Title: "Issued", Width: 150}, {Title: "Expires", Width: 150}}
	r.manage("API tokens of "+name, cols,
		func(ctx context.Context, c *kanidm.Client) ([]item, error) {
			tokens, err := c.APITokens(ctx, id)
			var out []item
			for _, t := range tokens {
				expiry, purpose := "never", t.Purpose
				if t.Expiry != nil {
					expiry = unixTime(*t.Expiry)
				}
				if purpose == "" {
					purpose = "readonly"
				}
				out = append(out, item{t.TokenID, []string{t.Label, purpose, unixTime(t.Issued), expiry}})
			}
			return out, err
		},
		func() {
			label := text("Label", "", "backup host")
			expiry := text("Expires", "", "YYYY-MM-DD, empty: never")
			write := toggle("Can write", false)
			r.form("New API token", "Create", func() string {
				l := label.val()
				if l == "" {
					return "A label is required."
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
				r.run(cluster, "Create API token", true, func(ctx context.Context, c *kanidm.Client) (err error) {
					secret, err = c.NewAPIToken(ctx, id, l, unix, rw)
					return err
				}, func() { r.reveal("API token "+l, "token", secret, "Shown only once. Store it now.") })
				return ""
			}, label, expiry, write)
		},
		func(tokenID string) {
			r.app.ConfirmDanger("Destroy API token", "Destroy this token of "+name+" on "+cluster+"? Whatever uses it stops working.", "Destroy", func() {
				r.run(cluster, "Destroy API token", true, func(ctx context.Context, c *kanidm.Client) error {
					return c.DeleteAPIToken(ctx, id, tokenID)
				}, nil)
			})
		})
}

func (r *Root) generatePassword(cluster string, e kanidm.Entry) {
	name := e.Get("name")
	r.app.ConfirmDanger("Generate password", "Replace the password of "+name+" on "+cluster+"? The old one stops working.", "Generate", func() {
		var secret string
		r.run(cluster, "Generate password", true, func(ctx context.Context, c *kanidm.Client) (err error) {
			secret, err = c.GeneratePassword(ctx, e.Get("uuid"))
			return err
		}, func() { r.reveal("Password of "+name, "password", secret, "Shown only once. Store it now.") })
	})
}

// deleteEntry deletes any kind of entry after a confirmation.
func (r *Root) deleteEntry(cluster string, e kanidm.Entry) {
	kind, id, name := e.Get(kindAttr), e.Get("uuid"), e.Get("name")
	r.app.ConfirmDanger("Delete "+name, "Delete "+name+" ("+e.Get("spn")+") from "+cluster+"?", "Delete", func() {
		if kind == kanidm.OAuth2 {
			id = name // this API addresses clients by name
		}
		r.record(cluster, "Delete "+name, deletion(e.Get("uuid"), func(ctx context.Context, c *kanidm.Client) error {
			return c.Delete(ctx, kind, id)
		}), nil)
	})
}
