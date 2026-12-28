package app

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"

	"github.com/DemiCloud/DemiGlass/ui"
	"github.com/DemiCloud/kanidm-admin/internal/kanidm"
)

// The one line the dialog says when the settings cannot be seen.
const domainHidden = "Domain settings are visible to admin only."

// domainSwitches are the yes/no settings, with what holds when one is unset.
var domainSwitches = []struct {
	label, attr string
	unset       bool
	tip         string
}{
	{"Account recovery", kanidm.DomainRecovery, false, "Users can request a credential reset link."},
	{"LDAP password sign-in", kanidm.LDAPUnixBind, true, "Allow LDAP binds with the POSIX password."},
	{"Easter eggs", kanidm.DomainEasterEggs, false, ""},
}

// domainDialog shows and edits the domain's settings.
type domainDialog struct {
	r                 *Root
	cluster           string
	gen               int // r.gen when last loaded
	loaded, visible   bool
	entry             kanidm.Entry
	d                 *ui.Dialog
	tabs              ui.Tabs
	name, basedn, max *input
	switches          []*input
	details, image    *formView
	src               *input
}

const (
	domainDetails = iota
	domainKeys
	domainImage
)

func (r *Root) openDomain(cluster string) {
	d := &domainDialog{r: r, cluster: cluster}
	d.name = text("Display name", "", "Server default")
	d.basedn = text("LDAP base DN", "", "From the domain name")
	d.max = text("LDAP query limit", "", "Server default").help("Maximum attributes per LDAP search.")
	inputs := []*input{d.name, d.basedn, d.max}
	for _, s := range domainSwitches {
		in := toggle(s.label, s.unset).help(s.tip)
		d.switches = append(d.switches, in)
		inputs = append(inputs, in)
	}
	d.details = &formView{inputs: inputs}
	d.src, d.image = r.imageInput(func() string { return "Domain image" })
	d.tabs = ui.Tabs{
		Titles:   []string{"Details", "Token keys", "Image"},
		Pages:    []ui.View{padded{d.details}, nil, padded{domainImageView{d}}},
		OnChange: func(int) { d.show() },
	}
	d.d = &ui.Dialog{Title: "Domain settings", Body: d, BodySize: ui.Size{W: 680, H: 380}}
	d.load()
	d.show()
	d.d.Open(r.app)
}

// load reads the settings. Fields that were typed in are left alone.
func (d *domainDialog) load() {
	d.gen = d.r.gen
	var got kanidm.Entry
	var visible bool
	d.r.run(d.cluster, "Load domain settings", false, func(ctx context.Context, c *kanidm.Client) (err error) {
		got, visible, err = c.Domain(ctx)
		return err
	}, func() {
		old := d.entry
		d.entry, d.loaded, d.visible = got, true, visible
		for attr, in := range d.fields() {
			if in.val() == old.Get(attr) {
				in.set(got.Get(attr))
			}
		}
		for i, s := range domainSwitches {
			if sw := d.switches[i].sw; sw.On == isOn(old, s.attr, s.unset) {
				sw.On = isOn(got, s.attr, s.unset)
			}
		}
		d.show()
	})
}

// isOn is a yes/no attribute, or unset when the entry has none.
func isOn(e kanidm.Entry, attr string, unset bool) bool {
	if v := e.Get(attr); v != "" {
		return v == "true"
	}
	return unset
}

// fields are the text settings.
func (d *domainDialog) fields() map[string]*input {
	return map[string]*input{kanidm.DomainDisplayName: d.name, kanidm.DomainLDAPBaseDN: d.basedn, kanidm.LDAPMaxAttrs: d.max}
}

func (d *domainDialog) show() {
	d.details.focused, d.image.focused = false, false
	d.d.Right = []ui.DialogButton{{Label: "Close", Cancel: true}}
	if !d.visible {
		return
	}
	switch d.tabs.Selected {
	case domainDetails:
		d.d.Right = append(d.d.Right, ui.DialogButton{Label: "Save", Default: true, Keep: true, Do: d.save})
	case domainKeys:
		if d.tabs.Pages[domainKeys] == nil {
			d.tabs.Pages[domainKeys] = padded{d.r.domainKeyList(d.cluster)}
		}
	case domainImage:
		d.d.Right = append(d.d.Right, ui.DialogButton{Label: "Upload", Default: true, Keep: true, Do: d.upload})
	}
}

// changes are the settings that differ from the entry; an empty list returns
// one to its default.
func (d *domainDialog) changes() map[string][]string {
	out := map[string][]string{}
	for attr, in := range d.fields() {
		switch v := in.val(); {
		case v == d.entry.Get(attr):
		case v == "":
			out[attr] = nil
		default:
			out[attr] = []string{v}
		}
	}
	for i, s := range domainSwitches {
		if on := d.switches[i].sw.On; on != isOn(d.entry, s.attr, s.unset) {
			out[s.attr] = []string{strconv.FormatBool(on)}
		}
	}
	return out
}

