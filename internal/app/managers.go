package app

import (
	"context"

	"github.com/DemiCloud/kanidm-admin/internal/kanidm"
)

const managedBy = "entry_managed_by"

// resolveManagers replaces the UUIDs Kanidm sends for "Managed by" with SPNs,
// looked up in entries and then, while some are unknown, in more. A manager
// that cannot be looked up keeps its UUID.
func resolveManagers(ctx context.Context, entries []kanidm.Entry, more ...func(context.Context) ([]kanidm.Entry, error)) {
	spn := map[string]string{}
	learn := func(list []kanidm.Entry) {
		for _, e := range list {
			if id, name := e.Get("uuid"), e.Get("spn"); id != "" && name != "" {
				spn[id] = name
			}
		}
	}
	unknown := func() bool {
		for _, e := range entries {
			for _, v := range e.Attrs[managedBy] {
				if spn[v] == "" {
					return true
				}
			}
		}
		return false
	}
	learn(entries)
	for _, list := range more {
		if !unknown() {
			break
		}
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
}
