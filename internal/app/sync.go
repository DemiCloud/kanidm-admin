package app

import (
	"context"
	"maps"
	"slices"
	"strings"

	"github.com/DemiCloud/DemiGlass/ui"
	"github.com/DemiCloud/kanidm-admin/internal/kanidm"
)

const syncTitle = "Sync accounts"

const syncToken = "sync_token_session" // present once a token has been issued

func hasSyncToken(e kanidm.Entry) bool { return len(e.Attrs[syncToken]) > 0 }

func newSyncPage(r *Root) *listPage {
	p := newListPage(r, []column{
		{title: "Name", width: 220, value: attr("name")},
		{title: "Description", width: 420, value: attr("description")},
		{title: "Token", width: 80, value: func(e kanidm.Entry) string {
			if hasSyncToken(e) {
				return "Yes"
			}
			return "No"
		}},
	})
	// The server answers others with an empty list, not a refusal.
	p.none = "None visible: only admin can see sync accounts"
	p.load = func(ctx context.Context, c *kanidm.Client) ([]kanidm.Entry, error) {
		return loadKind(ctx, kanidm.SyncAccount, c.SyncAccounts)
	}
	p.create = func(cluster string) []ui.MenuItem {
		return []ui.MenuItem{{Label: "Sync account", Do: func() { r.newSyncAccount(cluster) }}}
	}
	p.actions = func(cluster string, e kanidm.Entry) []ui.MenuItem {
		do := func(label string, fn func(string, kanidm.Entry)) ui.MenuItem {
			return ui.MenuItem{Label: label, Do: func() { fn(cluster, e) }}
		}
		destroy := do("Destroy token", r.destroySyncToken)
		destroy.Disabled = !hasSyncToken(e)
		return []ui.MenuItem{
			do("Open", r.openSync),
			{Separator: true},
			do("Generate token", r.generateSyncToken),
			destroy,
			do("Force refresh", r.forceSyncRefresh),
			{Separator: true},
			do("Finalise", r.finaliseSync),
			do("Terminate", r.terminateSync),
		}
	}
	p.open, p.opens = r.openSync, true
	return p
}

// newSyncAccount is not recorded: a sync account cannot simply be deleted.
func (r *Root) newSyncAccount(cluster string) {
	name, desc := text("Name", "", "ipa"), text("Description", "", "optional")
	r.form("New sync account", "Create", func() string {
		n, d := name.val(), desc.val()
		if n == "" {
			return "Enter a name."
		}
		attrs := kanidm.Attrs{"name": {n}}
		if d != "" {
			attrs["description"] = []string{d}
		}
		r.run(cluster, "Create "+n, true, func(ctx context.Context, c *kanidm.Client) error {
			return c.Create(ctx, kanidm.SyncAccount, attrs)
		}, nil)
		return ""
	}, name, desc)
}

func (r *Root) generateSyncToken(cluster string, e kanidm.Entry) {
	name, uuid := e.Get("name"), e.Get("uuid")
	ask := func() {
		label := text("Label", "", "sync tool")
		r.form("New sync token for "+name, "Generate", func() string {
			l := label.val()
			if l == "" {
				return "Enter a label."
			}
			var token string
			r.mint(cluster, "Generate sync token", true, func(ctx context.Context, c *kanidm.Client) (err error) {
				token, err = c.NewSyncToken(ctx, uuid, l)
				return err
			}, func() {
				r.reveal("Sync token of "+name+" on "+r.clusterLabel(cluster), "token", token, "It is shown only now.")
			})
			return ""
		}, label)
	}
	if !hasSyncToken(e) {
		ask()
		return
	}
	r.app.ConfirmDanger("Replace sync token", "Replace the sync token of "+name+" on "+cluster+
		"? The sync tool stops working until it has the new one. It cannot be undone.", "Replace", ask)
}

func (r *Root) destroySyncToken(cluster string, e kanidm.Entry) {
	name, uuid := e.Get("name"), e.Get("uuid")
	r.app.ConfirmDanger("Destroy sync token", "Destroy the sync token of "+name+" on "+cluster+
		"? The sync tool stops working. It cannot be undone.", "Destroy", func() {
		r.run(cluster, "Destroy sync token", true, func(ctx context.Context, c *kanidm.Client) error {
			return c.DeleteSyncToken(ctx, uuid)
		}, nil)
	})
}

func (r *Root) forceSyncRefresh(cluster string, e kanidm.Entry) {
	name, uuid := e.Get("name"), e.Get("uuid")
	r.app.Confirm("Force refresh", "Make the sync tool of "+name+" on "+cluster+
		" send every entry again on its next run?", "Refresh", func() {
		r.run(cluster, "Force refresh", true, func(ctx context.Context, c *kanidm.Client) error {
			return c.ForceSyncRefresh(ctx, uuid)
		}, nil)
	})
}

func (r *Root) finaliseSync(cluster string, e kanidm.Entry) {
	name, uuid := e.Get("name"), e.Get("uuid")
	r.app.ConfirmDanger("Finalise "+name, "Finalise "+name+" on "+cluster+
		"? Kanidm takes over every entry it imported and the sync account is removed. "+
		"This cannot be undone, and syncing the same source again will fail.", "Finalise", func() {
		r.run(cluster, "Finalise "+name, true, func(ctx context.Context, c *kanidm.Client) error {
			return c.FinaliseSync(ctx, uuid)
		}, nil)
	})
}

func (r *Root) terminateSync(cluster string, e kanidm.Entry) {
	name, uuid := e.Get("name"), e.Get("uuid")
	r.app.ConfirmDanger("Terminate "+name, "Terminate "+name+" on "+cluster+
		"? Every entry it imported is DELETED and the sync account is removed. This cannot be undone.", "Terminate", func() {
		r.run(cluster, "Terminate "+name, true, func(ctx context.Context, c *kanidm.Client) error {
			return c.TerminateSync(ctx, uuid)
		}, nil)
	})
}