func (d *domainDialog) save() {
	changes := d.changes()
	switch {
	case len(changes) == 0:
		d.r.app.Toast("Nothing to save")
	case !positive(d.max.val()):
		d.r.app.Alert("Domain settings", "The LDAP query limit is a number, or empty for the default.")
	default:
		names := slices.Sorted(maps.Keys(changes))
		k := d.check(names, changes)
		d.r.confirmChanges("Save domain settings", k, func() {
			d.r.run(d.cluster, "Save domain settings", true, d.r.guard(k, func(ctx context.Context, c *kanidm.Client) error {
				for _, attr := range slices.Sorted(maps.Keys(changes)) {
					if err := c.SetDomainAttr(ctx, attr, changes[attr]...); err != nil {
						return fmt.Errorf("%s: %w", attr, err)
					}
				}
				return nil
			}), d.load)
		})
	}
}

// check is the check of a save that replaces the named settings.
func (d *domainDialog) check(names []string, want kanidm.Attrs) check {
	return check{cluster: d.cluster, object: "domain", loaded: only(d.entry, names), want: want,
		read: func(ctx context.Context, c *kanidm.Client) (kanidm.Attrs, error) {
			got, _, err := c.Domain(ctx)
			return only(got, names), err
		},
		stale: d.revert}
}

// revert puts the fields of settings changed elsewhere back to what was loaded.
func (d *domainDialog) revert(names []string) {
	revert(names, d.entry, d.fields())
	for i, s := range domainSwitches {
		if slices.Contains(names, s.attr) {
			d.switches[i].sw.On = isOn(d.entry, s.attr, s.unset)
		}
	}
}

func (d *domainDialog) upload() {
	from := d.src.val()
	if from == "" {
		d.image.note = "Choose a file or give a URL."
		return
	}
	d.image.note = ""
	k := d.check([]string{"image"}, nil)
	var size string // set if the image was resized
	d.r.run(d.cluster, "Upload image", true, func(ctx context.Context, c *kanidm.Client) error {
		file, data, err := loadImage(ctx, from)
		if err != nil {
			return err
		}
		file, data, size, err = fitImage(file, data)
		if err != nil {
			return err
		}
		return d.r.guard(k, func(ctx context.Context, c *kanidm.Client) error {
			return c.SetDomainImage(ctx, file, data)
		})(ctx, c)
	}, func() {
		d.src.set("")
		d.r.app.Toast(uploaded(size))
		d.load()
	})
}

func (d *domainDialog) removeImage() {
	d.r.app.ConfirmDanger("Remove image", "Remove the domain image on "+d.cluster+"? It cannot be undone.", "Remove", func() {
		d.r.run(d.cluster, "Remove image", true, d.r.guard(d.check([]string{"image"}, nil), func(ctx context.Context, c *kanidm.Client) error {
			return c.DeleteDomainImage(ctx)
		}), d.load)
	})
}

// Draw implements ui.View.
func (d *domainDialog) Draw(c *ui.Canvas, r ui.Rect) {
	// A new sign-in may see what the last one could not.
	if d.gen != d.r.gen {
		d.load()
	}
	note := ""
	switch {
	case !d.loaded:
		note = "Loading..."
	case !d.visible:
		note = domainHidden
	default:
		d.tabs.Draw(c, r)
		return
	}
	for _, line := range c.Wrap(note, r.W, 14) {
		c.Text(line, r.X, r.Y, 14, false, c.Theme().Text)
		r.Y += lineHeight(c)
	}
}

// Event implements ui.View.
func (d *domainDialog) Event(e ui.Event) bool { return d.visible && d.tabs.Event(e) }

// domainImageView says whether there is an image, above the form that sets one.
type domainImageView struct{ d *domainDialog }

// Draw implements ui.View.
func (v domainImageView) Draw(c *ui.Canvas, r ui.Rect) {
	d := v.d
	note := "No image"
	var remove func()
	if d.entry.Get("image") != "" {
		note, remove = "An image is set", d.removeImage
	}
	c.Text(note, r.X, r.Y, 14, false, c.Theme().Muted)
	d.image.buttons = []button{{"Remove", remove}}
	top := c.RowHeight() + c.Rows(10, 0)
	d.image.above = top
	d.image.Draw(c, ui.Rect{X: r.X, Y: r.Y + top, W: r.W, H: r.H - top})
}

// Event implements ui.View.
func (v domainImageView) Event(e ui.Event) bool { return v.d.image.Event(e) }

// domainKeyList shows the domain's keys, which sign and encrypt sessions.
func (r *Root) domainKeyList(cluster string) *manager {
	m := r.newManager(cluster, "", keyColumns(),
		func(ctx context.Context, c *kanidm.Client) ([]item, error) {
			got, _, err := c.Domain(ctx)
			return keyItems(got.Attrs[keyDataAttr]), err
		}, nil,
		func(key string) {
			r.app.ConfirmDanger("Revoke key", "Revoke domain key "+key+" on "+cluster+"? Everything made with it stops working at once, which can sign users out. It cannot be undone.", "Revoke", func() {
				r.run(cluster, "Revoke key", true, func(ctx context.Context, c *kanidm.Client) error {
					return c.RevokeDomainKey(ctx, key)
				}, nil)
			})
		})
	m.removeName = "Revoke"
	return m
}
