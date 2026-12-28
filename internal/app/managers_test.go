package app

import (
	"testing"

	"github.com/DemiCloud/kanidm-admin/internal/config"
)

// The "Managed by" names of one connection are never offered under another,
// even by a load that finishes late.
func TestManagersEndWithConnection(t *testing.T) {
	tests := []struct {
		name  string
		leave func(r *Root)
	}{
		{"switch", func(r *Root) { r.Connect(config.Cluster{Name: "other", URL: r.cfg.Clusters[0].URL}) }},
		{"reconnect", func(r *Root) { r.Connect(r.cfg.Clusters[0]) }},
		{"disconnect", func(r *Root) { r.Disconnect() }},
		{"sign out", func(r *Root) { r.signOut() }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root, s := logRoot(t, "", logServer)
			_, old := root.signedIn()
			root.offerManagers(old, []string{"alice@idm.example.com"})
			waitFor(t, s, func() bool { return len(root.managers) == 1 })
			tt.leave(root)
			if len(root.managers) != 0 {
				t.Errorf("kept %q", root.managers)
			}
			root.offerManagers(old, []string{"bob@idm.example.com"}) // a late answer
			s.Frame()
			if len(root.managers) != 0 {
				t.Errorf("a late load offered %q", root.managers)
			}
		})
	}
}
