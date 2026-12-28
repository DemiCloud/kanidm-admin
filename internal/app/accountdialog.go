package app

import (
	"context"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/DemiCloud/DemiGlass/ui"
	"github.com/DemiCloud/kanidm-admin/internal/kanidm"
)

// The tabs of an account dialog.
const (
	tabDetails = iota
	tabGroups
	tabCredentials
	tabSSHKeys
)

const sessionsTitle = "Sessions"

// accountDialog shows one person or service account in tabs, and edits it.
type accountDialog struct {
	r       *Root
	cluster string
	entry   kanidm.Entry // as last loaded; the fields are compared with it
	d       *ui.Dialog
	tabs    ui.Tabs

	name, display, mail, other *input // other: legal name or managed by
	from, expires              *input
	posix, gid, shell          *input
	details, unix              *formView
	attrs                      [][2]string

	groups, creds, keys, sessions, certs *manager // each made when its tab is first shown
	radius                               *radiusView
}

// openAccount opens the account. A service account waits for the names its
// manager picker offers.
func (r *Root) openAccount(cluster string, e kanidm.Entry) {
	if e.Get(kindAttr) == kanidm.Person { // nothing to pick: persons manage themselves
		r.newAccountDialog(cluster, e, nil)
		return
	}
	r.withEntries(cluster, func(all []kanidm.Entry) { r.newAccountDialog(cluster, e, all) })
}

func (d *accountDialog) person() bool { return d.entry.Get(kindAttr) == kanidm.Person }

// otherAttr is the attribute only this kind of account has among the details.
func (d *accountDialog) otherAttr() string {
	if d.person() {
		return "legalname"
	}
	return managedBy
}

func (d *accountDialog) title() string {
	if d.person() {
		return "Person " + d.entry.Get("name")
	}
	return "Service account " + d.entry.Get("name")
}

// personWidth fits the eight tabs a person with POSIX can have.
const personWidth = 820

func (r *Root) newAccountDialog(cluster string, e kanidm.Entry, all []kanidm.Entry) {
	d := &accountDialog{r: r, cluster: cluster, entry: e, attrs: attributeRows(e)}
	d.name = text("Name", e.Get("name"), "")
	d.display = text("Display name", e.Get("displayname"), "")
	d.mail = text("Email (first)", e.Get("mail"), "")
	if d.person() {
		d.other = text("Legal name", e.Get("legalname"), "")
	} else {
		d.other = managerPick(e.Get(managedBy), "", all)
	}
	d.from = dateInput("Valid from", e.Get("account_valid_from"))
	d.expires = dateInput("Expires", e.Get("account_expire"))
	d.posix = toggle("POSIX", isPosix(e)).help("Unix user ID and login shell for Linux and macOS sign-in.")
	d.lockPosix()
	d.gid = text("GID number", e.Get("gidnumber"), "empty: chosen by the server")
	d.shell = suggest("Login shell", e.Get("loginshell"), "/bin/bash", shells)
	d.details = &formView{inputs: []*input{d.name, d.display, d.mail, d.other, d.from, d.expires, d.posix}}
	d.unix = &formView{inputs: []*input{d.gid, d.shell}}

	d.tabs = ui.Tabs{
		Titles:   []string{"Details", "Groups", "Credentials", "SSH keys", "All attributes"},
		Pages:    []ui.View{padded{d.details}, nil, nil, nil, padded{r.attrTable(func() [][2]string { return d.attrs })}},
		OnChange: func(int) { d.show() },
	}
	added := []string{sessionsTitle}
	if d.person() { // the server shows a person's sessions to nobody else
		added = []string{certificatesTitle, radiusTitle}
	}
	at := len(d.tabs.Titles) - 1 // before All attributes
	d.tabs.Titles = slices.Insert(d.tabs.Titles, at, added...)
	d.tabs.Pages = slices.Insert(d.tabs.Pages, at, make([]ui.View, len(added))...)
	d.d = &ui.Dialog{Title: d.title(), Body: d, BodySize: ui.Size{W: personWidth, H: 420}}
	d.unixButtons()
	posixTab(&d.tabs, d.posix.sw.On, padded{d.unix})
	d.show()
	d.d.Open(r.app)
}

