package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/DemiCloud/DemiGlass/ui"
	"github.com/DemiCloud/kanidm-admin/internal/kanidm"
)

// signedIn returns the active cluster and its client, or nil before sign-in.
func (r *Root) signedIn() (string, *kanidm.Client) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.who == "" {
		return r.active, nil
	}
	return r.active, r.client
}

// offerManagers keeps who can manage for the table's drop-down, unless the
// session has changed meanwhile.
func (r *Root) offerManagers(c *kanidm.Client, names []string) {
	r.app.Post(func() {
		if _, now := r.signedIn(); now == c {
			r.managers = names
		}
	})
}

// column is a table column and how to read it from an entry.
type column struct {
	title  string
	width  int
	value  func(e kanidm.Entry) string
	edit   string // attribute a double click edits; "" opens the row
	hidden bool   // until chosen under View > Columns
}

func attr(name string) func(kanidm.Entry) string {
	return func(e kanidm.Entry) string { return e.Get(name) }
}

// listPage is a tab with a searchable table of entries and actions on the
// chosen one.
type listPage struct {
	r       *Root
	cluster string         // cluster the rows came from
	client  *kanidm.Client // signed-in client the rows were asked with
	gen     int            // r.gen when they were asked
	all     []kanidm.Entry // everything loaded
	rows    []kanidm.Entry // what the filters keep
	loading bool
	err     string
	none    string // the summary of an empty load, if it needs explaining

	search ui.Field
	table  ui.Table
	find   bool // focus the search field on the next frame

	load    func(ctx context.Context, c *kanidm.Client) ([]kanidm.Entry, error)
	actions func(cluster string, e kanidm.Entry) []ui.MenuItem
	open    func(cluster string, e kanidm.Entry) // activating a tree node
	opens   bool                                 // an Open action replaces Details
	muted   ui.RGBA                              // the colour of read-only cells
	create  func(cluster string) []ui.MenuItem   // nil: nothing can be created here
	keep    func(e kanidm.Entry) bool            // nil: every entry is shown
	tree    *tree                                // optional alternative to the table
}

func newListPage(r *Root, columns []column) *listPage {
	p := &listPage{r: r}
	cols := make([]ui.Column, len(columns))
	for i, c := range columns {
		cols[i] = ui.Column{Title: c.title, Width: float64(c.width), Hidden: c.hidden}
	}
	p.table = ui.Table{
		Columns: cols,
		Len:     func() int { return len(p.rows) },
		Cell:    func(row, col int) string { return columns[col].value(p.rows[row]) },
		Key:     func(row int) string { return p.rows[row].Get("uuid") },
		OnMenu: func(row int) []ui.MenuItem {
			if row < 0 {
				return p.newItems()
			}
			return p.entryMenu(p.cluster, p.rows[row])
		},
	}
	p.table.Editable = func(row, col int) bool {
		return col >= 0 && p.client != nil && inPlace(p.rows[row], columns[col].edit)
	}
	// A cell is either edited where it is or muted: nothing pops up from one.
	p.table.Style = func(row, col int) ui.CellStyle {
		if inPlace(p.rows[row], columns[col].edit) {
			return ui.CellStyle{}
		}
		return ui.CellStyle{Fg: p.muted}
	}
	p.table.OnEdit = func(row, col int, text string) {
		p.r.saveCell(p.cluster, p.rows[row], columns[col].edit, text)
	}
	p.table.Choices = func(_, col int) ([]string, bool) {
		if columns[col].edit == managedBy && len(r.managers) > 0 {
			return append([]string{unset}, r.managers...), false
		}
		return choices(columns[col].edit)
	}
	p.table.SortBy(0, false)
	p.search = ui.Field{Placeholder: "Search", OnChange: func(text string) { p.table.SetFilter(text) }}
	return p
}

func (p *listPage) newItems() []ui.MenuItem {
	if p.create == nil || p.client == nil {
		return nil
	}
	return p.create(p.cluster)
}

// entryMenu is what can be done with one entry.
func (p *listPage) entryMenu(cluster string, e kanidm.Entry) []ui.MenuItem {
	var items []ui.MenuItem
	if !p.opens {
		items = []ui.MenuItem{{Label: "Details", Do: func() { p.details(e) }}}
	}
	if p.actions != nil && p.client != nil {
		if len(items) > 0 {
			items = append(items, ui.MenuItem{Separator: true})
		}
		items = append(items, p.actions(cluster, e)...)
	}
	return items
}

// details shows every attribute of an entry.
func (p *listPage) details(e kanidm.Entry) {
	rows := attributeRows(e)
	t := &ui.Table{
		Columns: []ui.Column{{Title: "Attribute", Width: 240}, {Title: "Value", Width: 420}},
		Len:     func() int { return len(rows) },
		Cell:    func(row, col int) string { return rows[row][col] },
	}
	t.OnMenu = func(row int) []ui.MenuItem {
		if row < 0 {
			return nil
		}
		return []ui.MenuItem{{Label: "Copy value", Do: func() { p.r.app.SetClipboard(rows[row][1]) }}}
	}
	d := &ui.Dialog{Title: e.Get("name"), Body: tableView{t}, BodySize: ui.Size{W: 680, H: 420}}
	d.Right = []ui.DialogButton{{Label: "Close", Default: true, Cancel: true}}
	d.Open(p.r.app)
}

