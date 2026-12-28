package app

import (
	"context"
	"net/http"
	"testing"

	"github.com/DemiCloud/kanidm-admin/internal/kanidm"
)

// TestSignOutInvalidatesPending: an answer that arrives after a sign out shows
// no secret and records no undo, but a write is still reported.
func TestSignOutInvalidatesPending(t *testing.T) {
	remove := func(ctx context.Context, c *kanidm.Client) error {
		return c.Delete(ctx, kanidm.Person, "alice")
	}
	var shown bool
	tests := []struct {
		name   string
		status int
		start  func(r *Root)
		report string
	}{
		{"secret", http.StatusOK, func(r *Root) {
			r.mint("test", "Password of alice", true, remove, func() { shown = true })
		}, "Password of alice: done on test"},
		{"undo", http.StatusOK, func(r *Root) {
			r.record("test", "Delete alice", func(ctx context.Context, c *kanidm.Client) (call, error) {
				return remove, remove(ctx, c)
			}, nil)
		}, "Delete alice: done on test"},
		{"failed write", http.StatusBadRequest, func(r *Root) {
			r.run("test", "Delete alice", true, remove, nil)
		}, "Delete alice failed on test"},
		{"expired session", http.StatusUnauthorized, func(r *Root) {
			r.run("test", "Delete alice", true, remove, nil)
		}, "Delete alice failed on test"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			shown = false
			asked, release := make(chan struct{}), make(chan struct{})
			root, s := logRoot(t, "", func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodDelete || r.URL.Path != "/v1/person/alice" {
					logServer(w, r)
					return
				}
				close(asked)
				<-release
				w.WriteHeader(tt.status)
			})
			tt.start(root)
			<-asked
			root.signOut()
			close(release)
			waitFor(t, s, func() bool { return s.Has(tt.report) })
			if shown {
				t.Error("secret shown after sign out")
			}
			if len(root.history) != 0 {
				t.Errorf("%d changes to undo after sign out", len(root.history))
			}
		})
	}
}
