package app

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/DemiCloud/DemiGlass/ui"
	"github.com/DemiCloud/kanidm-admin/internal/kanidm"
)

// The one line a list's dialog says when it cannot be seen or changed.
const (
	systemHidden   = "This account cannot see these; idm_admins can."
	deniedReadOnly = "Read only: this server lets no account change denied names."
)

// systemList is the dialog of one list of the system configuration: a search
// over a manager.
type systemList struct {
	m      *manager
	search ui.Field
	note   string // under the search; "" for none
	hidden bool
}

// Draw implements ui.View.
func (l *systemList) Draw(c *ui.Canvas, r ui.Rect) {
	if l.hidden {
		// The manager is not drawn, so reload it here after a new sign-in.
		if l.m.gen != l.m.r.gen {
			l.m.refresh()
		}
		for _, line := range c.Wrap(systemHidden, r.W, 14) {
			c.Text(line, r.X, r.Y, 14, false, c.Theme().Text)
			r.Y += lineHeight(c)
		}
		return
	}
	y := r.Y
	fw := min(c.Cols(220, 20), r.W)
	c.Label("Search")
	c.Field(&l.search, r.X, y, fw)
	if l.m.loaded {
		n := strconv.Itoa(len(l.m.items))
		if l.search.Text != "" {
			n = strconv.Itoa(l.m.table.Shown()) + " of " + n
		}
		c.Text(n, r.X+fw+c.Cols(8, 1), y+c.Rows(8, 0), 14, false, c.Theme().Text)
	}
	y += c.RowHeight() + c.Rows(8, 0)
	if l.note != "" {
		for _, line := range c.Wrap(l.note, r.W, 12) {
			c.Text(line, r.X, y, 12, false, c.Theme().Muted)
			y += lineHeight(c)
		}
	}
	l.m.Draw(c, ui.Rect{X: r.X, Y: y, W: r.W, H: r.Y + r.H - y})
}

// Event implements ui.View.
func (l *systemList) Event(e ui.Event) bool { return !l.hidden && l.m.Event(e) }

func (r *Root) passwordBadlist(cluster string) {
	l := r.newSystemList(cluster, kanidm.BadlistPassword, "Password")
	l.m.addName = "Add"
	l.m.add = func() {
		r.addLines("Add to password badlist", "One password per line.", func(values []string) {
			r.run(cluster, "Add to password badlist", true, func(ctx context.Context, c *kanidm.Client) error {
				return c.AddSystemValues(ctx, kanidm.BadlistPassword, values...)
			}, nil)
		})
	}
	l.m.remove = func(v string) {
		r.app.ConfirmDanger("Remove from password badlist", "Remove "+v+" from the password badlist on "+cluster+"?", "Remove", func() {
			r.run(cluster, "Remove from password badlist", true, func(ctx context.Context, c *kanidm.Client) error {
				return c.RemoveSystemValues(ctx, kanidm.BadlistPassword, v)
			}, nil)
		})
	}
	r.openSystemList("Password badlist", l)
}

// deniedNames only lists: the server's own entry protection refuses every
// write of denied_name, whatever the access controls grant.
func (r *Root) deniedNames(cluster string) {
	l := r.newSystemList(cluster, kanidm.DeniedName, "Name")
	l.note = deniedReadOnly
	r.openSystemList("Denied names", l)
}

func (r *Root) newSystemList(cluster, attr, column string) *systemList {
	l := &systemList{}
	l.m = r.newManager(cluster, "", []ui.Column{{Title: column, Width: 500}},
		func(ctx context.Context, c *kanidm.Client) ([]item, error) {
			values, visible, err := c.SystemValues(ctx, attr)
			if err != nil {
				return nil, err
			}
			r.app.Post(func() { l.hidden = !visible })
			out := make([]item, len(values))
			for i, v := range values {
				out[i] = item{v, []string{v}}
			}
			return out, nil
		}, nil, nil)
	l.search = ui.Field{Placeholder: "Search", OnChange: func() {
		l.m.table.SetFilter(l.search.Text)
		l.m.table.Select() // Remove must not act on a row the search hid
	}}
	return l
}

func (r *Root) openSystemList(title string, l *systemList) {
	d := &ui.Dialog{Title: title, Body: l, BodySize: ui.Size{W: 560, H: 420}}
	d.Right = []ui.DialogButton{{Label: "Close", Cancel: true}}
	d.Open(r.app)
}

// linesView is a box for several values, one per line.
type linesView struct {
	note    string
	area    *ui.TextArea
	focused bool
}

// Draw implements ui.View.
func (v *linesView) Draw(c *ui.Canvas, r ui.Rect) {
	c.Text(v.note, r.X, r.Y, 14, false, c.Theme().Text)
	y := r.Y + lineHeight(c) + c.Rows(6, 0)
	// Before TextArea: a frame drops a focus it has not seen drawn.
	if !v.focused {
		c.Focus(v.area)
		v.focused = true
	}
	c.Label(v.note)
	c.TextArea(v.area, ui.Rect{X: r.X, Y: y, W: r.W, H: r.Y + r.H - y}, true)
}

// Event implements ui.View.
func (*linesView) Event(ui.Event) bool { return false }

// lines is the values of a text with one per line, without blanks and repeats.
// Spaces and commas are part of a value.
func lines(s string) []string {
	var out []string
	for _, v := range strings.Split(s, "\n") {
		if v = strings.TrimSpace(v); v != "" && !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out
}

// addLines asks for values and calls add with them; with none it just closes.
func (r *Root) addLines(title, note string, add func([]string)) {
	v := &linesView{note: note, area: ui.NewTextArea("")}
	v.area.NoLineNumbers = true
	d := &ui.Dialog{Title: title, Body: v, BodySize: ui.Size{W: 460, H: 260}}
	d.Right = []ui.DialogButton{
		{Label: "Cancel", Cancel: true},
		// Not Default: a default button would take Enter from the text area.
		{Label: "Add", Do: func() {
			if values := lines(v.area.Text()); len(values) > 0 {
				add(values)
			}
		}},
	}
	d.Open(r.app)
}