// tableView is a table on its own, as a dialog body.
type tableView struct{ t *ui.Table }

func (v tableView) Draw(c *ui.Canvas, r ui.Rect) { v.t.Draw(c, r) }
func (v tableView) Event(e ui.Event) bool        { return v.t.Event(e) }

// inTree reports whether the tree is shown instead of the table.
func (p *listPage) inTree() bool { return p.tree != nil && p.r.prefs.GroupTree }

// current is the chosen entry.
func (p *listPage) current() (kanidm.Entry, bool) {
	if p.inTree() {
		return p.tree.current()
	}
	if s := p.table.Selected(); len(s) > 0 && s[0] < len(p.rows) {
		return p.rows[s[0]], true
	}
	return kanidm.Entry{}, false
}

// sync reloads when the session or the data changed since the last frame.
func (p *listPage) sync() {
	cluster, client := p.r.signedIn()
	if cluster != p.cluster {
		p.cluster, p.all, p.err = cluster, nil, ""
		p.apply()
	}
	if client != p.client || (client != nil && p.gen != p.r.gen) {
		p.client, p.loading = client, false
		if client != nil {
			p.reload()
		} else {
			p.all, p.err = nil, "" // signed out: show nothing of the session
			p.apply()
		}
	}
}

// apply recomputes the shown rows.
func (p *listPage) apply() {
	p.rows = p.rows[:0]
	for _, e := range p.all {
		if (p.r.prefs.BuiltIns || !builtin(e)) && (p.keep == nil || p.keep(e)) {
			p.rows = append(p.rows, e)
		}
	}
	p.table.Refresh()
	if p.tree != nil {
		p.tree.build(p.rows)
	}
}

func (p *listPage) reload() {
	client, gen := p.client, p.r.gen
	if client == nil {
		return
	}
	p.gen, p.loading, p.err = gen, true, ""
	epoch := p.r.connection()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		rows, err := p.load(ctx, client)
		p.r.app.Post(func() {
			if p.client != client || p.gen != gen || p.r.connection() != epoch { // superseded
				return
			}
			p.loading = false
			if err != nil {
				p.err = err.Error()
				var e *kanidm.Error
				if errors.As(err, &e) && e.Status == http.StatusUnauthorized {
					p.r.expired(nil)
				}
				return
			}
			p.r.log.learn(rows)
			p.all = rows
			p.apply()
		})
	}()
}

// summary is the line beside the search field.
func (p *listPage) summary() string {
	switch {
	case p.client == nil:
		return "Not signed in"
	case p.loading:
		return "Loading"
	case p.err != "":
		return p.err
	case len(p.all) == 0 && p.none != "":
		return p.none
	}
	return fmt.Sprintf("%d of %d", p.table.Shown(), len(p.rows))
}

// attributeRows is one row per value, by attribute name.
func attributeRows(e kanidm.Entry) [][2]string {
	var names []string
	for n := range e.Attrs {
		if !strings.HasPrefix(n, "_") {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	var rows [][2]string
	for _, n := range names {
		for _, v := range e.Attrs[n] {
			if n == "unix_password" {
				v = "hidden" // the server names the credential's type: say what radius_secret does
			}
			rows = append(rows, [2]string{n, v})
		}
	}
	return rows
}

// Draw implements ui.View.
func (p *listPage) Draw(c *ui.Canvas, body ui.Rect) {
	p.sync()
	pad := c.Cols(8, 1)
	y := body.Y + c.Rows(8, 0)
	fw := c.Cols(220, 20)
	if p.find {
		p.find = false
		c.App().Focus(&p.search)
	}
	p.search.Draw(c, body.X+pad, y, fw)
	c.Text(p.summary(), body.X+pad+fw+pad, y+c.Rows(8, 0), 14, false, c.Theme().Text)

	top := y + c.RowHeight() + c.Rows(8, 0)
	area := ui.Rect{X: body.X, Y: top, W: body.W, H: body.Y + body.H - top}
	if p.inTree() {
		p.tree.view.Draw(c, area)
	} else {
		p.muted = c.Theme().Muted
		p.table.Draw(c, area)
	}
}

// Event implements ui.View.
func (p *listPage) Event(e ui.Event) bool {
	if e.Kind == ui.EventKey && e.Key == ui.KeyEscape && p.search.Text != "" {
		p.search.Set("")
		p.table.SetFilter("")
		return true
	}
	if p.inTree() {
		return p.tree.view.Event(e)
	}
	return p.table.Event(e)
}
