package app

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/DemiCloud/DemiGlass/ui"
	"github.com/DemiCloud/kanidm-admin/internal/kanidm"
)

// call is one request (or a few) against the signed-in client.
type call func(ctx context.Context, c *kanidm.Client) error

// run performs fn off the UI goroutine and then done on it. It refuses when
// the active cluster is no longer the one the action was chosen on, asks for
// write mode or a new sign-in when the server wants one and tries again, and
// shows any other failure. changes reloads the pages afterwards.
func (r *Root) run(cluster, what string, changes bool, fn call, done func()) {
	active, client := r.signedIn()
	switch {
	case active != cluster:
		r.app.Alert(what, "The cluster changed; nothing was sent.")
		return
	case client == nil:
		r.app.Alert(what, "Not signed in.")
		return
	}
	retry := func() { r.run(cluster, what, changes, fn, done) }
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		err := fn(ctx, client)
		r.app.Post(func() {
			var e *kanidm.Error
			switch {
			case err == nil:
				if changes {
					r.gen++
					r.app.Toast(what + ": done")
				}
				if done != nil {
					done()
				}
			case errors.As(err, &e) && e.Status == http.StatusUnauthorized:
				r.expired(retry)
			case kanidm.NeedsWrite(err) && !r.canWrite(client):
				r.Reauth(err, retry)
			default:
				if changes {
					r.gen++ // some of it may have been applied
				}
				r.app.Alert(what+" failed", err.Error())
			}
		})
	}()
}

