package app

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/DemiCloud/DemiBase/webauthn"
	"github.com/DemiCloud/DemiGlass/ui"
	"github.com/DemiCloud/kanidm-admin/internal/config"
	"github.com/DemiCloud/kanidm-admin/internal/kanidm"
)

// TestSignInCancel: closing the dialog ends the passkey prompt.
func TestSignInCancel(t *testing.T) {
	prompted, ended := make(chan struct{}), make(chan struct{})
	s, wait := passkeySignIn(t, func(ctx context.Context, _ string, _ []byte, _ webauthn.Prompts) ([]byte, error) {
		close(prompted)
		<-ctx.Done()
		close(ended)
		return nil, ctx.Err()
	})
	wait("passkey prompt", closed(prompted))
	if err := s.ClickText("Cancel"); err != nil {
		t.Fatal(err)
	}
	wait("cancelled context", closed(ended))
}

// TestSignInPIN: a key's PIN is asked for, again after a wrong one, and
// cancelling that dialog ends the sign-in with a message.
func TestSignInPIN(t *testing.T) {
	got := make(chan string, 1)
	s, wait := passkeySignIn(t, func(ctx context.Context, _ string, _ []byte, p webauthn.Prompts) ([]byte, error) {
		pin, err := p.PIN(ctx, 8)
		if err != nil {
			return nil, err
		}
		got <- pin
		_, err = p.PIN(ctx, 7)
		return nil, err
	})
	wait("PIN dialog", func() bool { return s.Has("Attempts left: 8") })
	s.Type("1234")
	if err := s.ClickText("OK"); err != nil {
		t.Fatal(err)
	}
	wait("second PIN dialog", func() bool { return s.Has("Wrong PIN. Attempts left: 7") })
	if pin := <-got; pin != "1234" {
		t.Fatalf("PIN = %q", pin)
	}
	if err := s.ClickText("Cancel"); err != nil {
		t.Fatal(err)
	}
	wait("message", func() bool { return s.Has("canceled by the user") })
}

func closed(c chan struct{}) func() bool {
	return func() bool {
		select {
		case <-c:
			return true
		default:
			return false
		}
	}
}

// passkeySignIn starts the app against a passkey-only account and chooses
// passkey sign-in, which assert then answers.
func passkeySignIn(t *testing.T, assert asserter, setup ...func(*Root)) (*ui.Sim, func(string, func() bool)) {
	t.Helper()
	fakeKeyring(t, nil)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		switch body := string(b); {
		case r.URL.Path == "/status":
			w.Write([]byte("true"))
		case strings.Contains(body, `"init`):
			w.Write([]byte(`{"state":{"choose":["passkey"]}}`))
		case strings.Contains(body, `"begin"`):
			w.Write([]byte(`{"state":{"continue":[{"passkey":{}}]}}`))
		default:
			w.Write([]byte("[]"))
		}
	}))
	t.Cleanup(srv.Close)
	cl := config.Cluster{Name: "test", URL: srv.URL}
	cfg := &config.Config{Dir: t.TempDir(), StateDir: t.TempDir(), User: "alice", Clusters: []config.Cluster{cl}}
	root := New(func(cl config.Cluster) (*kanidm.Client, error) {
		return kanidm.New(kanidm.Options{BaseURL: cl.URL, Insecure: true})
	}, cfg)
	root.assert = assert
	root.phoneReady = func(context.Context) error { return errors.ErrUnsupported }
	for _, f := range setup {
		f(root)
	}
	win := ui.Config{Root: root}
	root.Window(&win)
	s := ui.NewSim(win, 1000, 700)
	root.Start(s.App())
	wait := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); !ok(); s.Frame() {
			if time.Now().After(end) {
				t.Fatalf("no %s:\n%s", what, s.Dump())
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	button := "Sign in with passkey"
	if assert == nil {
		button = "Sign in with phone"
	}
	wait("sign-in prompt", func() bool { return s.Has(button) })
	if err := s.ClickText(button); err != nil {
		t.Fatal(err)
	}
	return s, wait
}
