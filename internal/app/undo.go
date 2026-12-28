package app

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/DemiCloud/kanidm-admin/internal/kanidm"
)

// The undo history lives in memory and ends with the app. Passwords, secrets,
// tokens, images and POSIX settings cannot be restored, so changes to them are not in
// it.

const historyLimit = 50

var (
	errChangedSince = errors.New("it has been changed since; nothing was undone")
	errClientGone   = errors.New("the client is gone")
	errNoUndo       = errors.New("saved, but it cannot be undone")
)

// hopeless reports whether an undo that failed with err can never succeed.
func hopeless(err error) bool {
	return errors.Is(err, errChangedSince) || errors.Is(err, errClientGone) || notFound(err)
}

func notFound(err error) bool {
	var e *kanidm.Error
	return errors.As(err, &e) && e.Status == http.StatusNotFound && strings.Contains(e.Body, "nomatchingentries")
}

// change is one write that can be reversed.
type change struct {
	cluster, what string
	back          call
	at            time.Time
	pending       bool // being undone; UI goroutine only

	mu     sync.Mutex // one undo at a time
	undone bool
}

// once is the undo of ch, which does nothing if it has already succeeded. It
// drops ch from the history when it has, or never can.
func (r *Root) once(ch *change) call {
	return func(ctx context.Context, c *kanidm.Client) error {
		ch.mu.Lock()
		defer ch.mu.Unlock()
		var err error
		if !ch.undone {
			err = ch.back(ctx, c)
			ch.undone = err == nil
		}
		over := err == nil || hopeless(err)
		r.app.Post(func() {
			ch.pending = false
			if over {
				r.history = slices.DeleteFunc(r.history, func(o *change) bool { return o == ch })
			}
		})
		return err
	}
}

// reversible makes a write and returns how to reverse it. It returns neither
// when nothing changed, and errNoUndo when the write was made but it cannot
// tell how to reverse it.
type reversible func(ctx context.Context, c *kanidm.Client) (back call, err error)

// record runs a change like run, and adds it to the undo history.
func (r *Root) record(cluster, what string, do reversible, done func()) {
	var back call
	lost := false
	at, _ := r.cfg.Cluster(cluster)
	key := r.keyOf(cluster)
	outs := r.outs[key]
	r.run(cluster, what, true, func(ctx context.Context, c *kanidm.Client) (err error) {
		back, err = do(ctx, c)
		if errors.Is(err, errNoUndo) {
			lost, err = true, nil
		}
		if err == nil && back != nil {
			// Not left to done, which is skipped after a switch of cluster.
			made := &change{cluster: cluster, what: what, back: back, at: time.Now()}
			r.app.Post(func() {
				// The cluster may have been edited or removed while this ran.
				if now, _ := r.cfg.Cluster(cluster); now.URL == at.URL && r.outs[key] == outs {
					r.history = append(r.history, made)
					r.history = r.history[max(0, len(r.history)-historyLimit):]
				}
			})
		}
		return err
	}, func() {
		if lost {
			r.app.Toast(what + ": saved, but cannot be undone")
		}
		if done != nil {
			done()
		}
	})
}

// forgetHistory drops what could be undone on a cluster, whose name may from
// now on stand for another server.
func (r *Root) forgetHistory(cluster string) {
	r.own.forget(cluster)
	r.history = slices.DeleteFunc(r.history, func(c *change) bool { return c.cluster == cluster })
}

// lastChange is the newest change made on the active cluster.
func (r *Root) lastChange() (*change, bool) {
	active, client := r.signedIn()
	if client == nil {
		return nil, false
	}
	for _, ch := range slices.Backward(r.history) {
		if ch.cluster == active {
			return ch, true
		}
	}
	return nil, false
}

