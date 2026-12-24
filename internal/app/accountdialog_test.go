package app

import (
	"net/http"
	"testing"

	"github.com/DemiCloud/DemiGlass/ui"
	"github.com/DemiCloud/kanidm-admin/internal/kanidm"
)

// A person has the most tabs, and every title must be readable.
func TestPersonTabsFit(t *testing.T) {
	root, s, _ := signedInSim(t, "", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("[]")) })
	root.newAccountDialog("test", kanidm.Entry{Attrs: kanidm.Attrs{
		kindAttr: {kanidm.Person}, "name": {"alice"}, "uuid": {"u1"}, "gidnumber": {"1000"},
	}}, nil)
	s.Frame()
	var total int32
	for _, name := range []string{"Details", "Groups", "Credentials", "SSH keys", certificatesTitle, radiusTitle, posixTitle, "All attributes"} {
		n, ok := s.FindNode(ui.RoleTab, name)
		if !ok {
			t.Fatalf("no tab %q:\n%s", name, s.Dump())
		}
		total += n.R.W
	}
	// Shrunk tabs share the whole width, so they add up to it.
	if total > personWidth-20 {
		t.Errorf("tabs take %d of %d: the titles are cut short", total, personWidth)
	}
}