// lockPosix keeps a service account from switching POSIX off: the server does
// not let it.
func (d *accountDialog) lockPosix() {
	d.posix.sw.Disabled = !d.person() && isPosix(d.entry)
	if d.posix.sw.Disabled {
		d.posix.sw.On = true
	}
}

// show sets up the tab that was chosen. A list is made, and so loaded, only
// once its tab is shown.
func (d *accountDialog) show() {
	d.details.focused, d.unix.focused = false, false
	d.d.Right = []ui.DialogButton{{Label: "Close", Cancel: true}}
	list := func(m **manager, build func() *manager) {
		if *m == nil {
			*m = build()
			d.tabs.Pages[d.tabs.Selected] = padded{*m}
		}
	}
	now := func() kanidm.Entry { return d.entry }
	save := ui.DialogButton{Label: "Save", Default: true, Keep: true, Do: d.save}
	if d.tabs.Titles[d.tabs.Selected] == posixTitle {
		d.d.Right = append(d.d.Right, save)
		return
	}
	if d.tabs.Titles[d.tabs.Selected] == sessionsTitle {
		list(&d.sessions, func() *manager { return d.r.sessions(d.cluster, now) })
		return
	}
	if d.tabs.Titles[d.tabs.Selected] == certificatesTitle {
		list(&d.certs, func() *manager { return d.r.certificates(d.cluster, now) })
		return
	}
	if d.tabs.Titles[d.tabs.Selected] == radiusTitle {
		if d.radius == nil {
			d.radius = d.r.radius(d.cluster, now)
			d.tabs.Pages[d.tabs.Selected] = padded{d.radius}
		}
		return
	}
	switch d.tabs.Selected {
	case tabDetails:
		d.d.Right = append(d.d.Right, save)
	case tabGroups:
		list(&d.groups, d.groupList)
	case tabCredentials:
		list(&d.creds, func() *manager {
			if d.person() {
				m := d.r.credentials(d.cluster, d.entry)
				m.extra = d.credentialButtons()
				return m
			}
			return d.r.serviceCredentials(d.cluster, now)
		})
	case tabSSHKeys:
		list(&d.keys, func() *manager { return d.r.sshKeys(d.cluster, now) })
	}
}

func (d *accountDialog) credentialButtons() []button {
	return []button{
		{"Generate Reset Link", func() { d.r.resetLink(d.cluster, d.entry) }},
		{"Email Reset Link", func() { d.r.resetEmail(d.cluster, d.entry) }},
	}
}

// unixButtons offers a person's POSIX password, once POSIX is saved.
func (d *accountDialog) unixButtons() {
	if !d.person() {
		return
	}
	var do func()
	if isPosix(d.entry) {
		do = func() { d.r.unixPassword(d.cluster, d.entry) }
	}
	d.unix.buttons = []button{{"POSIX password", do}}
}

// groupLoad lists the groups of e, which the goroutine gets as it was.
func groupLoad(e kanidm.Entry) func(context.Context, *kanidm.Client) ([]item, error) {
	return func(ctx context.Context, c *kanidm.Client) ([]item, error) {
		groups, err := c.Groups(ctx)
		if err != nil {
			return nil, err
		}
		var out []item
		for _, row := range accessRows(e, groups) {
			out = append(out, item{row[0], row[:]})
		}
		return out, nil
	}
}

func (d *accountDialog) groupList() *manager {
	cols := []ui.Column{{Title: "Group", Width: 240}, {Title: "How", Width: 300}, {Title: "Privileged", Width: 90}}
	return d.r.newManager(d.cluster, "Add to Group", cols, groupLoad(d.entry),
		func() { d.r.addToGroup(d.cluster, d.entry) }, nil)
}

