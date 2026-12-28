package app

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/DemiCloud/kanidm-admin/internal/kanidm"
)

// Saves replace values, so each one first reads what it is about to replace and
// writes nothing if that is no longer what its form was loaded with.

var errStale = errors.New("it has been changed since you opened it; nothing was saved")

// check is what one save replaces.
type check struct {
	cluster, object string
	loaded          kanidm.Attrs // every attribute written or sent again, as loaded
	want            kanidm.Attrs // what is written
	read            func(context.Context, *kanidm.Client) (kanidm.Attrs, error)
	stale           func(names []string) // on the UI goroutine; nil: nothing to reset
}

// ownSaves remembers what this app's saves replaced: a view that has not yet
// reloaded after one of them is not a conflict.
type ownSaves struct {
	saving sync.Mutex // held from a save's check to its read back

	mu sync.Mutex // guards m; never held over the network
	m  map[[3]string]ownSave
}

type ownSave struct {
	before [][]string
	after  []string
	at     time.Time
}

// ownSaveAge is far longer than a view takes to reload, and short enough that
// another admin putting our value back is still noticed.
const ownSaveAge = time.Minute

// replaced reports whether now is what this app's saves made of loaded.
func (o *ownSaves) replaced(k [3]string, loaded, now []string) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	s, ok := o.m[k]
	return ok && time.Since(s.at) < ownSaveAge && sameAttr(k[2], s.after, now) &&
		slices.ContainsFunc(s.before, func(v []string) bool { return sameAttr(k[2], v, loaded) })
}

func (o *ownSaves) add(k [3]string, loaded, now []string) {
	o.mu.Lock()
	older := o.m[k].after
	o.mu.Unlock()
	// Only saves add, and they are one at a time.
	stillOlder := o.replaced(k, loaded, older)

	o.mu.Lock()
	defer o.mu.Unlock()
	if o.m == nil {
		o.m = map[[3]string]ownSave{}
	}
	s, ok := o.m[k]
	switch {
	case ok && stillOlder: // loaded is older still
		s.before = append(s.before, s.after)
	case ok && sameAttr(k[2], s.after, loaded): // reloaded since
		s.before = append(s.before, loaded)
	default:
		s.before = [][]string{loaded}
	}
	s.after, s.at = now, time.Now()
	o.m[k] = s
}

func (o *ownSaves) forget(cluster string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	for k := range o.m {
		if k[0] == cluster {
			delete(o.m, k)
		}
	}
}

// sameAttr compares the values of an attribute as sets, and dates as instants.
func sameAttr(name string, a, b []string) bool {
	if (name == "account_valid_from" || name == "account_expire") && len(a) == 1 && len(b) == 1 {
		return sameTime(a[0], b[0])
	}
	return sameValues(a, b)
}

// guard is write, refused if anything it replaces has changed.
func (r *Root) guard(k check, write call) call {
	return func(ctx context.Context, c *kanidm.Client) error {
		r.own.saving.Lock()
		defer r.own.saving.Unlock()
		key := func(n string) [3]string { return [3]string{k.cluster, k.object, n} }
		now, err := k.read(ctx, c)
		if err != nil {
			return err
		}
		var stale []string
		for n, was := range k.loaded {
			if !sameAttr(n, was, now[n]) && !r.own.replaced(key(n), was, now[n]) {
				stale = append(stale, n)
			}
		}
		if len(stale) > 0 {
			if k.stale != nil {
				r.app.Post(func() { k.stale(stale) })
			}
			return errStale
		}
		err = write(ctx, c)
		if after, readErr := k.read(ctx, c); readErr == nil {
			for n, was := range k.loaded {
				// After a failure only what did arrive counts, for a retry.
				if !sameAttr(n, was, after[n]) && (err == nil || sameAttr(n, k.want[n], after[n])) {
					r.own.add(key(n), was, after[n])
				}
			}
		}
		return err
	}
}

// attrValues is a field as the values it writes.
func attrValues(v string) []string {
	if v == "" {
		return []string{}
	}
	return []string{v}
}

// only is the named attributes of an entry.
func only(e kanidm.Entry, names []string) kanidm.Attrs {
	out := kanidm.Attrs{}
	for _, n := range names {
		out[n] = e.Attrs[n]
	}
	return out
}

// entryCheck is the check of a save to a person, service account, group or
// OAuth2 client. names are what is written or sent again.
func entryCheck(cluster, kind string, e kanidm.Entry, names []string, want kanidm.Attrs) check {
	uuid, loaded := e.Get("uuid"), only(e, names)
	return check{cluster: cluster, object: uuid, loaded: loaded, want: want,
		read: func(ctx context.Context, c *kanidm.Client) (kanidm.Attrs, error) {
			now, _, err := attrsOf(ctx, c, kind, uuid, names)
			// The pages show a manager by name where the server gives a uuid.
			if was, ok := loaded[managedBy]; ok && err == nil && !sameValues(was, now[managedBy]) {
				named := kanidm.Entry{Attrs: kanidm.Attrs{managedBy: slices.Clone(now[managedBy])}}
				resolveManagers(ctx, []kanidm.Entry{named}, c.Persons, c.ServiceAccounts, c.Groups)
				now[managedBy] = named.Attrs[managedBy]
			}
			return now, err
		}}
}

// listCheck is the check of a save to an entry that is read in a list.
func listCheck(cluster string, e kanidm.Entry, names []string, want kanidm.Attrs,
	list func(*kanidm.Client, context.Context) ([]kanidm.Entry, error)) check {
	uuid := e.Get("uuid")
	return check{cluster: cluster, object: uuid, loaded: only(e, names), want: want,
		read: func(ctx context.Context, c *kanidm.Client) (kanidm.Attrs, error) {
			all, err := list(c, ctx)
			i := slices.IndexFunc(all, func(e kanidm.Entry) bool { return e.Get("uuid") == uuid })
			if err != nil || i < 0 {
				return nil, err
			}
			return only(all[i], names), nil
		}}
}

// revert puts the fields of changed attributes back to what was loaded, so that
// they follow the reload.
func revert(names []string, e kanidm.Entry, fields map[string]*input) {
	for _, n := range names {
		if in := fields[n]; in != nil {
			in.set(e.Get(n))
		}
	}
}