// undo reverses the newest change after a confirmation.
func (r *Root) undo() {
	ch, ok := r.lastChange()
	switch {
	case !ok:
		return
	case ch.pending:
		r.app.Toast("Undo already in progress")
		return
	}
	r.app.Confirm("Undo", "Undo \""+ch.what+"\" on "+ch.cluster+"?", "Undo", func() {
		if ch.pending || !slices.Contains(r.history, ch) {
			return
		}
		// run sends nothing otherwise.
		active, client := r.signedIn()
		ch.pending = client != nil && active == ch.cluster
		r.run(ch.cluster, "Undo "+ch.what, true, r.once(ch), nil)
	})
}

// attrsOf reads the named attributes of an entry, and the id its routes take
// now. OAuth2 clients are read whole, by uuid, and addressed by name.
func attrsOf(ctx context.Context, c *kanidm.Client, kind, id string, names []string) (kanidm.Attrs, string, error) {
	out := kanidm.Attrs{}
	if kind == kanidm.OAuth2 {
		e, err := clientEntry(ctx, c, id)
		if err != nil {
			return nil, "", err
		}
		if e.Get("name") == "" {
			return nil, "", errClientGone
		}
		for _, n := range names {
			out[n] = e.Attrs[n]
		}
		return out, e.Get("name"), nil
	}
	for _, n := range names {
		v, err := c.Attr(ctx, kind, id, n)
		if err != nil {
			return nil, "", err
		}
		out[n] = v
	}
	return out, id, nil
}

// sameValues ignores order: the server keeps sets.
func sameValues(a, b []string) bool {
	a, b = slices.Clone(a), slices.Clone(b)
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(a, b)
}

// without is the values of a that are not in b.
func without(a, b []string) []string {
	return slices.DeleteFunc(slices.Clone(a), func(v string) bool { return slices.Contains(b, v) })
}

// attrsChange makes a write to the named attributes reversible. id is the
// uuid or, for a group, also the name.
func attrsChange(kind, id string, names []string, write call) reversible {
	var before kanidm.Attrs // as before the first attempt
	return func(ctx context.Context, c *kanidm.Client) (call, error) {
		if before == nil {
			before, _, _ = attrsOf(ctx, c, kind, id, names)
		}
		if err := write(ctx, c); err != nil {
			return nil, err
		}
		after, _, err := attrsOf(ctx, c, kind, id, names)
		if err != nil || before == nil {
			return nil, errNoUndo
		}
		var changed []string
		for _, n := range names {
			if !sameValues(before[n], after[n]) {
				changed = append(changed, n)
			}
		}
		if len(changed) == 0 {
			return nil, nil
		}
		return restore(kind, id, changed, before, after), nil
	}
}

// restore puts the changed attributes back, unless they hold neither what the
// change left nor what it replaced. Member and redirect lists get single values
// added and removed. A rename goes last.
func restore(kind, id string, changed []string, before, after kanidm.Attrs) call {
	slices.SortStableFunc(changed, func(a, b string) int {
		switch {
		case a == "name":
			return 1
		case b == "name":
			return -1
		}
		return 0
	})
	list := func(n string) bool { return n == "member" || n == "oauth2_rs_origin" }
	return func(ctx context.Context, c *kanidm.Client) error {
		now, ref, err := attrsOf(ctx, c, kind, id, changed)
		if err != nil {
			return err
		}
		for _, n := range changed {
			// An earlier attempt may have got part or all of the way.
			kept := without(after[n], without(after[n], before[n]))
			if !sameAttr(n, now[n], after[n]) && !sameAttr(n, now[n], before[n]) &&
				!(list(n) && sameAttr(n, now[n], kept)) {
				return errChangedSince
			}
		}
		for i, n := range changed {
			var err error
			switch {
			case sameAttr(n, now[n], before[n]):
			case list(n):
				if added := without(now[n], before[n]); len(added) > 0 {
					err = c.RemoveAttr(ctx, kind, ref, n, added...)
				}
				if removed := without(before[n], now[n]); err == nil && len(removed) > 0 {
					err = c.AddAttr(ctx, kind, ref, n, removed...)
				}
			case kind == kanidm.OAuth2:
				err = c.Patch(ctx, kind, ref, kanidm.Attrs{n: append([]string{}, before[n]...)})
			default:
				err = c.SetAttr(ctx, kind, ref, n, before[n]...)
			}
			if err != nil {
				return partly(changed[:i], changed[i:], err)
			}
		}
		return nil
	}
}

