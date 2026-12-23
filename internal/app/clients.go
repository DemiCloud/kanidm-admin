package app

import (
	"context"
	"maps"
	"slices"
	"strings"

	"github.com/DemiCloud/DemiGlass/ui"
	"github.com/DemiCloud/kanidm-admin/internal/kanidm"
)

const publicClass = "oauth2_resource_server_public"

func isPublic(e kanidm.Entry) bool { return slices.Contains(e.Attrs["class"], publicClass) }

func newClientsPage(r *Root) *listPage {
	p := newListPage(r, []column{
		{title: "Name", width: 180, value: attr("name"), edit: "name"},
		{title: "Type", width: 100, value: func(e kanidm.Entry) string {
			if isPublic(e) {
				return "Public"
			}
			return "Confidential"
		}},
		{title: "Display name", width: 220, value: attr("displayname"), edit: "displayname"},
		{title: "Landing page", width: 300, value: attr("oauth2_rs_origin_landing"), edit: "oauth2_rs_origin_landing"},
	})
	p.load = func(ctx context.Context, c *kanidm.Client) ([]kanidm.Entry, error) {
		entries, err := loadKind(ctx, kanidm.OAuth2, c.OAuth2Clients)
		for _, e := range entries {
			if e.Get("name") == "" {
				e.Attrs["name"] = e.Attrs["oauth2_rs_name"]
			}
		}
		return entries, err
	}
	p.create = func(cluster string) []ui.MenuItem {
		return []ui.MenuItem{
			{Label: "Confidential client", Do: func() { r.newClient(cluster, false) }},
			{Label: "Public client", Do: func() { r.newClient(cluster, true) }},
		}
	}
	p.actions = func(cluster string, e kanidm.Entry) []ui.MenuItem {
		do := func(label string, fn func(string, kanidm.Entry)) ui.MenuItem {
			return ui.MenuItem{Label: label, Do: func() { fn(cluster, e) }}
		}
		items := []ui.MenuItem{
			do("Edit", r.editClient),
			do("Settings", r.editClientSettings),
			do("Redirect URLs", r.redirects),
			do("Scope maps", func(cl string, e kanidm.Entry) { r.scopeMaps(cl, e, false) }),
			do("Supplementary scope maps", func(cl string, e kanidm.Entry) { r.scopeMaps(cl, e, true) }),
			do("Claim maps", r.claimMaps),
			do("Set image", r.setImage),
		}
		if len(e.Attrs["image"]) > 0 {
			items = append(items, do("Remove image", r.removeImage))
		}
		if !isPublic(e) {
			items = append(items, do("Show secret", r.showSecret), do("Reset secret", r.resetSecret))
		}
		return append(items, ui.MenuItem{Separator: true}, do("Delete", r.deleteEntry))
	}
	return p
}

func (r *Root) newClient(cluster string, public bool) {
	name, display := text("Name", "", "wiki"), text("Display name", "", "Team wiki")
	landing := text("Landing page", "", "https://wiki.example.com/")
	title := "New confidential client"
	if public {
		title = "New public client"
	}
	r.form(title, "Create", func() string {
		n, d, l := name.val(), display.val(), landing.val()
		if n == "" || d == "" || l == "" {
			return "All fields are required."
		}
		r.record(cluster, "Create "+n, creation(kanidm.OAuth2, n, func(ctx context.Context, c *kanidm.Client) error {
			return c.CreateOAuth2(ctx, public, kanidm.Attrs{
				"name": {n}, "displayname": {d},
				"oauth2_rs_origin_landing": {l}, "oauth2_strict_redirect_uri": {"true"},
			})
		}), nil)
		return ""
	}, name, display, landing)
}

func (r *Root) editClient(cluster string, e kanidm.Entry) {
	id := e.Get("name")
	name := text("Name", e.Get("name"), "")
	display := text("Display name", e.Get("displayname"), "")
	landing := text("Landing page", e.Get("oauth2_rs_origin_landing"), "")
	fields := map[string]*input{"name": name, "displayname": display, "oauth2_rs_origin_landing": landing}
	r.form("Edit "+id, "Save", func() string {
		patch := changed(e, fields)
		if len(patch) == 0 {
			return ""
		}
		if name.val() == "" {
			return "Name cannot be empty."
		}
		r.record(cluster, "Save "+id, attrsChange(kanidm.OAuth2, e.Get("uuid"), slices.Sorted(maps.Keys(patch)), func(ctx context.Context, c *kanidm.Client) error {
			return c.Patch(ctx, kanidm.OAuth2, id, patch)
		}), nil)
		return ""
	}, name, display, landing)
}

