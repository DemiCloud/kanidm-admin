package app

import (
	"context"
	"errors"
	"testing"

	"github.com/DemiCloud/DemiBase/webauthn"
	"github.com/DemiCloud/DemiGlass/ui"
)

// TestSignInPhone: the code is shown, then the phone's progress, and the dialog
// goes when the sign-in ends. It does not need a local passkey provider.
func TestSignInPhone(t *testing.T) {
	step := make(chan struct{})
	var s *ui.Sim
	var wait func(string, func() bool)
	s, wait = passkeySignIn(t, nil, withPhone(func(ctx context.Context, _ string, _ []byte, p webauthn.Prompts) ([]byte, error) {
		p.Hybrid.QR("FIDO:/0123456789")
		<-step
		p.Hybrid.Status(webauthn.HybridConnected)
		<-step
		return nil, errors.New("phone said no")
	}))
	wait("code", func() bool { return s.Has("Scan with your phone's camera.") })
	step <- struct{}{}
	wait("progress", func() bool { return s.Has("Confirm on your phone.") })
	step <- struct{}{}
	wait("message", func() bool { return s.Has("phone said no") && !s.Has("Confirm on your phone.") })
}

// TestSignInPhoneCancel: Cancel on the code ends the sign-in and leaves the
// sign-in dialog as it was.
func TestSignInPhoneCancel(t *testing.T) {
	ended := make(chan struct{})
	s, wait := passkeySignIn(t, nil, withPhone(func(ctx context.Context, _ string, _ []byte, p webauthn.Prompts) ([]byte, error) {
		p.Hybrid.QR("FIDO:/0123456789")
		<-ctx.Done()
		close(ended)
		return nil, ctx.Err()
	}))
	wait("code", func() bool { return s.Has("Scan with your phone's camera.") })
	s.Key(ui.KeyEscape) // the sign-in dialog underneath has a Cancel too
	wait("cancelled context", closed(ended))
	wait("sign-in dialog", func() bool {
		return !s.Has("Scan with your phone's camera.") && !s.Has("Signing in...") && !s.Has("context canceled") && s.Has("Sign in with phone")
	})
}

func withPhone(assert asserter) func(*Root) {
	return func(r *Root) {
		r.phone = assert
		r.phoneReady = func(context.Context) error { return nil }
	}
}