// syncDialog shows and edits one sync account.
type syncDialog struct {
	r       *Root
	cluster string
	entry   kanidm.Entry // as last loaded
	d       *ui.Dialog
	tabs    ui.Tabs
	name    *input
	desc    *input
	portal  *input
	yield   *input
	details *formView
	attrs   [][2]string
}

// yielded is the entry's yielded attributes as the field shows them.
func yielded(e kanidm.Entry) string {
	return strings.Join(slices.Sorted(slices.Values(e.Attrs[kanidm.SyncYield])), " ")
}

func (r *Root) openSync(cluster string, e kanidm.Entry) {
	d := &syncDialog{r: r, cluster: cluster, entry: e, attrs: attributeRows(e)}
	d.name = text("Name", e.Get("name"), "ipa")
	d.desc = text("Description", e.Get("description"), "optional")
	d.portal = text("Credential portal URL", e.Get(kanidm.SyncPortal), "https://ipa.example.com/")
	d.yield = text("Yielded attributes", yielded(e), "mail legalname")
	d.details = &formView{
		inputs:  []*input{d.name, d.desc, d.portal, d.yield},
		warning: "Yielded attributes are editable in Kanidm. All others are managed by the sync source.",
	}
	d.status()
	d.tabs = ui.Tabs{
		Titles:   []string{"Details", "All attributes"},
		Pages:    []ui.View{padded{d.details}, padded{r.attrTable(func() [][2]string { return d.attrs })}},
		OnChange: func(int) { d.show() },
	}
	d.d = &ui.Dialog{Title: "Sync account " + e.Get("name"), Body: d, BodySize: ui.Size{W: 680, H: 360}}
	d.show()
	d.d.Open(r.app)
}

func (d *syncDialog) status() {
	d.details.note = "No sync token has been issued."
	if hasSyncToken(d.entry) {
		d.details.note = "A sync token has been issued."
	}
}

func (d *syncDialog) show() {
	d.details.focused = false
	d.d.Right = []ui.DialogButton{{Label: "Close", Cancel: true}}
	if d.tabs.Selected == 0 {
		d.d.Right = append(d.d.Right, ui.DialogButton{Label: "Save", Default: true, Keep: true, Do: d.save})
	}
}

func (d *syncDialog) save() {
	name, uuid := d.entry.Get("name"), d.entry.Get("uuid")
	if d.name.val() == "" {
		d.r.app.Alert("Save "+name, "Name cannot be empty.")
		return
	}
	changed := kanidm.Attrs{}
	for attr, in := range d.fields() {
		switch v := in.val(); {
		case v == d.entry.Get(attr):
		case v == "":
			changed[attr] = []string{}
		default:
			changed[attr] = []string{v}
		}
	}
	want := slices.Compact(slices.Sorted(slices.Values(d.yield.list())))
	yield := strings.Join(want, " ") != yielded(d.entry)
	if len(changed) == 0 && !yield {
		d.r.app.Toast("Nothing to save")
		return
	}
	names, values := slices.Sorted(maps.Keys(changed)), maps.Clone(changed)
	if yield {
		names, values[kanidm.SyncYield] = append(names, kanidm.SyncYield), want
	}
	k := listCheck(d.cluster, d.entry, names, values, (*kanidm.Client).SyncAccounts)
	k.stale = d.revert
	d.r.confirmChanges("Save "+name, k, func() {
		d.r.run(d.cluster, "Save "+name, true, d.r.guard(k, func(ctx context.Context, c *kanidm.Client) error {
			if len(changed) > 0 {
				if err := c.Patch(ctx, kanidm.SyncAccount, uuid, changed); err != nil {
					return err
				}
			}
			if yield {
				return c.SetSyncYield(ctx, uuid, want)
			}
			return nil
		}), nil)
	})
}

// revert puts the fields of attributes changed elsewhere back to what was loaded.
func (d *syncDialog) revert(names []string) {
	revert(names, d.entry, d.fields())
	if slices.Contains(names, kanidm.SyncYield) {
		d.yield.set(yielded(d.entry))
	}
}

// fields are the single-valued attributes the dialog edits.
func (d *syncDialog) fields() map[string]*input {
	return map[string]*input{"name": d.name, "description": d.desc, kanidm.SyncPortal: d.portal}
}

// sync takes over what was reloaded, leaving fields that were typed in alone.
func (d *syncDialog) sync() {
	p := d.r.syncs
	if p.cluster != d.cluster || p.loading || p.gen != d.r.gen {
		return
	}
	i := slices.IndexFunc(p.all, func(e kanidm.Entry) bool { return e.Get("uuid") == d.entry.Get("uuid") })
	if i < 0 {
		return
	}
	now, old := p.all[i], d.entry
	d.entry, d.attrs = now, attributeRows(now)
	d.d.Title = "Sync account " + now.Get("name")
	for attr, in := range d.fields() {
		// The server adds the slash of a URL without a path.
		v, is := in.val(), now.Get(attr)
		if is != old.Get(attr) && (v == old.Get(attr) || v+"/" == is) {
			in.set(is)
		}
	}
	if d.yield.val() == yielded(old) && yielded(now) != yielded(old) {
		d.yield.set(yielded(now))
	}
	d.status()
}

// Draw implements ui.View.
func (d *syncDialog) Draw(c *ui.Canvas, r ui.Rect) {
	d.sync()
	d.tabs.Draw(c, r)
}

// Event implements ui.View.
func (d *syncDialog) Event(e ui.Event) bool { return d.tabs.Event(e) }