// valueChange makes a write to one labelled value (an SSH key, a scope map)
// reversible. get returns "" when there is none, and put("") removes it. half,
// if not nil, tells what a put that failed part way can have left.
func valueChange(get func(context.Context, *kanidm.Client) (string, error),
	put func(context.Context, *kanidm.Client, string) error, half func(now, old string) bool, write call) reversible {
	var before *string
	return func(ctx context.Context, c *kanidm.Client) (call, error) {
		if before == nil {
			if v, err := get(ctx, c); err == nil {
				before = &v
			}
		}
		if err := write(ctx, c); err != nil {
			return nil, err
		}
		after, err := get(ctx, c)
		switch {
		case err != nil || before == nil:
			return nil, errNoUndo
		case after == *before:
			return nil, nil
		}
		old, tried := *before, false
		return func(ctx context.Context, c *kanidm.Client) error {
			now, err := get(ctx, c)
			switch {
			case err != nil:
				return err
			case now == old:
				return nil
			case now != after && !(tried && half != nil && half(now, old)):
				return errChangedSince
			}
			tried = true
			return put(ctx, c, old)
		}, nil
	}
}

func sshKeyChange(kind, id, tag string, write call) reversible {
	return valueChange(func(ctx context.Context, c *kanidm.Client) (string, error) {
		keys, err := c.Attr(ctx, kind, id, "ssh_publickey")
		for _, k := range keys {
			if t, key, _ := strings.Cut(k, ": "); t == tag {
				return key, nil
			}
		}
		return "", err
	}, func(ctx context.Context, c *kanidm.Client, key string) error {
		if key == "" {
			return c.DeleteSSHKey(ctx, kind, id, tag)
		}
		return c.AddSSHKey(ctx, kind, id, tag, key)
	}, nil, write)
}

// groupValueChange is a valueChange of what a client holds for a group. The
// group is kept by uuid: a new one of the same name is another group.
func groupValueChange(group string, get func(context.Context, *kanidm.Client, string) (string, error),
	put func(context.Context, *kanidm.Client, string, string) error, half func(now, old string) bool, write call) reversible {
	current, uuid := group, "" // current is what the group is called
	do := valueChange(func(ctx context.Context, c *kanidm.Client) (string, error) {
		return get(ctx, c, current)
	}, func(ctx context.Context, c *kanidm.Client, v string) error {
		return put(ctx, c, current, v)
	}, half, write)
	return func(ctx context.Context, c *kanidm.Client) (call, error) {
		if uuid == "" {
			if got, err := c.Attr(ctx, kanidm.Group, group, "uuid"); err == nil && len(got) == 1 {
				uuid = got[0]
			}
		}
		back, err := do(ctx, c)
		switch {
		case err != nil || back == nil:
			return nil, err
		case uuid == "":
			return nil, errNoUndo
		}
		return func(ctx context.Context, c *kanidm.Client) error {
			name, err := c.Attr(ctx, kanidm.Group, uuid, "name")
			switch {
			case err != nil:
				return err
			case len(name) != 1:
				return errChangedSince
			}
			if short, _, _ := strings.Cut(group, "@"); short != name[0] {
				current = name[0]
			}
			return back(ctx, c)
		}, nil
	}
}

