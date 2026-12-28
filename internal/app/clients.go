package app

import (
	"context"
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
		return []ui.MenuItem{do("Open", r.openClient), {Separator: true}, do("Delete", r.deleteEntry)}
	}
	p.open, p.opens = r.openClient, true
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

// clientEntry reads a client again: it has no per-attribute GET.
func clientEntry(ctx context.Context, c *kanidm.Client, uuid string) (kanidm.Entry, error) {
	all, err := c.OAuth2Clients(ctx)
	for _, e := range all {
		if e.Get("uuid") == uuid {
			// Named as the list page names it, or a save sees a change.
			if e.Get("name") == "" {
				e.Attrs["name"] = e.Attrs["oauth2_rs_name"]
			}
			return e, nil
		}
	}
	return kanidm.Entry{}, err
}

func (r *Root) redirects(cluster string, e kanidm.Entry) *manager {
	name, uuid := e.Get("name"), e.Get("uuid")
	const a = "oauth2_rs_origin"
	return r.newManager(cluster, "Add Redirect URL", []ui.Column{{Title: "URL", Width: 600}},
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
				r.record(cluster, "Add redirect URL to "+name, attrsChange(kanidm.OAuth2, uuid, []string{a}, func(ctx context.Context, c *kanidm.Client) error {
					return c.AddAttr(ctx, kanidm.OAuth2, name, a, v)
				}), nil)
				return ""
			}, u)
		},
		func(u string) {
			r.app.ConfirmDanger("Remove redirect URL", "Remove "+u+" from "+name+" on "+cluster+"?", "Remove", func() {
				r.record(cluster, "Remove redirect URL from "+name, attrsChange(kanidm.OAuth2, uuid, []string{a}, func(ctx context.Context, c *kanidm.Client) error {
					return c.RemoveAttr(ctx, kanidm.OAuth2, name, a, u)
				}), nil)
			})
		})
}

// knownScopes are the scopes KanIDM itself gives a meaning to. An application
// may define any others.
var knownScopes = []string{"openid", "profile", "email", "groups", "groups_name", "groups_spn", "groups_uuid", "ssh_publickeys"}

// parseScopeMap splits `group@domain: {"a", "b"}` into group and scopes.
func parseScopeMap(v string) (group, scopes string) {
	group, rest, _ := strings.Cut(v, ": ")
	return group, strings.NewReplacer("{", "", "}", "", "\"", "").Replace(rest)
}

func (r *Root) scopeMaps(cluster string, e kanidm.Entry, sup bool) *manager {
	name, uuid := e.Get("name"), e.Get("uuid")
	a := "oauth2_rs_scope_map"
	if sup {
		a = "oauth2_rs_sup_scope_map"
	}
	scopesInput := func() *input {
		return tags("Scopes", "pick or type", knownScopes).help("Scopes the application may request. OpenID Connect requires openid.")
	}
	// Setting a group\x27s map replaces it, so an edit needs no removal first.
	// loaded is the group's scopes when the form opened.
	save := func(g string, s, loaded []string) {
		short, _, _ := strings.Cut(g, "@")
		k := check{cluster: cluster, object: uuid + "/" + short,
			loaded: kanidm.Attrs{a: loaded}, want: kanidm.Attrs{a: s},
			read: func(ctx context.Context, c *kanidm.Client) (kanidm.Attrs, error) {
				got, err := clientEntry(ctx, c, uuid)
				var now []item
				for _, v := range got.Attrs[a] {
					group, scopes := parseScopeMap(v)
					now = append(now, item{group, []string{group, scopes}})
				}
				return kanidm.Attrs{a: groupScopes(now, g)}, err
			}}
		r.record(cluster, "Set scope map on "+name, scopeMapChange(uuid, g, sup, r.guard(k, func(ctx context.Context, c *kanidm.Client) error {
			return c.SetScopeMap(ctx, name, g, sup, s)
		})), nil)
	}
	var m *manager
	m = r.newManager(cluster, "Add Scope Map", []ui.Column{{Title: "Group", Width: 260}, {Title: "Scopes", Width: 360}},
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
			r.withGroups(cluster, func(groups []string) {
				group := groupPick(groups).help("Group granted the scopes.")
				scopes := scopesInput()
				listed := slices.Clone(m.items)
				r.form("Set a scope map", "Save", func() string {
					g, s := group.val(), scopes.multi.Values()
					if g == "" || len(s) == 0 {
						return "Group and scopes are required."
					}
					save(g, s, groupScopes(listed, g))
					return ""
				}, group, scopes)
			})
		},
		func(group string) {
			r.app.ConfirmDanger("Remove scope map", "Remove the map for "+group+" from "+name+" on "+cluster+"?", "Remove", func() {
				r.record(cluster, "Remove scope map from "+name, scopeMapChange(uuid, group, sup, func(ctx context.Context, c *kanidm.Client) error {
					return c.DeleteScopeMap(ctx, name, group, sup)
				}), nil)
			})
		})
	m.onEdit(func(group string) {
		scopes := scopesInput()
		loaded := groupScopes(m.items, group)
		scopes.multi.SetValues(loaded)
		r.form("Scope map for "+group, "Save", func() string {
			s := scopes.multi.Values()
			if len(s) == 0 {
				return "Scopes are required."
			}
			save(group, s, loaded)
			return ""
		}, scopes)
	})
	m.table.Chips = func(row, col int) []string {
		if col != 1 {
			return nil
		}
		return splitList(m.items[row].cols[col])
	}
	return m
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
	r.app.ConfirmDanger("Reset secret", "Issue a new secret for "+name+" on "+cluster+"? The application stops working until it has it. It cannot be undone.", "Reset secret", func() {
		r.run(cluster, "Reset secret", true, func(ctx context.Context, c *kanidm.Client) error {
			return c.ResetBasicSecret(ctx, name)
		}, func() { r.showSecret(cluster, e) })
	})
}

// sameGroup reports whether a listed group, by SPN, is the one given by SPN or name.
func sameGroup(listed, group string) bool {
	short, _, _ := strings.Cut(listed, "@")
	return listed == group || short == group
}

// groupScopes is a group's scopes among listed scope maps.
func groupScopes(maps []item, group string) []string {
	for _, it := range maps {
		if sameGroup(it.cols[0], group) {
			return splitList(it.cols[1])
		}
	}
	return nil
}
