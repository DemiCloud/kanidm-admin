package app

import (
	"net/http"
	"strings"
	"testing"

	"github.com/DemiCloud/DemiGlass/ui"
)

// TestClusterURLChangeForgetsSession: nothing signed in with is kept for a URL
// a cluster no longer has, and none of it moves to the new one.
func TestClusterURLChangeForgetsSession(t *testing.T) {
	tests := []struct {
		name   string
		suffix string // on the stored URL; saving the form trims it
		kept   bool
	}{
		{"saved unchanged", "", true},
		{"URL changed", "/", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fakeKeyring(t, nil)
			root, s, wait := signedInSim(t, tt.suffix, func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("[]")) })
			old := root.cfg.Clusters[0].URL
			root.cfg.Cache = true
			root.openCache()
			if err := root.cache.Put(old, "saved"); err != nil {
				t.Fatal(err)
			}
			root.earlier = map[string][]string{old: {"earlier"}}
			root.editCluster("test")
			s.Frame()
			if err := s.Invoke(ui.RoleButton, "Save"); err != nil {
				t.Fatal(err)
			}
			wait("the dialog to close", func() bool { _, ok := s.FindNode(ui.RoleButton, "Save"); return !ok })
			if got := root.cache.Get(old) != ""; got != tt.kept {
				t.Errorf("saved sign-in kept: %v", got)
			}
			if got := len(root.earlier[old]) != 0; got != tt.kept {
				t.Errorf("earlier sessions kept: %v", got)
			}
			if now := strings.TrimRight(old, "/"); now != old && root.cache.Get(now) != "" {
				t.Error("the saved sign-in moved to the new URL")
			}
		})
	}
}
