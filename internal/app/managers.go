package app

import (
	"context"
	"maps"
	"slices"

	"github.com/DemiCloud/kanidm-admin/internal/kanidm"
)

const managedBy = "entry_managed_by"

// resolveManagers replaces the UUIDs Kanidm sends for "Managed by" with SPNs,
// looked up in entries and in more. A manager that cannot be looked up keeps
// its UUID. It returns the SPN of everything seen: a group or an account can
// manage.
func resolveManagers(ctx context.Context, entries []kanidm.Entry, more ...func(context.Context) ([]kanidm.Entry, error)) []string {
	spn := map[string]string{}
	learn := func(list []kanidm.Entry) {
		for _, e := range list {
			if id, name := e.Get("uuid"), e.Get("spn"); id != "" && name != "" {
				spn[id] = name
			}
		}
	}
	learn(entries)
	for _, list := range more {
		if found, err := list(ctx); err == nil {
			learn(found)
		}
	}
	for _, e := range entries {
		for i, v := range e.Attrs[managedBy] {
			if spn[v] != "" {
				e.Attrs[managedBy][i] = spn[v]
			}
		}
	}
	return slices.Sorted(maps.Values(spn))
}

// withEntries loads every group and account, which the pickers offer, and then
// calls then.
func (r *Root) withEntries(cluster string, then func([]kanidm.Entry)) {
	var all []kanidm.Entry
	r.run(cluster, "Load names", false, func(ctx context.Context, c *kanidm.Client) error {
		all = nil
		for _, list := range []func(context.Context) ([]kanidm.Entry, error){c.Groups, c.Persons, c.ServiceAccounts} {
			found, err := list(ctx)
			if err != nil {
				return err
			}
			all = append(all, found...)
		}
		return nil
	}, func() { then(all) })
}

// withGroups loads the SPN of every group and then calls then.
func (r *Root) withGroups(cluster string, then func([]string)) {
	var all []kanidm.Entry
	r.run(cluster, "Load groups", false, func(ctx context.Context, c *kanidm.Client) (err error) {
		all, err = c.Groups(ctx)
		return err
	}, func() { then(namesOf(all, "spn")) })
}

// groupPick picks one of the groups, filtered by what is typed.
func groupPick(groups []string) *input {
	return pick("Group", "", "type to filter", groups)
}

// namesOf is the sorted attr of the entries, without those in not.
func namesOf(entries []kanidm.Entry, attr string, not ...string) []string {
	var out []string
	for _, e := range entries {
		if v := e.Get(attr); v != "" && !slices.Contains(not, v) {
			out = append(out, v)
		}
	}
	slices.Sort(out)
	return out
}

// managerPick picks who manages an entry, or nobody.
func managerPick(value, hint string, entries []kanidm.Entry) *input {
	return pick("Managed by", value, hint, append([]string{unset}, namesOf(entries, "spn")...))
}
