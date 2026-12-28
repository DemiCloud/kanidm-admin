package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/DemiCloud/DemiGlass/ui"
	"github.com/DemiCloud/kanidm-admin/internal/kanidm"
)

// clusterChanged is shown when an action was meant for another connection.
const clusterChanged = "The cluster changed; nothing was sent."

// noAnswer is shown for a write that the server may or may not have applied.
const noAnswer = "No answer from the server; the change may have been applied. Check before trying again."

// call is one request (or a few) against the signed-in client.
type call func(ctx context.Context, c *kanidm.Client) error

// run performs fn off the UI goroutine and then done on it. It refuses when
// the active cluster is no longer the one the action was chosen on, asks for
// write mode or a new sign-in when the server wants one and tries again, and
// shows any other failure. changes reloads the pages afterwards, as does a
// failure that may have changed something. An answer that arrives after the
// cluster was switched only reports what was written; done is not called.
func (r *Root) run(cluster, what string, changes bool, fn call, done func()) {
	r.send(cluster, what, changes, fn, done, false)
}

// mint is run for a request that makes a secret which cannot be read again:
// show is called even after a switch of cluster, so it must do nothing but
// show the secret, naming the cluster it belongs to.
func (r *Root) mint(cluster, what string, changes bool, fn call, show func()) {
	r.send(cluster, what, changes, fn, show, true)
}

// send is run; keep calls done after a switch of cluster too. After a sign
// out, only what was written is reported.
func (r *Root) send(cluster, what string, changes bool, fn call, done func(), keep bool) {
	active, client := r.signedIn()
	switch {
	case active != cluster:
		r.app.Alert(what, clusterChanged)
		return
	case client == nil:
		r.app.Alert(what, "Not signed in.")
		return
	}
	epoch := r.connection()
	key := r.keyOf(cluster)
	outs := r.outs[key]
	retry := func() { r.send(cluster, what, changes, fn, done, keep) }
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		op := &operation{name: what}
		start := time.Now()
		err := fn(context.WithValue(ctx, operationKey{}, op), client)
		if err != nil && !op.logged.Load() { // it did not come from a request
			r.logFailure(cluster, epoch, what, time.Since(start), err)
		}
		r.app.Post(func() {
			out := r.outs[key] != outs
			if out && changes {
				r.gen++ // for whoever has signed in again since
			}
			if out || r.connection() != epoch {
				r.report(cluster, what, changes, err)
				if keep && !out && err == nil {
					done()
				}
				return
			}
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
				unsure := errors.Is(err, kanidm.ErrUnknown)
				if changes || unsure {
					r.gen++ // some of it may have been applied
				}
				title, msg := what+" failed", err.Error()
				if unsure {
					title = what + " unconfirmed"
					var p *partial // says it itself, with the steps
					if !errors.As(err, &p) {
						msg = noAnswer
					}
				} else {
					msg = withAdvice(msg, err)
				}
				r.app.Alert(title, msg)
			}
		})
	}()
}

// writeError marks the failure of a write that is not run as a change, so that
// it is still reported after a switch of cluster.
type writeError struct{ error }

func (e writeError) Unwrap() error { return e.error }

// report tells how a request sent to a cluster since left has ended. It
// touches no view and sends nothing.
func (r *Root) report(cluster, what string, changes bool, err error) {
	on := r.clusterLabel(cluster)
	var write writeError
	switch {
	case err == nil:
		if changes {
			r.app.Toast(what + ": done on " + on)
		}
	case errors.Is(err, kanidm.ErrUnknown):
		msg := noAnswer
		var p *partial
		if errors.As(err, &p) {
			msg = err.Error()
		}
		r.app.Alert(what+" unconfirmed on "+on, msg)
	case changes || errors.As(err, &write):
		r.app.Alert(what+" failed on "+on, err.Error())
	}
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

// input is one row of a form: a text field, a switch, or a switch with a date.
type input struct {
	label  string
	browse func() // a button beside the field, which picks its text
	field  ui.Field
	sw     *ui.Switch
	pick   *ui.Combo
	multi  *ui.MultiCombo // several of a list, as chips
	date   *ui.DatePicker // off while sw is
	orig   string         // the date as loaded, which keeps its time of day
	tip    string         // what the option is for, shown on hover
}

// help sets the hover text of a row.
func (in *input) help(tip string) *input {
	in.tip = tip
	return in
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

// dateInput is a date that can be left out, with a switch that says it is
// there; value is the timestamp it stands for, "" for none.
func dateInput(label, value string) *input {
	in := &input{label: label, sw: &ui.Switch{}, date: &ui.DatePicker{}}
	in.set(value)
	return in
}

// dayOf is the local day of a timestamp, or the zero Time.
func dayOf(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}
	}
	y, m, d := t.In(time.Local).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.Local)
}

