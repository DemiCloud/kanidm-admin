package app

import (
	"context"

	"github.com/DemiCloud/DemiGlass/ui"
	"github.com/DemiCloud/kanidm-admin/internal/kanidm"
)

const radiusTitle = "RADIUS" // persons only

// radiusView says whether a person has a RADIUS secret, and acts on it. The
// secret is not kept: it is read again each time it is shown.
type radiusView struct {
	r                  *Root
	cluster, uuid      string
	person             func() string // the name as it is now
	form               formView
	loaded, set        bool
	gen, seq           int
	show, make, remove func()
}

func (r *Root) radius(cluster string, e func() kanidm.Entry) *radiusView {
	v := &radiusView{r: r, cluster: cluster, uuid: e().Get("uuid"), person: func() string { return e().Get("name") }}
	v.show = v.reveal
	v.make = v.generate
	v.remove = v.confirmDelete
	v.refresh()
	return v
}

func (v *radiusView) refresh() {
	v.gen = v.r.gen
	v.seq++
	seq, uuid := v.seq, v.uuid
	var set bool
	v.r.run(v.cluster, "Load", false, func(ctx context.Context, c *kanidm.Client) error {
		secret, err := c.RadiusSecret(ctx, uuid)
		set = secret != ""
		return err
	}, func() {
		if seq == v.seq {
			v.loaded, v.set = true, set
		}
	})
}

func (v *radiusView) reveal() {
	var secret string
	name, uuid := v.person(), v.uuid
	v.r.run(v.cluster, "Show RADIUS secret", false, func(ctx context.Context, c *kanidm.Client) (err error) {
		secret, err = c.RadiusSecret(ctx, uuid)
		return err
	}, func() {
		if secret == "" {
			v.r.app.Alert("Show RADIUS secret", "No RADIUS secret is visible.")
			v.refresh()
			return
		}
		v.r.reveal("RADIUS secret of "+name, "secret", secret, "")
	})
}

func (v *radiusView) generate() {
	r, cluster, name, uuid := v.r, v.cluster, v.person(), v.uuid
	do := func() {
		var secret string
		r.run(cluster, "Generate RADIUS secret", true, func(ctx context.Context, c *kanidm.Client) (err error) {
			secret, err = c.NewRadiusSecret(ctx, uuid)
			return err
		}, func() { r.reveal("RADIUS secret of "+name, "secret", secret, "") })
	}
	if !v.set {
		do()
		return
	}
	r.app.ConfirmDanger("Regenerate RADIUS secret", "Issue a new RADIUS secret for "+name+" on "+cluster+
		"? Devices using the old one stop connecting. It cannot be undone.", "Regenerate", do)
}

func (v *radiusView) confirmDelete() {
	r, cluster, name, uuid := v.r, v.cluster, v.person(), v.uuid
	r.app.ConfirmDanger("Delete RADIUS secret", "Delete the RADIUS secret of "+name+" on "+cluster+
		"? Devices using it stop connecting. It cannot be restored.", "Delete", func() {
		r.run(cluster, "Delete RADIUS secret", true, func(ctx context.Context, c *kanidm.Client) error {
			return c.DeleteRadiusSecret(ctx, uuid)
		}, nil)
	})
}

// Draw implements ui.View.
func (v *radiusView) Draw(c *ui.Canvas, rect ui.Rect) {
	if v.gen != v.r.gen {
		v.refresh()
	}
	show, remove, label := v.show, v.remove, "Regenerate"
	switch {
	case !v.loaded:
		v.form.note, show, remove = "Loading...", nil, nil
	case v.set:
		v.form.note = "A RADIUS secret is set."
	default:
		v.form.note, show, remove, label = "No RADIUS secret is visible to this session.", nil, nil, "Generate"
	}
	generate := v.make
	if !v.loaded {
		generate = nil // unknown whether it would replace one
	}
	v.form.buttons = []button{{"Show secret", show}, {label, generate}, {"Delete secret", remove}}
	v.form.Draw(c, rect)
}

// Event implements ui.View.
func (v *radiusView) Event(e ui.Event) bool { return v.form.Event(e) }
