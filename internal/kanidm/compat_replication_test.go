//go:build compat

package kanidm

import (
	"context"
	"os"
	"testing"
	"time"
)

// TestCompatReplication: a session from one node works on the other, and a
// write on either shows on both.
func TestCompatReplication(t *testing.T) {
	other := os.Getenv("KANIDM_COMPAT_URL_B")
	if other == "" {
		t.Skip("KANIDM_COMPAT_URL_B is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	a := compatClient(t, ctx, "idm_admin", "KANIDM_COMPAT_PASSWORD_FILE")
	// The same host and certificate authority on another port.
	b, err := New(Options{BaseURL: other, CAPath: os.Getenv("KANIDM_COMPAT_CA")})
	if err != nil {
		t.Fatal(err)
	}
	b = b.WithToken(a.Token())

	// eventually retries do until replication has caught up.
	eventually := func(what string, do func() bool) {
		t.Helper()
		for end := time.Now().Add(45 * time.Second); !do(); time.Sleep(500 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("not replicated: %s", what)
			}
		}
	}
	// person is replicauser's entry as c lists it, or nil.
	person := func(c *Client) *Entry {
		all, err := c.Persons(ctx)
		if err != nil {
			return nil
		}
		for _, e := range all {
			if e.Get("name") == "replicauser" {
				return &e
			}
		}
		return nil
	}

	eventually("session", func() bool { _, err := b.Self(ctx); return err == nil })
	if err := a.Create(ctx, Person, Attrs{"name": {"replicauser"}, "displayname": {"Replica"}}); err != nil {
		t.Fatal(err)
	}
	eventually("create", func() bool { return person(b) != nil })
	id := person(b).Get("uuid")
	if got := person(a).Get("uuid"); got != id {
		t.Fatalf("uuid differs: %s and %s", got, id)
	}
	if err := b.Patch(ctx, Person, id, Attrs{"displayname": {"Changed"}}); err != nil {
		t.Fatal(err)
	}
	eventually("change", func() bool { e := person(a); return e != nil && e.Get("displayname") == "Changed" })
	if err := a.Delete(ctx, Person, id); err != nil {
		t.Fatal(err)
	}
	eventually("delete", func() bool {
		_, err := b.Persons(ctx)
		return err == nil && person(b) == nil
	})
}
