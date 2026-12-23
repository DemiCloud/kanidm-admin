package app

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"github.com/DemiCloud/DemiGlass/ui"
	"github.com/DemiCloud/kanidm-admin/internal/kanidm"
)

// highPrivilege is the built-in group Kanidm puts every privileged group in.
const highPrivilege = "idm_high_privilege"

// privileged reports whether a group grants administrative rights, itself or
// through the groups it is in.
func privileged(g kanidm.Entry) bool {
	return g.Get("name") == highPrivilege || slices.ContainsFunc(g.Attrs["memberof"], func(spn string) bool {
		return short(spn) == highPrivilege
	})
}

// short is an spn without its domain.
func short(spn string) string {
	name, _, _ := strings.Cut(spn, "@")
	return name
}

func privilegedFlag(g kanidm.Entry) string {
	if privileged(g) {
		return "Yes"
	}
	return ""
}

// accessRows is every group an account is in: name, how it got there and
// whether that is privileged, privileged ones first. Kanidm's memberof already
// includes the inherited groups.
func accessRows(account kanidm.Entry, groups []kanidm.Entry) [][3]string {
	of := account.Attrs["memberof"]
	bySPN := map[string]kanidm.Entry{}
	for _, g := range groups {
		bySPN[g.Get("spn")] = g
	}
	var rows [][3]string
	for _, spn := range of {
		g := bySPN[spn]
		how := "direct"
		if !slices.Contains(account.Attrs["directmemberof"], spn) {
			var through []string
			for _, m := range g.Attrs["member"] {
				if m != spn && slices.Contains(of, m) {
					through = append(through, short(m))
				}
			}
			slices.Sort(through)
			how = "automatic"
			if len(through) > 0 {
				how = "through " + strings.Join(through, ", ")
			}
		}
		flag := privilegedFlag(g)
		if short(spn) == highPrivilege {
			flag = "Yes"
		}
		rows = append(rows, [3]string{short(spn), how, flag})
	}
	slices.SortFunc(rows, func(a, b [3]string) int {
		return cmp.Or(cmp.Compare(b[2], a[2]), cmp.Compare(a[0], b[0]))
	})
	return rows
}

// access shows what an account is a member of, directly or not.
func (r *Root) access(cluster string, e kanidm.Entry) {
	var rows [][3]string
	r.run(cluster, "Load", false, func(ctx context.Context, c *kanidm.Client) error {
		groups, err := c.Groups(ctx)
		if err == nil {
			rows = accessRows(e, groups)
		}
		return err
	}, func() {
		t := &ui.Table{
			Columns: []ui.Column{{Title: "Group", Width: 280}, {Title: "How", Width: 300}, {Title: "Privileged", Width: 90}},
			Len:     func() int { return len(rows) },
			Cell:    func(row, col int) string { return rows[row][col] },
		}
		t.Placeholder = "In no group"
		d := &ui.Dialog{Title: "Access of " + e.Get("name"), Body: tableView{t}, BodySize: ui.Size{W: 720, H: 420}}
		d.Right = []ui.DialogButton{{Label: "Close", Default: true, Cancel: true}}
		d.Open(r.app)
	})
}

// expiryWindow is how long before its end an account is listed on the overview.
const expiryWindow = 30 * 24 * time.Hour

type expiring struct {
	name string
	at   time.Time
}

// expiringAccounts picks the accounts that have expired or are about to: the
// ones still to go first, soonest first, then the expired, latest first.
func expiringAccounts(accounts []kanidm.Entry, now time.Time) []expiring {
	var out []expiring
	for _, e := range accounts {
		at, err := time.Parse(time.RFC3339, e.Get("account_expire"))
		if err == nil && at.Sub(now) < expiryWindow {
			out = append(out, expiring{e.Get("name"), at})
		}
	}
	slices.SortFunc(out, func(a, b expiring) int {
		past, other := !a.at.After(now), !b.at.After(now)
		switch {
		case past && other:
			return b.at.Compare(a.at)
		case past:
			return 1
		case other:
			return -1
		}
		return a.at.Compare(b.at)
	})
	return out
}
