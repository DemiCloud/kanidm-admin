package app

import (
	"encoding/base64"
	"fmt"
	"testing"
	"time"

	"github.com/DemiCloud/DemiGlass/ui"
	"github.com/DemiCloud/kanidm-admin/internal/config"
	"github.com/DemiCloud/kanidm-admin/internal/kanidm"
)

func TestExpiring(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	token := func(expiry int64) string {
		claims := fmt.Sprintf(`{"expiry":%d,"purpose":"readonly"}`, expiry)
		return "h." + base64.RawURLEncoding.EncodeToString([]byte(claims)) + ".s"
	}
	client, err := kanidm.New(kanidm.Options{BaseURL: "https://idm.example.com"})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name  string
		token string
		want  bool
	}{
		{"signed out", "", false},
		{"API token", "opaque", false},
		{"no expiry", token(0), false},
		{"far off", token(now.Unix() + 61), false},
		{"a minute left", token(now.Unix() + 60), true},
		{"already ended", token(now.Unix()), false},
	} {
		r := &Root{client: client.WithToken(tc.token)}
		if got := r.expiring(now) != nil; got != tc.want {
			t.Errorf("%s: warned %v, want %v", tc.name, got, tc.want)
		}
		if r.expiring(now) != nil {
			t.Errorf("%s: warned twice", tc.name)
		}
	}
}

// TestWarnExpiry: with no system notifications the warning is a toast.
func TestWarnExpiry(t *testing.T) {
	root := New(nil, &config.Config{Dir: t.TempDir(), StateDir: t.TempDir()})
	win := ui.Config{Root: root}
	root.Window(&win)
	s := ui.NewSim(win, 1000, 700)
	root.Start(s.App())
	root.warnExpiry(nil)
	s.Frame()
	for _, want := range []string{"Session expiring: Your KanIDM session expires in", "1 minute."} {
		if !s.Has(want) {
			t.Errorf("no toast line %q:\n%s", want, s.Dump())
		}
	}
}
