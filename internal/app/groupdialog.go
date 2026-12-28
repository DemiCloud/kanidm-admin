package app

import (
	"context"
	"maps"
	"slices"

	"github.com/DemiCloud/DemiGlass/ui"
	"github.com/DemiCloud/kanidm-admin/internal/kanidm"
)

// groupDialog shows one group in tabs, and edits it.
type groupDialog struct {
	r       *Root
	cluster string
	entry   kanidm.Entry // as last loaded; the fields are compared with it
	d       *ui.Dialog
	tabs    ui.Tabs

	name, desc, mail, manager, gid *input
	posix                          *input
	policy                         []*input
	details, unix, rules           *formView
	attrs                          [][2]string
}

// openGroup opens the group once the names its pickers offer are loaded.
func (r *Root) openGroup(cluster string, e kanidm.Entry) {
	r.withEntries(cluster, func(all []kanidm.Entry) { r.newGroupDialog(cluster, e, all) })
}

func (r *Root) newGroupDialog(cluster string, e kanidm.Entry, all []kanidm.Entry) {
	g := &groupDialog{r: r, cluster: cluster, entry: e, attrs: attributeRows(e)}
	g.name = text("Name", e.Get("name"), "")
	g.desc = text("Description", e.Get("description"), "")
	g.mail = text("Email (first)", e.Get("mail"), "")
	g.manager = managerPick(e.Get("entry_managed_by"), "", all)
	g.posix = toggle("POSIX", isPosix(e)).help("Unix group ID for Linux and macOS.")
	g.gid = text("GID number", e.Get("gidnumber"), "empty: chosen by the server").help("The Unix group ID.")
	g.details = &formView{inputs: []*input{g.name, g.desc, g.mail, g.manager, g.posix}}
	g.unix = &formView{inputs: []*input{g.gid}}
	for _, a := range policy {
		in := text(a.label, e.Get(a.attr), a.hint+", empty: unset")
		if a.options != nil {
			in = choice(a.label, e.Get(a.attr), a.options)
		}
		g.policy = append(g.policy, in.help(a.tip))
	}
	g.rules = &formView{inputs: g.policy}

	g.tabs = ui.Tabs{
		Titles:   []string{"Details", "Members", "Policy", "All attributes"},
		Pages:    []ui.View{padded{g.details}, padded{r.memberList(cluster, e)}, padded{g.rules}, padded{r.attrTable(func() [][2]string { return g.attrs })}},
		OnChange: func(int) { g.show() },
	}
	g.d = &ui.Dialog{Title: "Group " + e.Get("name"), Body: g, BodySize: ui.Size{W: 640, H: 360}}
	posixTab(&g.tabs, g.posix.sw.On, padded{g.unix})
	g.show()
	g.d.Open(r.app)
}

// posixTitle is the tab an account or group has while POSIX is on.
const posixTitle = "POSIX"

// posixTab adds or takes away that tab, before the last one, so that the tabs
// in front keep their places. It reports whether another tab became current.
func posixTab(t *ui.Tabs, on bool, page ui.View) bool {
	at := slices.Index(t.Titles, posixTitle)
	if on == (at >= 0) {
		return false
	}
	was := t.Titles[t.Selected]
	if on {
		at = len(t.Titles) - 1
		t.Titles = slices.Insert(t.Titles, at, posixTitle)
		t.Pages = slices.Insert(t.Pages, at, page)
		if t.Selected >= at {
			t.Selected++
		}
	} else {
		t.Titles = slices.Delete(t.Titles, at, at+1)
		t.Pages = slices.Delete(t.Pages, at, at+1)
		switch {
		case was == posixTitle:
			t.Selected = 0 // back to where the switch is
		case t.Selected > at:
			t.Selected--
		}
	}
	return t.Titles[t.Selected] != was
}

// attrTable lists every attribute value of the entry a dialog shows.
func (r *Root) attrTable(rows func() [][2]string) tableView {
	table := &ui.Table{
		Columns: []ui.Column{{Title: "Attribute", Width: 200}, {Title: "Value", Width: 400}},
		Len:     func() int { return len(rows()) },
		Cell:    func(row, col int) string { return rows()[row][col] },
	}
	table.OnMenu = func(row int) []ui.MenuItem {
		if row < 0 {
			return nil
		}
		return []ui.MenuItem{{Label: "Copy value", Do: func() { r.app.SetClipboard(rows()[row][1]) }}}
	}
	return tableView{table}
}

// padded keeps a page off the tab strip.
type padded struct{ v ui.View }

func (p padded) Draw(c *ui.Canvas, r ui.Rect) {
	gap := c.Rows(10, 0)
	p.v.Draw(c, ui.Rect{X: r.X, Y: r.Y + gap, W: r.W, H: r.H - gap})
}
func (p padded) Event(e ui.Event) bool { return p.v.Event(e) }

// show sets up the tab that was chosen: its buttons and focus.
func (g *groupDialog) show() {
	g.details.focused, g.unix.focused, g.rules.focused = false, false, false
	g.d.Right = []ui.DialogButton{{Label: "Close", Cancel: true}}
	var save func()
	switch g.tabs.Titles[g.tabs.Selected] {
	case "Details", posixTitle:
		save = g.saveDetails
	case "Policy":
		save = g.savePolicy
		g.d.Right = append(g.d.Right,
			ui.DialogButton{Label: "Set CA list…", Keep: true, Do: func() { g.r.chooseCAList(g.cluster, g.entry) }},
			ui.DialogButton{Label: "Clear CA list", Keep: true, Do: func() { g.r.clearCAList(g.cluster, g.entry) }})
	default:
		return
	}
	g.d.Right = append(g.d.Right, ui.DialogButton{Label: "Save", Default: true, Keep: true, Do: save})
}

