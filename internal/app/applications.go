package app

import (
	"context"
	"maps"
	"slices"

	"github.com/DemiCloud/DemiGlass/ui"
	"github.com/DemiCloud/kanidm-admin/internal/kanidm"
)

const applicationTitle = "Applications"

// Applications are service accounts, so changing and deleting one goes the way
// of a service account. Their passwords are each person's own and are not here.
func newApplicationsPage(r *Root) *listPage {
	p := newListPage(r, []column{
		{title: "Name", width: 220, value: attr("name")},
		{title: "Display name", width: 260, value: attr("displayname")},
		{title: "Group", width: 320, value: attr(kanidm.LinkedGroup)},
	})
	// The server answers others with an empty list, not a refusal.
	p.none = "None visible: applications are managed by idm_admins"
	p.load = func(ctx context.Context, c *kanidm.Client) ([]kanidm.Entry, error) {
		return loadKind(ctx, kanidm.ServiceAccount, c.Applications)
	}
	p.create = func(cluster string) []ui.MenuItem {
		return []ui.MenuItem{{Label: "Application", Do: func() { r.newApplication(cluster) }}}
	}
	p.actions = func(cluster string, e kanidm.Entry) []ui.MenuItem {
		return []ui.MenuItem{
			{Label: "Open", Do: func() { r.editApplication(cluster, e) }},
			{Separator: true},
			{Label: "Delete", Do: func() { r.deleteEntry(cluster, e) }},
		}
	}
	p.open, p.opens = r.editApplication, true
	return p
}

func (r *Root) newApplication(cluster string) {
	r.withGroups(cluster, func(groups []string) {
		name, display := text("Name", "", "mail"), text("Display name", "", "Mail server")
		group := groupPick(groups)
		r.form("New application", "Create", func() string {
			n, d, g := name.val(), display.val(), group.val()
			if n == "" || d == "" || g == "" {
				return "All fields are required."
			}
			r.record(cluster, "Create "+n, creation(kanidm.ServiceAccount, n, func(ctx context.Context, c *kanidm.Client) error {
				return c.NewApplication(ctx, n, d, g)
			}), nil)
			return ""
		}, name, display, group)
	})
}

func (r *Root) editApplication(cluster string, e kanidm.Entry) {
	r.withGroups(cluster, func(groups []string) {
		was, uuid := e.Get("name"), e.Get("uuid")
		name, display := text("Name", was, "mail"), text("Display name", e.Get("displayname"), "Mail server")
		group := pick("Group", e.Get(kanidm.LinkedGroup), "type to filter", groups)
		r.form("Application "+was, "Save", func() string {
			if name.val() == "" || display.val() == "" || group.val() == "" {
				return "All fields are required."
			}
			patch := changed(e, map[string]*input{"name": name, "displayname": display, kanidm.LinkedGroup: group})
			if len(patch) == 0 {
				r.app.Toast("Nothing to save")
				return ""
			}
			names := slices.Sorted(maps.Keys(patch))
			k := listCheck(cluster, e, names, patch, (*kanidm.Client).Applications)
			r.record(cluster, "Save "+was, attrsChange(kanidm.ServiceAccount, uuid, names,
				r.guard(k, func(ctx context.Context, c *kanidm.Client) error {
					return c.Patch(ctx, kanidm.ServiceAccount, uuid, patch)
				})), nil)
			return ""
		}, name, display, group)
	})
}
