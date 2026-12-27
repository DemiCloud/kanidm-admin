package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/DemiCloud/DemiGlass/ui"

	"github.com/DemiCloud/kanidm-admin/internal/kanidm"
)

// Raw entry operations: JSON in, JSON out.

const rawTitle = "Raw entries"

var rawOps = []struct{ label, op, sample string }{
	{"Search", kanidm.RawSearch, `{"filter": {"eq": ["name", "idm_admins"]}}`},
	{"Create", kanidm.RawCreate, `{"entries": [{"attrs": {"class": ["group"], "name": ["example"]}}]}`},
	{"Modify", kanidm.RawModify, `{"filter": {"eq": ["name", "example"]},
 "modlist": {"mods": [{"present": ["description", "text"]}]}}`},
	{"Delete", kanidm.RawDelete, `{"filter": {"eq": ["name", "example"]}}`},
}

type rawView struct {
	r        *Root
	cluster  string
	op       ui.Combo
	request  *ui.TextArea
	response *ui.CodeBlock
	sample   string // what request was last filled with
	focused  bool
}

func (r *Root) newRawView(cluster string) *rawView {
	v := &rawView{r: r, cluster: cluster, sample: rawOps[0].sample}
	for _, o := range rawOps {
		v.op.Items = append(v.op.Items, o.label)
	}
	v.request = ui.NewTextArea(v.sample)
	v.response = ui.NewCodeBlock("", "")
	v.op.OnChange = func(i int) {
		// A request that was typed is left alone.
		if i >= 0 && v.request.Text() == v.sample {
			v.sample = rawOps[i].sample
			v.request = ui.NewTextArea(v.sample)
		}
	}
	return v
}

func (r *Root) rawEntries(cluster string) { r.newRawView(cluster).open() }

func (v *rawView) open() {
	d := &ui.Dialog{Title: rawTitle, Body: v, BodySize: ui.Size{W: 760, H: 480}}
	d.Right = []ui.DialogButton{
		{Label: "Close", Cancel: true},
		{Label: "Run", Keep: true, Do: v.run},
	}
	d.Open(v.r.app)
}

// Draw implements ui.View.
func (v *rawView) Draw(c *ui.Canvas, r ui.Rect) {
	row := c.Rows(30, 1)
	gap := c.Rows(8, 0)
	// Before the text areas: a frame drops a focus it has not seen drawn.
	if !v.focused {
		c.App().Focus(v.request)
		v.focused = true
	}
	c.Label("Operation")
	v.op.Draw(c, r.X, r.Y, 180)
	top := r.Y + row + gap
	label := c.Rows(22, 1)
	h := (r.Y + r.H - top - gap - 2*label) * 2 / 5
	heading := func(s string) {
		c.Text(s, r.X, top, 14, false, c.Theme().Muted)
		top += label
		c.Label(s)
	}
	heading("Request")
	v.request.Draw(c, ui.Rect{X: r.X, Y: top, W: r.W, H: h})
	top += h + gap
	heading("Answer")
	v.response.Draw(c, ui.Rect{X: r.X, Y: top, W: r.W, H: r.Y + r.H - top})
}

// Event implements ui.View.
func (*rawView) Event(ui.Event) bool { return false }

func (v *rawView) show(s string) {
	lang := "" // a message, not an answer
	if json.Valid([]byte(s)) {
		lang = "json"
	}
	v.response = ui.NewCodeBlock(s, lang)
	v.r.app.Invalidate()
}

func (v *rawView) run() {
	o := rawOps[max(v.op.Selected, 0)]
	body := json.RawMessage(strings.TrimSpace(v.request.Text()))
	var probe map[string]json.RawMessage
	if err := json.Unmarshal(body, &probe); err != nil {
		v.show("Not a JSON object: " + err.Error())
		return
	}
	switch o.op {
	case kanidm.RawSearch:
		v.send(o.label, o.op, body, false)
	case kanidm.RawCreate:
		v.confirm(o.label, o.op, body, "Create these entries on "+v.cluster+"?")
	default:
		// Say how many entries the filter takes before changing them.
		filter, _ := json.Marshal(map[string]json.RawMessage{"filter": probe["filter"]})
		var found int
		v.r.run(v.cluster, o.label, false, func(ctx context.Context, c *kanidm.Client) error {
			out, err := c.Raw(ctx, kanidm.RawSearch, filter)
			if err != nil {
				return err
			}
			var res struct {
				Entries []json.RawMessage `json:"entries"`
			}
			err = json.Unmarshal(out, &res)
			found = len(res.Entries)
			return err
		}, func() {
			if found == 0 {
				v.show("No entry matches the filter; nothing was changed.")
				return
			}
			n := fmt.Sprintf("%d entries", found)
			if found == 1 {
				n = "1 entry"
			}
			v.confirm(o.label, o.op, body, o.label+" "+n+" on "+v.cluster+"?")
		})
	}
}

func (v *rawView) confirm(label, op string, body json.RawMessage, text string) {
	v.r.app.ConfirmDanger(label+" entries", text, label, func() { v.send(label, op, body, true) })
}

func (v *rawView) send(label, op string, body json.RawMessage, changes bool) {
	var out json.RawMessage
	v.r.run(v.cluster, label, changes, func(ctx context.Context, c *kanidm.Client) (err error) {
		out, err = c.Raw(ctx, op, slices.Clone(body))
		return err
	}, func() {
		var b bytes.Buffer
		switch {
		case changes:
			v.show("Done.")
		case json.Indent(&b, out, "", "  ") == nil:
			v.show(b.String())
		default:
			v.show(string(out))
		}
	})
}
