package app

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/DemiCloud/DemiGlass/ui"

	"github.com/DemiCloud/kanidm-admin/internal/kanidm"
)

// The message queue and the server's feature switches.

const (
	messagesTitle = "Message queue"
	featuresTitle = "Server features"
)

// localTime shows a server's time here; one that does not parse stays as it is.
func localTime(s string) string {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return s
	}
	return t.In(time.Local).Format("2006-01-02 15:04")
}

func (r *Root) messageQueue(cluster string) {
	openManager(r, messagesTitle, 760, r.messageList(cluster))
}

func (r *Root) messageList(cluster string) *manager {
	var sent []string // ids of delivered messages, as of the last load
	var m *manager
	change := func(what string, fn func(ctx context.Context, c *kanidm.Client) error) {
		r.run(cluster, what, true, fn, m.refresh)
	}
	m = r.newManager(cluster, "", []ui.Column{
		{Title: "To", Width: 240}, {Title: "Message", Width: 180}, {Title: "Send after", Width: 140}, {Title: "Sent", Width: 140},
	}, func(ctx context.Context, c *kanidm.Client) ([]item, error) {
		all, err := c.Messages(ctx)
		var out []item
		var done []string
		for _, msg := range all {
			out = append(out, item{msg.ID, []string{strings.Join(msg.To, ", "), msg.Template, localTime(msg.SendAfter), localTime(msg.SentAt)}})
			if msg.SentAt != "" {
				done = append(done, msg.ID)
			}
		}
		r.app.Post(func() { sent = done })
		return out, err
	}, nil, nil)
	m.none = "None queued, or not visible to this account"
	m.more = func(id string) []ui.MenuItem {
		if slices.Contains(sent, id) {
			return []ui.MenuItem{{Label: "Send Again", Do: func() {
				change("Send again", func(ctx context.Context, c *kanidm.Client) error { return c.Resend(ctx, id) })
			}}}
		}
		return []ui.MenuItem{{Label: "Mark as Sent", Do: func() {
			r.app.Confirm("Mark as sent", "Mark this message as sent on "+cluster+"? It will not be delivered. It cannot be undone.", "Mark as sent", func() {
				change("Mark as sent", func(ctx context.Context, c *kanidm.Client) error { return c.MarkSent(ctx, id) })
			})
		}}}
	}
	m.note = "Right-click a message for what can be done with it."
	return m
}

// sendTestMessage queues a mail to the person, to try the server's mail sender.
func (r *Root) sendTestMessage(cluster string, e kanidm.Entry) {
	name, id := e.Get("name"), e.Get("uuid")
	r.app.Confirm("Send test message", "Queue a test email to "+name+" on "+cluster+"?", "Send", func() {
		r.run(cluster, "Send test message", true, func(ctx context.Context, c *kanidm.Client) error {
			return c.SendTestMessage(ctx, id)
		}, func() { r.app.Toast("Test message queued") })
	})
}

// setFeature switches a feature and returns the call that switches it back,
// unless it is no longer as set here.
func setFeature(id string, on bool) reversible {
	return func(ctx context.Context, c *kanidm.Client) (call, error) {
		if err := c.SetFeature(ctx, id, on); err != nil {
			return nil, err
		}
		tried := false
		return func(ctx context.Context, c *kanidm.Client) error {
			all, _, err := c.Features(ctx)
			i := slices.IndexFunc(all, func(f kanidm.Feature) bool { return f.ID == id })
			switch {
			case err != nil:
				return err
			case i < 0:
				return errors.New("the feature is not visible; nothing was undone")
			case all[i].Enabled != on && tried:
				return nil // an earlier attempt arrived
			case all[i].Enabled != on:
				return errChangedSince
			}
			tried = true
			return c.SetFeature(ctx, id, !on)
		}, nil
	}
}

func (r *Root) serverFeatures(cluster string) {
	openManager(r, featuresTitle, 760, r.featureList(cluster))
}

func (r *Root) featureList(cluster string) *manager {
	var all []kanidm.Feature // as of the last load
	var m *manager
	m = r.newManager(cluster, "", []ui.Column{
		{Title: "Feature", Width: 210}, {Title: "Enabled", Width: 80}, {Title: "Description", Width: 440},
	}, func(ctx context.Context, c *kanidm.Client) ([]item, error) {
		got, supported, err := c.Features(ctx)
		var out []item
		for _, f := range got {
			on := "No"
			if f.Enabled {
				on = "Yes"
			}
			out = append(out, item{f.ID, []string{f.Name, on, f.Description}})
		}
		r.app.Post(func() {
			all = got
			if !supported && err == nil {
				m.none = "This server has no feature switches"
			}
		})
		return out, err
	}, nil, nil)
	m.none = "None visible: features are managed by admin"
	m.more = func(id string) []ui.MenuItem {
		i := slices.IndexFunc(all, func(f kanidm.Feature) bool { return f.ID == id })
		if i < 0 {
			return nil
		}
		name, on, verb := all[i].Name, !all[i].Enabled, "Enable"
		if !on {
			verb = "Disable"
		}
		return []ui.MenuItem{{Label: verb, Do: func() {
			r.app.Confirm(verb+" feature", verb+" "+name+" on "+cluster+"?", verb, func() {
				r.record(cluster, verb+" "+name, setFeature(id, on), m.refresh)
			})
		}}}
	}
	m.note = "Right-click a feature to switch it."
	return m
}

// openManager shows a list in a dialog of its own.
func openManager(r *Root, title string, width int32, m *manager) {
	d := &ui.Dialog{Title: title, Body: m, BodySize: ui.Size{W: width, H: 420}}
	d.Right = []ui.DialogButton{{Label: "Close", Cancel: true}}
	d.Open(r.app)
}