// sameTime reports whether two dates, as typed or as loaded, are one instant.
func sameTime(a, b string) bool {
	if a == b {
		return true
	}
	parse := func(s string) (time.Time, error) {
		s, err := parseTime(s)
		if err != nil {
			return time.Time{}, err
		}
		return time.Parse(time.RFC3339, s)
	}
	x, errX := parse(a)
	y, errY := parse(b)
	return errX == nil && errY == nil && x.Equal(y)
}

// sync takes over what was reloaded, leaving fields that were typed in alone.
func (d *accountDialog) sync() {
	p := d.r.users
	if p.cluster != d.cluster || p.loading || p.gen != d.r.gen {
		return
	}
	i := slices.IndexFunc(p.all, func(e kanidm.Entry) bool { return e.Get("uuid") == d.entry.Get("uuid") })
	if i < 0 {
		return
	}
	now, old := p.all[i], d.entry
	if maps.EqualFunc(now.Attrs, old.Attrs, slices.Equal) {
		return
	}
	d.entry, d.attrs = now, attributeRows(now)
	d.d.Title = d.title()
	follow := func(in *input, attr string) {
		if in.val() == old.Get(attr) {
			in.set(now.Get(attr))
		}
	}
	follow(d.name, "name")
	follow(d.display, "displayname")
	follow(d.mail, "mail")
	follow(d.other, d.otherAttr())
	follow(d.gid, "gidnumber")
	follow(d.shell, "loginshell")
	// The server may write a date another way than it was typed.
	date := func(in *input, attr string) {
		if in.dateError() == "" && (sameTime(in.val(), old.Get(attr)) || sameTime(in.val(), now.Get(attr))) {
			in.set(now.Get(attr))
		}
	}
	date(d.from, "account_valid_from")
	date(d.expires, "account_expire")
	if d.posix.sw.On == isPosix(old) {
		d.posix.sw.On = isPosix(now)
	}
	d.lockPosix()
	d.unixButtons()
	if d.groups != nil {
		d.groups.load = groupLoad(now)
		d.groups.refresh()
	}
}

// Draw implements ui.View.
func (d *accountDialog) Draw(c *ui.Canvas, r ui.Rect) {
	d.sync()
	if posixTab(&d.tabs, d.posix.sw.On, padded{d.unix}) {
		d.show()
	}
	d.tabs.Draw(c, r)
}

// Event implements ui.View.
func (d *accountDialog) Event(e ui.Event) bool { return d.tabs.Event(e) }