// sync takes over what was reloaded, leaving fields that were typed in alone.
func (g *groupDialog) sync() {
	p := g.r.groups
	if p.cluster != g.cluster || p.loading || p.gen != g.r.gen {
		return
	}
	i := slices.IndexFunc(p.all, func(e kanidm.Entry) bool { return e.Get("uuid") == g.entry.Get("uuid") })
	if i < 0 {
		return
	}
	now, old := p.all[i], g.entry
	if maps.EqualFunc(now.Attrs, old.Attrs, slices.Equal) {
		return
	}
	g.entry, g.attrs = now, attributeRows(now)
	g.d.Title = "Group " + now.Get("name")
	follow := func(in *input, attr string) {
		if in.val() == old.Get(attr) {
			in.set(now.Get(attr))
		}
	}
	follow(g.name, "name")
	follow(g.desc, "description")
	follow(g.mail, "mail")
	follow(g.manager, "entry_managed_by")
	follow(g.gid, "gidnumber")
	for i, a := range policy {
		follow(g.policy[i], a.attr)
	}
	if g.posix.sw.On == isPosix(old) {
		g.posix.sw.On = isPosix(now)
	}
}

// Draw implements ui.View.
func (g *groupDialog) Draw(c *ui.Canvas, r ui.Rect) {
	g.sync()
	if posixTab(&g.tabs, g.posix.sw.On, padded{g.unix}) {
		g.show()
	}
	g.tabs.Draw(c, r)
}

// Event implements ui.View.
func (g *groupDialog) Event(e ui.Event) bool { return g.tabs.Event(e) }

func (g *groupDialog) saveDetails() {
	e, on := g.entry, g.posix.sw.On
	fail := func(msg string) { g.r.app.Alert("Save "+e.Get("name"), msg) }
	if g.name.val() == "" {
		fail("Name cannot be empty.")
		return
	}
	gid, err := parseGID(g.gid.val())
	if err != nil {
		fail(err.Error())
		return
	}
	if on && isPosix(e) && gid == nil {
		fail("The GID number cannot be empty.")
		return
	}
	want := map[string]string{
		"description": g.desc.val(), "mail": g.mail.val(),
		"entry_managed_by": g.manager.val(), "name": g.name.val(),
	}
	changed := slices.ContainsFunc(slices.Collect(maps.Keys(want)), func(n string) bool { return want[n] != e.Get(n) })
	extend := on && (!isPosix(e) || g.gid.val() != e.Get("gidnumber"))
	apply := func() {
		// What follows the write, or all there is to do without one.
		then := func() {
			switch {
			case !on && isPosix(e):
				g.posix.sw.On = true                      // Cancel leaves it on; a removal's reload turns it off
				g.r.saveCell(g.cluster, e, "posix", "No") // asks first
			case !changed && !extend:
				g.r.app.Toast("Nothing to save")
			}
		}
		if changed || extend {
			id := e.Get("uuid")
			sent, values := []string{}, kanidm.Attrs{}
			for _, n := range slices.Sorted(maps.Keys(want)) {
				if want[n] != e.Get(n) {
					sent, values[n] = append(sent, n), attrValues(want[n])
				}
			}
			if extend {
				sent, values["gidnumber"] = append(sent, "gidnumber"), attrValues(g.gid.val())
			}
			k := entryCheck(g.cluster, kanidm.Group, e, sent, values)
			k.stale = g.revert
			g.r.confirmChanges("Save "+e.Get("name"), k, func() {
				write := g.r.guard(k, func(ctx context.Context, c *kanidm.Client) error {
					if err := setAttrs(ctx, c, e, want); err != nil || !extend {
						return err
					}
					err := c.UnixExtend(ctx, kanidm.Group, id, gid, "")
					if err != nil && changed {
						return partly([]string{"details"}, []string{"POSIX"}, err)
					}
					return err
				})
				g.r.record(g.cluster, "Save "+e.Get("name"), attrsChange(kanidm.Group, id, slices.Sorted(maps.Keys(want)), write), nil)
				then()
			})
			return
		}
		then()
	}
	if old, now := e.Get("name"), want["name"]; now != old {
		g.r.app.Confirm("Rename", "Rename "+old+" to "+now+" on "+g.cluster+"?", "Rename", func() {
			g.r.app.Post(apply) // once the confirmation has closed
		})
		return
	}
	apply()
}

func (g *groupDialog) savePolicy() {
	want := map[string]string{}
	for i, a := range policy {
		want[a.attr] = g.policy[i].val()
	}
	g.r.savePolicy(g.cluster, g.entry, want, g.revert)
}

// revert puts the fields of attributes changed elsewhere back to what was loaded.
func (g *groupDialog) revert(names []string) {
	fields := map[string]*input{"name": g.name, "description": g.desc, "mail": g.mail, managedBy: g.manager, "gidnumber": g.gid}
	for i, a := range policy {
		fields[a.attr] = g.policy[i]
	}
	revert(names, g.entry, fields)
	if slices.Contains(names, "gidnumber") {
		g.posix.sw.On = isPosix(g.entry)
	}
}
