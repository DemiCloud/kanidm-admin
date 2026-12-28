package app

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/DemiCloud/DemiGlass/ui"
	"github.com/DemiCloud/kanidm-admin/internal/config"
	"github.com/DemiCloud/kanidm-admin/internal/kanidm"
)

// twoClusters is a headless app over a fake server, connected to nothing.
func twoClusters(t *testing.T) (*Root, *ui.Sim) {
	t.Helper()
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	t.Cleanup(srv.Close)
	fakeKeyring(t, nil)
	cfg := &config.Config{Dir: t.TempDir(), StateDir: t.TempDir(), Clusters: []config.Cluster{
		{Name: "home", URL: srv.URL},
		{Name: "work", URL: srv.URL, Environment: "production", Colour: "red"},
	}}
	root := New(func(cl config.Cluster) (*kanidm.Client, error) {
		return kanidm.New(kanidm.Options{BaseURL: cl.URL, Insecure: true})
	}, cfg)
	win := ui.Config{Root: root}
	root.Window(&win)
	s := ui.NewSim(win, 1000, 700)
	root.Start(s.App())
	s.Frame()
	return root, s
}

// signedInAs puts the root into a session without going through the dialogs.
func signedInAs(r *Root, cluster, who string, write bool) {
	cl, _ := r.cfg.Cluster(cluster)
	client, _ := r.connect(cl)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.epoch++
	r.active, r.client, r.st, r.who, r.write = cluster, client.WithToken("t"), ready, who, write
}

func TestStatusBar(t *testing.T) {
	tests := []struct {
		name, cluster, who    string
		write                 bool
		wantCluster, wantWho  string
		wantMode, wantCaption string
	}{
		{"disconnected", "", "", false, "Not connected", "", "", "Kanidm Admin"},
		{"read-only", "home", "alice@example.com", false, "home", "alice@example.com", "Read-only", "home - Kanidm Admin"},
		{"write with environment", "work", "bob@example.com", true, "work (production)", "bob@example.com", "Write mode", "work (production) - Kanidm Admin"},
		{"not signed in", "work", "", false, "work (production)", "Not signed in", "", "work (production) - Kanidm Admin"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r, s := twoClusters(t)
			if tt.cluster != "" {
				signedInAs(r, tt.cluster, tt.who, tt.write)
			}
			s.Frame()
			cluster, who, mode := r.barTexts(time.Now())
			if cluster != tt.wantCluster || who != tt.wantWho || mode != tt.wantMode {
				t.Errorf("bar = %q, %q, %q", cluster, who, mode)
			}
			wantFill := ui.RGBA{}
			if tt.cluster == "work" {
				wantFill = colourOf("red")
			}
			if fill := r.bar.Sections[0].Fill; fill != wantFill {
				t.Errorf("fill = %v, want %v", fill, wantFill)
			}
			for _, want := range []string{tt.wantCluster, tt.wantWho, tt.wantMode} {
				if want != "" && !s.Has(want) {
					t.Errorf("%q not on screen", want)
				}
			}
			if r.caption != tt.wantCaption {
				t.Errorf("title = %q, want %q", r.caption, tt.wantCaption)
			}
		})
	}
}

func TestAnswerAfterSwitch(t *testing.T) {
	toWork := func(r *Root) { signedInAs(r, "work", "bob", true) }
	tests := []struct {
		name    string
		changes bool
		err     error
		leave   func(*Root)
		want    string // on screen; "" for no message
	}{
		{"write done", true, nil, toWork, "Save: done on home"},
		{"write refused", true, &kanidm.Error{Status: http.StatusUnauthorized}, toWork, "Save failed on home"},
		{"write unconfirmed", true, kanidm.ErrUnknown, (*Root).Disconnect, "Save unconfirmed on home"},
		{"same name again", true, nil, func(r *Root) { signedInAs(r, "home", "alice", true) }, "Save: done on home"},
		{"read", false, errors.New("boom"), (*Root).Disconnect, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r, s := twoClusters(t)
			signedInAs(r, "home", "alice", true)
			release, sent := make(chan struct{}), make(chan struct{})
			followed := false
			r.run("home", "Save", tt.changes, func(context.Context, *kanidm.Client) error {
				close(sent)
				<-release
				return tt.err
			}, func() { followed = true })
			<-sent
			tt.leave(r)
			gen := r.gen
			close(release)
			for range 50 {
				time.Sleep(2 * time.Millisecond)
				s.Frame()
			}
			if followed || r.gen != gen {
				t.Errorf("views updated after the switch: done %v, gen %d to %d", followed, gen, r.gen)
			}
			if s.Has("Session expired") {
				t.Error("asked to sign in to the cluster now active")
			}
			if tt.want != "" && !s.Has(tt.want) {
				t.Errorf("%q not on screen:\n%s", tt.want, s.Dump())
			}
			if tt.want == "" && s.Has("Save failed on home") {
				t.Error("a read reported after the switch")
			}
		})
	}
}

func TestSecretAfterSwitch(t *testing.T) {
	tests := []struct {
		name  string
		err   error
		shown bool
	}{
		{"made", nil, true},
		{"refused", errors.New("boom"), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r, s := twoClusters(t)
			signedInAs(r, "work", "alice", true)
			release := make(chan struct{})
			r.mint("work", "Generate password", true, func(context.Context, *kanidm.Client) error {
				<-release
				return tt.err
			}, func() { r.reveal("Password of bob on "+r.clusterLabel("work"), "password", "s3cret", "") })
			signedInAs(r, "home", "alice", true)
			close(release)
			for range 50 {
				time.Sleep(2 * time.Millisecond)
				s.Frame()
			}
			if got := s.Has("Password of bob on work (production)"); got != tt.shown {
				t.Errorf("shown = %v, want %v:\n%s", got, tt.shown, s.Dump())
			}
		})
	}
}

func TestRecordAfterSwitch(t *testing.T) {
	r, s := twoClusters(t)
	signedInAs(r, "home", "alice", true)
	release := make(chan struct{})
	r.record("home", "Save", func(context.Context, *kanidm.Client) (call, error) {
		<-release
		return func(context.Context, *kanidm.Client) error { return nil }, nil
	}, nil)
	signedInAs(r, "work", "bob", true)
	close(release)
	for range 50 {
		time.Sleep(2 * time.Millisecond)
		s.Frame()
	}
	if len(r.history) != 1 || r.history[0].cluster != "home" {
		t.Errorf("history = %v", r.history)
	}
}

func TestOnlyLooks(t *testing.T) {
	old := config.Cluster{Name: "home", URL: "https://idm.example.com"}
	tests := []struct {
		name string
		edit func(*config.Cluster)
		want bool
	}{
		{"nothing", func(*config.Cluster) {}, false},
		{"environment", func(c *config.Cluster) { c.Environment = "test" }, true},
		{"colour", func(c *config.Cluster) { c.Colour = "red" }, true},
		{"colour and URL", func(c *config.Cluster) { c.Colour, c.URL = "red", "https://idm.example.org" }, false},
	}
	for _, tt := range tests {
		next := old
		tt.edit(&next)
		if got := onlyLooks(old, next); got != tt.want {
			t.Errorf("%s: %v, want %v", tt.name, got, tt.want)
		}
	}
}