// save writes the details that differ from the entry, after one confirmation
// of everything that needs it.
func (d *accountDialog) save() {
	r, cluster, e := d.r, d.cluster, d.entry
	kind, id, what := e.Get(kindAttr), e.Get("uuid"), "Save "+e.Get("name")
	fail := func(msg string) { r.app.Alert(what, msg) }
	if d.name.val() == "" {
		fail("Name cannot be empty.")
		return
	}
	patch := changed(e, map[string]*input{
		"name": d.name, "displayname": d.display, "mail": d.mail, d.otherAttr(): d.other,
	})

	set := map[string]string{} // written one attribute at a time
	var warnings []string
	for _, in := range []*input{d.from, d.expires} {
		if msg := in.dateError(); msg != "" {
			fail(msg)
			return
		}
	}
	for _, f := range []struct {
		in           *input
		attr, effect string
	}{
		{d.from, "account_valid_from", "Clearing Valid from makes the account valid at once."},
		{d.expires, "account_expire", "Clearing Expires means the account never expires; an expired one can sign in again."},
	} {
		if sameTime(f.in.val(), e.Get(f.attr)) {
			continue
		}
		t, err := parseTime(f.in.val())
		if err != nil {
			fail(err.Error())
			return
		}
		set[f.attr] = t
		if t == "" {
			warnings = append(warnings, f.effect)
		}
	}

	on, was := d.posix.sw.On, isPosix(e)
	var gid *uint32
	shell := d.shell.val()
	extend := false
	switch {
	case on:
		var err error
		if gid, err = parseGID(d.gid.val()); err != nil {
			fail(err.Error())
			return
		}
		if was && gid == nil {
			fail("The GID number cannot be empty.")
			return
		}
		newShell := shell != e.Get("loginshell")
		if was && newShell && shell == "" {
			set["loginshell"] = ""
		}
		extend = !was || d.gid.val() != e.Get("gidnumber") || newShell && shell != ""
		if was && !newShell {
			shell = "" // left as it is
		}
		if !was && !d.person() {
			warnings = append(warnings, "POSIX cannot be disabled again on a service account.")
		}
	}
	remove := was && !on

	apply := func() {
		names := slices.Sorted(maps.Keys(patch))
		single := slices.Sorted(maps.Keys(set))
		rest := slices.Clone(single)
		if extend {
			rest = append(rest, "POSIX")
		}
		write := func(ctx context.Context, c *kanidm.Client) error {
			if len(patch) > 0 {
				if err := c.Patch(ctx, kind, id, patch); err != nil {
					return err
				}
			}
			if err := setAttrs(ctx, c, e, set); err != nil {
				if len(patch) > 0 {
					return partly(names, rest, err)
				}
				return err
			}
			if !extend {
				return nil
			}
			err := c.UnixExtend(ctx, kind, id, gid, shell)
			if done := slices.Concat(names, single); err != nil && len(done) > 0 {
				return partly(done, []string{"POSIX"}, err)
			}
			return err
		}
		sent, want := slices.Concat(names, single), maps.Clone(patch)
		for n, v := range set {
			want[n] = attrValues(v)
		}
		if extend {
			sent, want["gidnumber"] = append(sent, "gidnumber"), attrValues(d.gid.val())
			if shell != "" {
				sent, want["loginshell"] = append(sent, "loginshell"), attrValues(shell)
			}
		}
		k := entryCheck(cluster, kind, e, sent, want)
		k.stale = d.revert
		r.confirmChanges(what, k, func() {
			write = r.guard(k, write)
			switch undoable := slices.Concat(names, single); {
			case len(undoable) > 0:
				r.record(cluster, what, attrsChange(kind, id, undoable, write), nil)
			case extend: // POSIX settings cannot be undone
				r.run(cluster, what, true, write, nil)
			case !remove:
				r.app.Toast("Nothing to save")
			}
			if remove {
				// On again, so that Cancel leaves it on. The reload after a
				// removal turns it off.
				d.posix.sw.On = true
				r.saveCell(cluster, e, "posix", "No") // asks first
			}
		})
	}

	// Posted, so that the confirmation has closed before anything opens.
	ok := func() { r.app.Post(apply) }
	v, renamed := patch["name"]
	var ask []string
	label, title := "Save", what
	if renamed {
		ask = append(ask, "Rename "+e.Get("name")+" to "+strings.Join(v, "")+" on "+cluster+"?")
		label, title = "Rename", "Rename"
	} else if len(warnings) > 0 {
		ask = append(ask, "Save "+strconv.Quote(e.Get("name"))+" on "+cluster+"?")
	}
	msg := strings.Join(append(ask, warnings...), "\n")
	switch {
	case len(warnings) > 0:
		r.app.ConfirmDanger(title, msg, label, ok)
	case renamed:
		r.app.Confirm(title, msg, label, ok)
	default:
		apply()
	}
}

// revert puts the fields of attributes changed elsewhere back to what was loaded.
func (d *accountDialog) revert(names []string) {
	revert(names, d.entry, map[string]*input{
		"name": d.name, "displayname": d.display, "mail": d.mail, d.otherAttr(): d.other,
		"account_valid_from": d.from, "account_expire": d.expires, "gidnumber": d.gid, "loginshell": d.shell,
	})
	if slices.Contains(names, "gidnumber") {
		d.posix.sw.On = isPosix(d.entry)
	}
}
