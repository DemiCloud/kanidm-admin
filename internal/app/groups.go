package app

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/DemiCloud/DemiGlass/ui"
	"github.com/DemiCloud/kanidm-admin/internal/kanidm"
)

func newGroupsPage(r *Root) *listPage {
	p := newListPage(r, []column{
		{title: "Name", width: 220, value: attr("name"), edit: "name"},
		{title: "Members", width: 100, value: func(e kanidm.Entry) string { return strconv.Itoa(len(e.Attrs["member"])) }, edit: "member"},
		{title: "Privileged", width: 100, value: privilegedFlag},
		{title: "Description", width: 240, value: attr("description"), edit: "description"},
		{title: "SPN", width: 260, value: attr("spn")},
		{title: "Email", width: 220, value: attr("mail"), edit: "mail", hidden: true},
		{title: "Managed by", width: 220, value: attr("entry_managed_by"), edit: "entry_managed_by", hidden: true},
		{title: "POSIX", width: posixWidth, value: posixFlag, edit: "posix", hidden: true},
		{title: "GID number", width: 120, value: attr("gidnumber"), edit: "gidnumber", hidden: true},
		{title: "UUID", width: 300, value: attr("uuid"), hidden: true},
	})
	p.load = func(ctx context.Context, c *kanidm.Client) ([]kanidm.Entry, error) {
		groups, err := loadKind(ctx, kanidm.Group, c.Groups)
		if err == nil {
			r.offerManagers(c, resolveManagers(ctx, groups, c.Persons, c.ServiceAccounts))
		}
		return groups, err
	}
	p.create = func(cluster string) []ui.MenuItem {
		return []ui.MenuItem{{Label: "Group", Do: func() { r.newGroup(cluster) }}}
	}
	p.actions = func(cluster string, e kanidm.Entry) []ui.MenuItem {
		do := func(label string, fn func(string, kanidm.Entry)) ui.MenuItem {
			return ui.MenuItem{Label: label, Do: func() { fn(cluster, e) }}
		}
		return []ui.MenuItem{
			do("Open", r.openGroup),
			{Separator: true},
			do("Delete", r.deleteEntry),
		}
	}
	p.open, p.opens = r.openGroup, true
	p.tree = newTree(p)
	return p
}

func (r *Root) newGroup(cluster string) {
	r.withEntries(cluster, func(all []kanidm.Entry) { r.newGroupForm(cluster, all) })
}

func (r *Root) newGroupForm(cluster string, all []kanidm.Entry) {
	name := text("Name", "", "developers")
	manager := managerPick("", "unset: server default", all)
	r.form("New group", "Create", func() string {
		n := name.val()
		if n == "" {
			return "A name is required."
		}
		attrs := kanidm.Attrs{"name": {n}}
		if m := manager.val(); m != "" {
			attrs["entry_managed_by"] = []string{m}
		}
		r.record(cluster, "Create "+n, creation(kanidm.Group, n, func(ctx context.Context, c *kanidm.Client) error {
			return c.Create(ctx, kanidm.Group, attrs)
		}), nil)
		return ""
	}, name, manager)
}

// memberList is the members of a group, to add to and remove from.
func (r *Root) memberList(cluster string, e kanidm.Entry) *manager {
	id, name := e.Get("uuid"), e.Get("name")
	return r.newManager(cluster, "Add Member", []ui.Column{{Title: "Member", Width: 580}},
		func(ctx context.Context, c *kanidm.Client) ([]item, error) {
			members, err := c.Attr(ctx, kanidm.Group, id, "member")
			var out []item
			for _, m := range members {
				out = append(out, item{m, []string{m}})
			}
			return out, err
		},
		func() { r.addMember(cluster, e) },
		func(member string) {
			r.app.ConfirmDanger("Remove member", "Remove "+member+" from "+name+" on "+cluster+"?", "Remove", func() {
				r.record(cluster, "Remove from "+name, attrsChange(kanidm.Group, id, []string{"member"}, func(ctx context.Context, c *kanidm.Client) error {
					return c.RemoveAttr(ctx, kanidm.Group, id, "member", member)
				}), nil)
			})
		})
}

// addMember picks one group or account that is not a member yet.
func (r *Root) addMember(cluster string, e kanidm.Entry) {
	id, name := e.Get("uuid"), e.Get("name")
	r.withEntries(cluster, func(all []kanidm.Entry) {
		have := []string{name}
		var members []string
		r.run(cluster, "Load members", false, func(ctx context.Context, c *kanidm.Client) (err error) {
			members, err = c.Attr(ctx, kanidm.Group, id, "member")
			return err
		}, func() {
			for _, m := range members {
				have = append(have, short(m))
			}
			who := pick("Member", "", "type to filter", namesOf(all, "name", have...))
			r.form("Add a member to "+name, "Add", func() string {
				m := who.val()
				if m == "" {
					return "Choose a member."
				}
				r.record(cluster, "Add to "+name, attrsChange(kanidm.Group, id, []string{"member"}, func(ctx context.Context, c *kanidm.Client) error {
					return c.AddAttr(ctx, kanidm.Group, id, "member", m)
				}), nil)
				return ""
			}, who)
		})
	})
}

// policy lists the account policy attributes a group can carry.
var policy = []struct {
	attr, label, hint string
	options           []string // a drop-down of these, not text
	tip               string
}{
	{"authsession_expiry", "Session expiry (s)", "seconds", nil,
		"Session lifetime."},
	{"privilege_expiry", "Write mode expiry (s)", "seconds", nil,
		"Write mode duration after re-authentication."},
	{"auth_password_minimum_length", "Password min length", "characters", nil,
		"Minimum password length."},
	{"credential_type_minimum", "Minimum credential", "", []string{"any", "mfa", "passkey", "attested_passkey"},
		"Minimum credential type. mfa: second factor or passkey. attested_passkey: approved security keys only."},
	{"limit_search_max_results", "Search result limit", "entries", nil,
		"Maximum results per search."},
	{"limit_search_max_filter_test", "Search filter test limit", "entries", nil,
		"Maximum entries examined by an unindexed search."},
	{"allow_primary_cred_fallback", "Primary password fallback", "", []string{"true", "false"},
		"LDAP accepts the main password if no Unix password is set."},
}