// clientEntry reads a client again: it has no per-attribute GET.
func clientEntry(ctx context.Context, c *kanidm.Client, uuid string) (kanidm.Entry, error) {
	all, err := c.OAuth2Clients(ctx)
	for _, e := range all {
		if e.Get("uuid") == uuid {
			return e, nil
		}
	}
	return kanidm.Entry{}, err
}

func (r *Root) redirects(cluster string, e kanidm.Entry) {
	name, uuid := e.Get("name"), e.Get("uuid")
	const a = "oauth2_rs_origin"
	r.manage("Redirect URLs of "+name, "Add Redirect URL", []ui.Column{{Title: "URL", Width: 600}},
		func(ctx context.Context, c *kanidm.Client) ([]item, error) {
			got, err := clientEntry(ctx, c, uuid)
			var out []item
			for _, u := range got.Attrs[a] {
				out = append(out, item{u, []string{u}})
			}
			return out, err
		},
		func() {
			u := text("URL", "", "https://wiki.example.com/oauth2/callback")
			r.form("Add redirect URL", "Add", func() string {
				v := u.val()
				if v == "" {
					return "Enter a URL."
				}
				r.record(cluster, "Add redirect URL", attrsChange(kanidm.OAuth2, uuid, []string{a}, func(ctx context.Context, c *kanidm.Client) error {
					return c.AddAttr(ctx, kanidm.OAuth2, name, a, v)
				}), nil)
				return ""
			}, u)
		},
		func(u string) {
			r.app.ConfirmDanger("Remove redirect URL", "Remove "+u+" from "+name+" on "+cluster+"?", "Remove", func() {
				r.record(cluster, "Remove redirect URL", attrsChange(kanidm.OAuth2, uuid, []string{a}, func(ctx context.Context, c *kanidm.Client) error {
					return c.RemoveAttr(ctx, kanidm.OAuth2, name, a, u)
				}), nil)
			})
		})
}

// parseScopeMap splits `group@domain: {"a", "b"}` into group and scopes.
func parseScopeMap(v string) (group, scopes string) {
	group, rest, _ := strings.Cut(v, ": ")
	return group, strings.NewReplacer("{", "", "}", "", "\"", "").Replace(rest)
}

func (r *Root) scopeMaps(cluster string, e kanidm.Entry, sup bool) {
	name, uuid := e.Get("name"), e.Get("uuid")
	a, title := "oauth2_rs_scope_map", "Scope maps of "+name
	if sup {
		a, title = "oauth2_rs_sup_scope_map", "Supplementary scope maps of "+name
	}
	r.manage(title, "Add Scope Map", []ui.Column{{Title: "Group", Width: 260}, {Title: "Scopes", Width: 360}},
		func(ctx context.Context, c *kanidm.Client) ([]item, error) {
			got, err := clientEntry(ctx, c, uuid)
			var out []item
			for _, v := range got.Attrs[a] {
				group, scopes := parseScopeMap(v)
				out = append(out, item{group, []string{group, scopes}})
			}
			return out, err
		},
		func() {
			group := text("Group", "", "developers")
			scopes := text("Scopes", "openid profile email", "")
			r.form("Set a scope map", "Save", func() string {
				g, s := group.val(), scopes.list()
				if g == "" || len(s) == 0 {
					return "Group and scopes are required."
				}
				r.record(cluster, "Set scope map", scopeMapChange(uuid, name, g, sup, func(ctx context.Context, c *kanidm.Client) error {
					return c.SetScopeMap(ctx, name, g, sup, s)
				}), nil)
				return ""
			}, group, scopes)
		},
		func(group string) {
			r.app.ConfirmDanger("Remove scope map", "Remove the map for "+group+" from "+name+" on "+cluster+"?", "Remove", func() {
				r.record(cluster, "Remove scope map", scopeMapChange(uuid, name, group, sup, func(ctx context.Context, c *kanidm.Client) error {
					return c.DeleteScopeMap(ctx, name, group, sup)
				}), nil)
			})
		})
}

func (r *Root) showSecret(cluster string, e kanidm.Entry) {
	name := e.Get("name")
	var secret string
	r.run(cluster, "Show secret", false, func(ctx context.Context, c *kanidm.Client) (err error) {
		secret, err = c.BasicSecret(ctx, name)
		return err
	}, func() { r.reveal("Client secret of "+name, "secret", secret, "") })
}

func (r *Root) resetSecret(cluster string, e kanidm.Entry) {
	name := e.Get("name")
	r.app.ConfirmDanger("Reset secret", "Issue a new secret for "+name+" on "+cluster+"? The application stops working until it has it.", "Reset secret", func() {
		r.run(cluster, "Reset secret", true, func(ctx context.Context, c *kanidm.Client) error {
			return c.ResetBasicSecret(ctx, name)
		}, func() { r.showSecret(cluster, e) })
	})
}
