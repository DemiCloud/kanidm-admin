package app

import (
	"context"

	"github.com/DemiCloud/DemiGlass/ui"
	"github.com/DemiCloud/kanidm-admin/internal/kanidm"
)

func newRecyclePage(r *Root) *listPage {
	p := newListPage(r, []column{
		{title: "Name", width: 220, value: attr("name")},
		{title: "Display name", width: 220, value: attr("displayname")},
		{title: "Class", width: 180, value: func(e kanidm.Entry) string {
			for _, c := range []string{"person", "service_account", "group", "oauth2_resource_server"} {
				for _, have := range e.Attrs["class"] {
					if have == c {
						return c
					}
				}
			}
			return ""
		}},
		{title: "UUID", width: 300, value: attr("uuid")},
	})
	p.load = func(ctx context.Context, c *kanidm.Client) ([]kanidm.Entry, error) { return c.RecycleBin(ctx) }
	revive := func(cluster string, e kanidm.Entry) {
		id, name := e.Get("uuid"), e.Get("name")
		r.app.Confirm("Restore "+name, "Restore "+name+" from the recycle bin on "+cluster+"?", "Restore", func() {
			r.run(cluster, "Restore "+name, true, func(ctx context.Context, c *kanidm.Client) error {
				return c.Revive(ctx, id)
			}, nil)
		})
	}
	p.actions = func(cluster string, e kanidm.Entry) []ui.MenuItem {
		return []ui.MenuItem{{Label: "Restore...", Do: func() { revive(cluster, e) }}}
	}
	p.open = revive
	return p
}