// dateError says why a date that is switched on cannot be used, or "".
func (in *input) dateError() string {
	switch {
	case in.date == nil || !in.sw.On:
		return ""
	case in.date.Invalid():
		// The picker still holds the day before; it must not be saved.
		return fmt.Sprintf("%s: %q is not a date.", in.label, in.date.InvalidText())
	case in.date.Value.IsZero():
		return "Choose a date for " + in.label + ", or switch it off."
	}
	return ""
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
	pick := &ui.Combo{Items: options, Selected: -1, Mode: ui.ComboEdit, Placeholder: hint}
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
	return &input{label: label, pick: &ui.Combo{Items: items, Selected: slices.Index(items, value), Mode: ui.ComboFilter, Placeholder: hint}}
}

func (in *input) val() string {
	if in.date != nil {
		switch {
		case !in.sw.On || in.date.Value.IsZero():
			return ""
		case in.date.Value.Equal(dayOf(in.orig)):
			return in.orig // the same day: not to be rewritten
		}
		return in.date.Value.Format(time.DateOnly)
	}
	if in.pick != nil && in.pick.Mode == ui.ComboEdit {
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
	case in.date != nil:
		in.orig, in.sw.On, in.date.Value = v, v != "", dayOf(v)
	case in.pick == nil:
		in.field.Set(v)
	case in.pick.Mode == ui.ComboEdit:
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

// tags is several values as chips: suggestions to pick from, and any other
// text the user types.
func tags(label, hint string, suggestions []string) *input {
	return &input{label: label, multi: &ui.MultiCombo{Items: suggestions, Placeholder: hint, AllowCustom: true, CustomSep: " ,"}}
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
	buttons []button // under the inputs; a nil do disables one
	// zone, if set, takes what is dropped on the first row or the above px
	// over it.
	zone  *ui.DropZone
	above int32
	// grow is told the height the rows take, when chips can change it.
	grow func(h int32)
}

func (f *formView) Draw(c *ui.Canvas, r ui.Rect) {
	if f.zone != nil {
		z := *f.zone
		z.Rect = ui.Rect{X: r.X, Y: r.Y - f.above, W: r.W, H: f.above + c.RowHeight()}
		c.DropZone(z)
	}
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
		if in.date != nil {
			c.Label(in.label)
			in.sw.Draw(c, r.X+lw, y)
			in.date.Disabled = !in.sw.On
			x := lw + c.Cols(56, 7)
			c.Label(in.label)
			in.date.Draw(c, r.X+x, y, min(c.Cols(160, 16), r.W-x))
		} else if in.sw != nil {
			c.Label(in.label)
			in.sw.Draw(c, r.X+lw, y)
		} else if in.multi != nil {
			c.Label(in.label)
			// Before Draw, as for a field.
			if i == f.first && !f.focused {
				c.App().Focus(in.multi)
				f.focused = true
			}
			// More chips than one row holds push the rest down.
			y += max(in.multi.Draw(c, r.X+lw, y, r.W-lw)-c.RowHeight(), 0)
		} else if in.pick != nil {
			c.Label(in.label)
			// Before Draw, as for a field.
			if i == f.first && !f.focused {
				c.App().Focus(in.pick)
				f.focused = true
			}
			in.pick.Draw(c, r.X+lw, y, r.W-lw)
		} else {
			c.Label(in.label)
			// Before Field: a frame drops a focus it has not seen drawn.
			if i == f.first && !f.focused {
				c.App().Focus(&in.field)
				f.focused = true
			}
			w := r.W - lw
			if in.browse != nil {
				span, _ := c.ButtonSpan("Browse...")
				bw := span.Pref
				w -= bw + c.Cols(8, 1)
				c.Button("Browse...", r.X+r.W-bw, y, 0, in.browse)
			}
			in.field.Draw(c, r.X+lw, y, w)
		}
		c.Tooltip(ui.Rect{X: r.X, Y: y, W: r.W, H: c.RowHeight()}, in.tip)
		y += c.RowHeight() + c.Rows(6, 0)
	}
	if f.grow != nil {
		f.grow((y-r.Y)*1000/c.Px(1000) + 1)
	}
	x := r.X + lw
	for _, b := range f.buttons {
		x += c.Button(b.label, x, y, 0, b.do) + c.Cols(8, 1)
	}
	if len(f.buttons) > 0 {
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
	// Every picker sees a click, so that the one left behind stops typing.
	used := false
	for _, in := range f.inputs {
		if in.date != nil && in.date.Event(e) {
			used = true
		}
	}
	if used {
		return true
	}
	for _, in := range f.inputs {
		if in.sw != nil && in.sw.Event(e) || in.pick != nil && in.pick.Event(e) || in.multi != nil && in.multi.Event(e) {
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
	r.openForm(title, ok, submit, &formView{inputs: inputs})
}

// openForm is form for a view with more than its inputs set.
func (r *Root) openForm(title, ok string, submit func() string, f *formView) {
	inputs := f.inputs
	d := &ui.Dialog{Title: title, Body: f, BodySize: ui.Size{W: 560, H: formHeight(len(inputs))}}
	if slices.ContainsFunc(inputs, func(in *input) bool { return in.multi != nil }) {
		f.grow = func(h int32) {
			h = max(h, formHeight(len(inputs))) + noteHeight(f.note)
			if h != d.BodySize.H {
				d.BodySize.H = h
				r.app.Invalidate()
			}
		}
	}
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
	v.field.Draw(c, r.X, y, r.W)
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
			r.copySecret(value)
			r.app.Toast("Copied; clears in 1 minute")
		}},
	}
	d.Open(r.app)
}

// item is one row of a manage dialog. key is what remove needs.
type item struct {
	key  string
	cols []string
}

// button is a labelled action.
type button struct {
	label string
	do    func()
}

// manager is a view listing values that can be added and removed: members,
// keys, tokens, URLs, scope maps.
type manager struct {
	r       *Root
	cluster string
	load    func(ctx context.Context, c *kanidm.Client) ([]item, error)
	local   func() []item // instead of load: what this computer holds
	items   []item
	loaded  bool
	gen     int
	seq     int // of the newest load; older answers are dropped
	table   ui.Table
	add     func()
	addName string           // the label of the button for add
	remove  func(key string) // nil: nothing can be removed
	edit    func(key string) // nil: nothing can be edited; set with onEdit
	extra   []button         // after Edit
	note    string           // after the buttons

	// more is what the menu of a row offers above Edit and Remove.
	more func(key string) []ui.MenuItem

	removeName string // what the menu calls remove; "" is Remove
	none       string // what an empty list says; "" is None
}

func (m *manager) refresh() {
	if m.local != nil {
		m.items, m.loaded = m.local(), true
		m.table.Refresh()
		return
	}
	m.gen = m.r.gen
	m.seq++
	seq, load := m.seq, m.load // may be replaced while this runs
	var got []item
	m.r.run(m.cluster, "Load", false, func(ctx context.Context, c *kanidm.Client) (err error) {
		got, err = load(ctx, c)
		return err
	}, func() {
		if seq != m.seq {
			return
		}
		m.items, m.loaded = got, true
		m.table.Refresh()
	})
}

// onEdit offers an Edit button, and opens a row on double click or Enter.
func (m *manager) onEdit(edit func(key string)) {
	m.edit = edit
	m.table.OnActivate = func(row int) {
		if row >= 0 && row < len(m.items) {
			edit(m.items[row].key)
		}
	}
}

func (m *manager) selected() (string, bool) {
	if s := m.table.Selected(); len(s) > 0 && s[0] < len(m.items) {
		return m.items[s[0]].key, true
	}
	return "", false
}

// Draw implements ui.View.
func (m *manager) Draw(c *ui.Canvas, rect ui.Rect) {
	// A local list costs nothing to read, so it follows every change.
	if m.local != nil && !slices.EqualFunc(m.items, m.local(), sameItem) || m.local == nil && m.gen != m.r.gen {
		m.refresh()
	}
	m.table.Placeholder = "Loading..."
	if m.loaded {
		m.table.Placeholder = cmp.Or(m.none, "None")
	}
	x := rect.X
	if m.add != nil {
		x += c.Button(m.addName, x, rect.Y, 0, m.add) + c.Cols(8, 1)
	}
	if m.edit != nil {
		var edit func()
		if key, ok := m.selected(); ok {
			edit = func() { m.edit(key) }
		}
		x += c.Button("Edit", x, rect.Y, 0, edit) + c.Cols(8, 1)
	}
	for _, b := range m.extra {
		x += c.Button(b.label, x, rect.Y, 0, b.do) + c.Cols(8, 1)
	}
	if m.note != "" {
		c.Text(m.note, x, rect.Y+(c.RowHeight()-c.LineHeight(14, false))/2, 14, false, c.Theme().Muted)
	}
	top := rect.Y
	if x > rect.X || m.note != "" { // a list with nothing above it starts at the top
		top += c.RowHeight() + c.Rows(8, 0)
	}
	m.table.Draw(c, ui.Rect{X: rect.X, Y: top, W: rect.W, H: rect.Y + rect.H - top})
}

// Event implements ui.View.
func (m *manager) Event(e ui.Event) bool {
	if m.table.Event(e) {
		return true
	}
	// Delete removes the selected row, unless it was meant for a text field.
	if e.Kind == ui.EventKey && e.Key == ui.KeyDelete && m.remove != nil && m.r.app.Focused() == nil {
		if key, ok := m.selected(); ok {
			m.remove(key)
			return true
		}
	}
	return false
}

// menu is what a right-click on a row offers.
func (m *manager) menu(row int) []ui.MenuItem {
	if row < 0 || row >= len(m.items) || m.items[row].key == hiddenKey {
		return nil
	}
	key := m.items[row].key
	var items []ui.MenuItem
	if m.more != nil {
		items = m.more(key)
	}
	if m.edit != nil {
		items = append(items, ui.MenuItem{Label: "Edit", Do: func() { m.edit(key) }})
	}
	if m.remove != nil {
		items = append(items, ui.MenuItem{Label: cmp.Or(m.removeName, "Remove"), Do: func() { m.remove(key) }})
	}
	return items
}

// newManager is a list that a tab or a dialog shows. add and remove usually
// end in r.run, which makes the list reload.
func (r *Root) newManager(cluster, addName string, columns []ui.Column,
	load func(ctx context.Context, c *kanidm.Client) ([]item, error),
	add func(), remove func(key string)) *manager {
	m := &manager{r: r, cluster: cluster, load: load, add: add, addName: addName, remove: remove}
	m.show(columns)
	return m
}

// newLocalManager is newManager for a list that needs no server.
func (r *Root) newLocalManager(addName string, columns []ui.Column, local func() []item,
	add func(), remove func(key string)) *manager {
	m := &manager{r: r, local: local, add: add, addName: addName, remove: remove}
	m.show(columns)
	return m
}

// show sets up the table and fills it.
func (m *manager) show(columns []ui.Column) {
	m.table = ui.Table{
		Columns: columns,
		Len:     func() int { return len(m.items) },
		Cell:    func(row, col int) string { return m.items[row].cols[col] },
		Key:     func(row int) string { return m.items[row].key },
		OnMenu:  m.menu,
	}
	m.refresh()
}

func sameItem(a, b item) bool { return a.key == b.key && slices.Equal(a.cols, b.cols) }