func (r *Root) savePolicy(cluster string, e kanidm.Entry, want map[string]string, stale func([]string)) {
	id, set := e.Get("uuid"), false
	for n, v := range want {
		set = set || v != e.Get(n)
	}
	if !set {
		r.app.Toast("Nothing to save")
		return
	}
	enable := !slices.Contains(e.Attrs["class"], "account_policy")
	sent, values := []string{}, kanidm.Attrs{}
	for _, n := range slices.Sorted(maps.Keys(want)) {
		if want[n] != e.Get(n) {
			sent, values[n] = append(sent, n), attrValues(want[n])
		}
	}
	k := entryCheck(cluster, kanidm.Group, e, sent, values)
	k.stale = stale
	write := r.guard(k, func(ctx context.Context, c *kanidm.Client) error {
		if enable {
			if err := c.AddAttr(ctx, kanidm.Group, id, "class", "account_policy"); err != nil {
				return err
			}
		}
		err := setAttrs(ctx, c, e, want)
		if err != nil && enable {
			return fmt.Errorf("account policy was enabled\n%w", err)
		}
		return err
	})
	do := attrsChange(kanidm.Group, id, slices.Sorted(maps.Keys(want)), write)
	if enable {
		do = withPolicyClass(id, do)
	}
	r.confirmChanges("Set account policy of "+e.Get("name"), k, func() {
		r.record(cluster, "Set account policy of "+e.Get("name"), do, nil)
	})
}

// withPolicyClass makes the undo of the change that enabled account policy on a
// group also remove the class, unless the policy holds something else by then.
func withPolicyClass(id string, do reversible) reversible {
	return func(ctx context.Context, c *kanidm.Client) (call, error) {
		back, err := do(ctx, c)
		if back == nil || err != nil {
			return back, err
		}
		restored := false // a retry only has the class left to remove
		return func(ctx context.Context, c *kanidm.Client) error {
			if !restored {
				if err := back(ctx, c); err != nil {
					return err
				}
				restored = true
			}
			for _, f := range policy {
				if v, err := c.Attr(ctx, kanidm.Group, id, f.attr); err != nil || len(v) > 0 {
					return err
				}
			}
			return c.RemoveAttr(ctx, kanidm.Group, id, "class", "account_policy")
		}, nil
	}
}

// tree shows which groups contain which. A member of several groups appears
// under each.
type tree struct {
	view  ui.Tree
	page  *listPage
	bySPN map[string]kanidm.Entry
	entry map[*ui.TreeNode]string   // the group a node stands for
	path  map[*ui.TreeNode][]string // an unopened group node's way down
}

func newTree(p *listPage) *tree {
	t := &tree{page: p}
	t.view.OnMenu = func(n *ui.TreeNode) []ui.MenuItem {
		if e, ok := t.current(); ok && n != nil && p.client != nil {
			return p.entryMenu(p.cluster, e)
		}
		return p.newItems()
	}
	t.view.OnActivate = func(*ui.TreeNode) {
		if e, ok := t.current(); ok && p.client != nil {
			p.open(p.cluster, e)
		}
	}
	t.view.OnExpand = t.expand
	return t
}

// expand fills a group node the first time it is opened.
func (t *tree) expand(n *ui.TreeNode) {
	path, ok := t.path[n]
	if !ok {
		return
	}
	members := slices.Clone(t.bySPN[t.entry[n]].Attrs["member"])
	sort.Strings(members)
	n.Children = nil
	for _, m := range members {
		n.Children = append(n.Children, t.node(m, path))
	}
}

func (t *tree) current() (kanidm.Entry, bool) {
	spn, ok := t.entry[t.view.Selected]
	if !ok {
		return kanidm.Entry{}, false
	}
	e, ok := t.bySPN[spn]
	return e, ok
}

// build makes the top level: the groups that are in no other group.
func (t *tree) build(groups []kanidm.Entry) {
	t.bySPN, t.entry = map[string]kanidm.Entry{}, map[*ui.TreeNode]string{}
	t.path = map[*ui.TreeNode][]string{}
	for _, g := range groups {
		t.bySPN[g.Get("spn")] = g
	}
	nested := map[string]bool{}
	for _, g := range groups {
		for _, m := range g.Attrs["member"] {
			if m != g.Get("spn") {
				nested[m] = true
			}
		}
	}
	var top []string
	for spn := range t.bySPN {
		if !nested[spn] {
			top = append(top, spn)
		}
	}
	sort.Strings(top)
	t.view.Roots, t.view.Selected = nil, nil
	for _, spn := range top {
		t.view.Roots = append(t.view.Roots, t.node(spn, nil))
	}
}

// node makes the node for a member; above are the groups on the way to it.
func (t *tree) node(spn string, above []string) *ui.TreeNode {
	name, _, _ := strings.Cut(spn, "@")
	g, isGroup := t.bySPN[spn]
	n := &ui.TreeNode{Text: name}
	if !isGroup {
		return n
	}
	t.entry[n] = spn
	if privileged(g) {
		n.Text += " (privileged)"
	}
	switch {
	case slices.Contains(above, spn):
		n.Text += " (cycle)"
	case len(g.Attrs["member"]) > 0:
		t.path[n] = append(slices.Clone(above), spn)
		n.Lazy = true
	}
	return n
}