// scopeMapChange is for the map of one group, named with or without domain.
// The client is read by uuid, and undo writes to the name it has by then.
func scopeMapChange(uuid, group string, sup bool, write call) reversible {
	a := "oauth2_rs_scope_map"
	if sup {
		a = "oauth2_rs_sup_scope_map"
	}
	return groupValueChange(group, func(ctx context.Context, c *kanidm.Client, group string) (string, error) {
		e, err := clientEntry(ctx, c, uuid)
		for _, v := range e.Attrs[a] {
			g, scopes := parseScopeMap(v)
			if short, _, _ := strings.Cut(g, "@"); g == group || short == group {
				scopes := strings.Split(strings.ReplaceAll(scopes, " ", ""), ",")
				slices.Sort(scopes)
				return strings.Join(scopes, " "), nil
			}
		}
		return "", err
	}, func(ctx context.Context, c *kanidm.Client, group, scopes string) error {
		_, name, err := attrsOf(ctx, c, kanidm.OAuth2, uuid, nil) // it may have been renamed
		if err != nil {
			return err
		}
		if scopes == "" {
			return c.DeleteScopeMap(ctx, name, group, sup)
		}
		return c.SetScopeMap(ctx, name, group, sup, strings.Fields(scopes))
	}, nil, write)
}

// entryRef is an entry this app created or deleted.
type entryRef struct{ kind, uuid string }

// read returns the entry without what the server changes on its own, or nil
// when there is none.
func (ref entryRef) read(ctx context.Context, c *kanidm.Client) (kanidm.Attrs, error) {
	var e kanidm.Entry
	var err error
	if ref.kind == kanidm.OAuth2 {
		e, err = clientEntry(ctx, c, ref.uuid)
	} else {
		e, err = c.Entry(ctx, ref.kind, ref.uuid)
	}
	if notFound(err) {
		return nil, nil
	}
	if err != nil || len(e.Attrs["uuid"]) == 0 {
		return nil, err
	}
	// memberof follows the nesting of other groups; directmemberof is kept.
	for _, n := range []string{"memberof", "created_at_cid", "last_modified_cid", "key_internal_data"} {
		delete(e.Attrs, n)
	}
	return e.Attrs, nil
}

// creation makes adding an entry reversible: undo deletes it, unless it is no
// longer as created. Later changes made here are undone first, newest first.
func creation(kind, name string, write call) reversible {
	return func(ctx context.Context, c *kanidm.Client) (call, error) {
		if err := write(ctx, c); err != nil {
			return nil, err
		}
		ref := entryRef{kind: kind}
		if kind == kanidm.OAuth2 {
			all, err := c.OAuth2Clients(ctx)
			i := slices.IndexFunc(all, func(e kanidm.Entry) bool { return e.Get("name") == name })
			if err != nil || i < 0 {
				return nil, errNoUndo
			}
			ref.uuid = all[i].Get("uuid")
		} else {
			uuid, err := c.Attr(ctx, kind, name, "uuid")
			if err != nil || len(uuid) != 1 {
				return nil, errNoUndo
			}
			ref.uuid = uuid[0]
		}
		made, err := ref.read(ctx, c)
		if err != nil || made == nil {
			return nil, errNoUndo
		}
		return func(ctx context.Context, c *kanidm.Client) error {
			now, err := ref.read(ctx, c)
			switch {
			case err != nil:
				return err
			case now == nil:
				return nil // already deleted
			case !maps.EqualFunc(made, now, sameValues):
				return errChangedSince
			}
			id := ref.uuid
			if kind == kanidm.OAuth2 {
				id = kanidm.Entry{Attrs: now}.Get("name") // this API addresses clients by name
			}
			return c.Delete(ctx, kind, id)
		}, nil
	}
}

// deletion makes a delete reversible: undo restores it from the recycle bin.
// The server refuses to revive what is not there, so nothing is checked first.
func deletion(kind, uuid string, write call) reversible {
	return func(ctx context.Context, c *kanidm.Client) (call, error) {
		if err := write(ctx, c); err != nil {
			return nil, err
		}
		return func(ctx context.Context, c *kanidm.Client) error {
			err := c.Revive(ctx, uuid)
			if err != nil {
				// An earlier attempt may have restored it.
				if now, e := (entryRef{kind, uuid}).read(ctx, c); e == nil && now != nil {
					return nil
				}
			}
			return err
		}, nil
	}
}