// canWrite reports whether the session is already in write mode, so that a
// 403 is a real refusal.
func (r *Root) canWrite(c *kanidm.Client) bool {
	if s, ok := kanidm.ParseSession(c.Token()); ok {
		return s.CanWrite(time.Now())
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.write
}

// input is one row of a form: a text field, or a switch.
type input struct {
	label string
	field ui.Field
	sw    *ui.Switch
	pick  *ui.Combo
}

func text(label, value, hint string) *input {
	return &input{label: label, field: ui.Field{Text: value, Placeholder: hint}}
}

func secretText(label string) *input {
	return &input{label: label, field: ui.Field{Password: true}}
}

func toggle(label string, on bool) *input {
	return &input{label: label, sw: &ui.Switch{On: on}}
}

// unset is the drop-down item that stands for no value.
const unset = "(unset)"

// choice is a drop-down of options; a value not among them is kept as one.
func choice(label, value string, options []string) *input {
	items := append([]string{unset}, options...)
	if value != "" && !slices.Contains(items, value) {
		items = append(items, value)
	}
	return &input{label: label, pick: &ui.Combo{Items: items, Selected: max(slices.Index(items, value), 0)}}
}

// suggest is a text field that offers options and filters them while typing;
// any other text is accepted.
func suggest(label, value, hint string, options []string) *input {
	pick := &ui.Combo{Items: options, Selected: -1, Editable: true, Placeholder: hint}
	pick.SetText(value)
	return &input{label: label, pick: pick}
}

// pick is a drop-down that filters while typing and takes only one of options;
// a value not among them is kept as one.
func pick(label, value, hint string, options []string) *input {
	items := slices.Clone(options)
	if value != "" && !slices.Contains(items, value) {
		items = append(items, value)
	}
	return &input{label: label, pick: &ui.Combo{Items: items, Selected: slices.Index(items, value), Filter: true, Placeholder: hint}}
}

func (in *input) val() string {
	if in.pick != nil && in.pick.Editable {
		return strings.TrimSpace(in.pick.Text())
	}
	if in.pick == nil {
		return strings.TrimSpace(in.field.Text)
	}
	if in.pick.Selected < 0 || in.pick.Items[in.pick.Selected] == unset {
		return ""
	}
	return in.pick.Items[in.pick.Selected]
}

// set replaces what the row holds.
func (in *input) set(v string) {
	switch {
	case in.pick == nil:
		in.field.Set(v)
	case in.pick.Editable:
		in.pick.SetText(v)
	default:
		if v == "" {
			v = unset // not among a picker's items: nothing is selected
		} else if !slices.Contains(in.pick.Items, v) {
			in.pick.Items = append(in.pick.Items, v)
		}
		in.pick.Selected = slices.Index(in.pick.Items, v)
	}
}

// list splits a field on spaces and commas.
func (in *input) list() []string { return splitList(in.field.Text) }

func splitList(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' })
}

// formView draws labelled inputs above a note (errors, progress).
type formView struct {
	inputs  []*input
	note    string
	warning string // muted, under the note
	first   int    // input that gets focus
	focused bool
}

func (f *formView) Draw(c *ui.Canvas, r ui.Rect) {
	th := c.Theme()
	var lw int32
	for _, in := range f.inputs {
		lw = max(lw, c.TextWidth(in.label, 14, false))
	}
	lw += c.Cols(12, 2)
	y := r.Y
	// Labels sit on the middle of their control, not on its top edge.
	mid := max(c.RowHeight()-c.LineHeight(14, false), 0) / 2
	for i, in := range f.inputs {
		c.Text(in.label, r.X, y+mid, 14, false, th.Text)
		if in.sw != nil {
			c.Label(in.label)
			in.sw.Draw(c, r.X+lw, y)
		} else if in.pick != nil {
			c.Label(in.label)
			// Before Draw, as for a field.
			if i == f.first && !f.focused {
				c.Focus(in.pick)
				f.focused = true
			}
			in.pick.Draw(c, r.X+lw, y, r.W-lw)
		} else {
			c.Label(in.label)
			// Before Field: a frame drops a focus it has not seen drawn.
			if i == f.first && !f.focused {
				c.Focus(&in.field)
				f.focused = true
			}
			c.Field(&in.field, r.X+lw, y, r.W-lw)
		}
		y += c.RowHeight() + c.Rows(6, 0)
	}
	for _, line := range c.Wrap(f.note, r.W, 14) {
		c.Text(line, r.X, y, 14, false, th.Text)
		y += c.RowHeight()
	}
	for _, line := range c.Wrap(f.warning, r.W, 12) {
		c.Text(line, r.X, y, 12, false, th.Muted)
		y += c.RowHeight()
	}
}

func (f *formView) Event(e ui.Event) bool {
	for _, in := range f.inputs {
		if in.sw != nil && in.sw.Event(e) || in.pick != nil && in.pick.Event(e) {
			return true
		}
	}
	return false
}

// formHeight is the body height for n rows.
func formHeight(n int) int32 { return int32(38 * n) }

// noteHeight is the room a note under the rows needs.
func noteHeight(note string) int32 {
	if note == "" {
		return 0
	}
	return int32(32 * (strings.Count(wrap(note, 70), "\n") + 1))
}

// form asks for the inputs. submit returns a message to show (the dialog
// stays open) or "" to close it.
func (r *Root) form(title, ok string, submit func() string, inputs ...*input) {
	f := &formView{inputs: inputs}
	d := &ui.Dialog{Title: title, Body: f, BodySize: ui.Size{W: 560, H: formHeight(len(inputs))}}
	d.Right = []ui.DialogButton{
		{Label: "Cancel", Cancel: true},
		{Label: ok, Default: true, Keep: true, Do: func() {
			// Close first: submit may open another dialog.
			d.Close()
			if msg := submit(); msg != "" {
				f.note, f.focused = msg, false
				d.BodySize.H = formHeight(len(inputs)) + noteHeight(msg)
				d.Open(r.app)
			}
		}},
	}
	d.Open(r.app)
}

// lineHeight spaces plain lines of text, which need less room than a row of
// controls.
func lineHeight(c *ui.Canvas) int32 { return c.Rows(22, 1) }

// textHeight is the dialog body height for n such lines.
func textHeight(n int) int32 { return int32(22*n + 8) }

// boxHeight is the body height that fits s in a textView.
func boxHeight(s string) int32 { return textHeight(min(strings.Count(s, "\n")+1, 16)) + 12 }

// textView draws a read-only, scrollable, copyable text.
type textView struct{ area *ui.TextArea }

func newTextView(s string) textView {
	a := ui.NewTextArea(s)
	a.ReadOnly, a.NoLineNumbers = true, true
	return textView{a}
}

func (t textView) Draw(c *ui.Canvas, r ui.Rect) { c.TextArea(t.area, r, c.Focused(t.area)) }
func (textView) Event(ui.Event) bool            { return false }

// listing shows a long read-only text, which can be scrolled and copied.
func (r *Root) listing(title, msg string) {
	msg = wrap(msg, 60)
	d := &ui.Dialog{Title: title, Body: newTextView(msg), BodySize: ui.Size{W: 520, H: boxHeight(msg)}}
	d.Right = []ui.DialogButton{{Label: "Close", Default: true, Cancel: true}}
	d.Open(r.app)
}

// wrap breaks long lines at spaces so error bodies stay readable.
func wrap(s string, width int) string {
	var out []string
	for _, line := range strings.Split(s, "\n") {
		for len(line) > width {
			i := strings.LastIndexByte(line[:width+1], ' ')
			if i <= 0 {
				break
			}
			out, line = append(out, line[:i]), line[i+1:]
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

// revealView shows a one-line value in a box it can be selected in, under
// what the reader should know about it.
type revealView struct {
	note  string
	field ui.Field
	qr    *ui.QR // of the value, for a phone; nil for none
	app   *ui.App
	d     *ui.Dialog
}

func (v *revealView) Draw(c *ui.Canvas, r ui.Rect) {
	th := c.Theme()
	y := r.Y
	if v.note != "" {
		for _, line := range c.Wrap(v.note, r.W, 14) {
			c.Text(line, r.X, y, 14, false, th.Text)
			y += lineHeight(c)
		}
		y += c.Rows(10, 0)
	}
	c.Field(&v.field, r.X, y, r.W)
	if v.qr == nil || v.qr.Err() != nil {
		return
	}
	y += c.RowHeight() + c.Rows(10, 0)
	// A code's height differs between a window and a terminal, so the dialog
	// is sized to it here.
	if h := (y+v.qr.Size(c).H-r.Y)*1000/c.Px(1000) + 1; h != v.d.BodySize.H {
		v.d.BodySize.H = h
		v.app.Invalidate()
	}
	if !v.qr.Draw(c, ui.Rect{X: r.X, Y: y, W: r.W, H: r.Y + r.H - y}) {
		c.Text(c.Ellipsize("Enlarge the window for a QR code.", r.W, 14, false), r.X, y, 14, false, c.Theme().Muted)
	}
}

func (*revealView) Event(ui.Event) bool { return false }

// reveal shows a value that is only available now, with a button to copy it.
// what names it: "link", "secret". A link is also shown as a QR code.
func (r *Root) reveal(title, what, value, note string) {
	v := &revealView{note: note, field: ui.Field{Text: value, ReadOnly: true}}
	lines := 0
	if note != "" {
		lines = strings.Count(wrap(note, 66), "\n") + 1
	}
	if what == "link" {
		v.qr = &ui.QR{Text: value}
	}
	d := &ui.Dialog{Title: title, Body: v, BodySize: ui.Size{W: 560, H: int32(22*lines + 50)}}
	v.app, v.d = r.app, d
	d.Right = []ui.DialogButton{
		{Label: "Close", Cancel: true},
		{Label: "Copy " + what, Default: true, Keep: true, Do: func() {
			r.app.SetClipboard(value)
			r.app.Toast("Copied")
		}},
	}
	d.Open(r.app)
}

// item is one row of a manage dialog. key is what remove needs.
type item struct {
	key  string
	cols []string
}

// manager is a dialog listing values that can be added and removed: members,
// keys, tokens, URLs, scope maps.
type manager struct {
	r       *Root
	cluster string
	load    func(ctx context.Context, c *kanidm.Client) ([]item, error)
	items   []item
	loaded  bool
	gen     int
	table   ui.Table
	add     func()
	remove  func(key string)
}

func (m *manager) refresh() {
	m.gen = m.r.gen
	var got []item
	m.r.run(m.cluster, "Load", false, func(ctx context.Context, c *kanidm.Client) (err error) {
		got, err = m.load(ctx, c)
		return err
	}, func() {
		m.items, m.loaded = got, true
		m.table.Refresh()
	})
}

func (m *manager) selected() (string, bool) {
	if s := m.table.Selected(); len(s) > 0 && s[0] < len(m.items) {
		return m.items[s[0]].key, true
	}
	return "", false
}

// Draw implements ui.View.
func (m *manager) Draw(c *ui.Canvas, rect ui.Rect) {
	if m.gen != m.r.gen {
		m.refresh()
	}
	m.table.Placeholder = "Loading..."
	if m.loaded {
		m.table.Placeholder = "None"
	}
	x := rect.X
	if m.add != nil {
		x += c.Button("Add...", x, rect.Y, 0, m.add) + c.Cols(8, 1)
	}
	var remove func()
	if key, ok := m.selected(); ok {
		remove = func() { m.remove(key) }
	}
	c.Button("Remove", x, rect.Y, 0, remove)
	top := rect.Y + c.RowHeight() + c.Rows(8, 0)
	m.table.Draw(c, ui.Rect{X: rect.X, Y: top, W: rect.W, H: rect.Y + rect.H - top})
}

// Event implements ui.View.
func (m *manager) Event(e ui.Event) bool { return m.table.Event(e) }

// manage opens a manage dialog. add and remove usually end in r.run, which
// makes the list reload.
func (r *Root) manage(title string, columns []ui.Column,
	load func(ctx context.Context, c *kanidm.Client) ([]item, error),
	add func(), remove func(key string)) {
	cluster, _ := r.signedIn()
	m := r.newManager(cluster, columns, load, add, remove)
	d := &ui.Dialog{Title: title, Body: m, BodySize: ui.Size{W: 640, H: 300}}
	d.Right = []ui.DialogButton{{Label: "Close", Cancel: true}}
	d.Open(r.app)
}

// newManager is the body of a manage dialog, which a tab can show too.
func (r *Root) newManager(cluster string, columns []ui.Column,
	load func(ctx context.Context, c *kanidm.Client) ([]item, error),
	add func(), remove func(key string)) *manager {
	m := &manager{r: r, cluster: cluster, load: load, add: add, remove: remove}
	m.table = ui.Table{
		Columns: columns,
		Len:     func() int { return len(m.items) },
		Cell:    func(row, col int) string { return m.items[row].cols[col] },
		Key:     func(row int) string { return m.items[row].key },
	}
	m.refresh()
	return m
}
