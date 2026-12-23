package app

import (
	"context"
	"fmt"

	"github.com/DemiCloud/DemiBase/webauthn"
	"github.com/DemiCloud/DemiGlass/ui"
)

// keyPrompts asks for what a security key needs where the system has no
// prompt of its own (Linux); Windows never calls these. progress shows a line
// in the sign-in dialog.
func (r *Root) keyPrompts(progress func(string)) webauthn.Prompts {
	asked := false // only the sign-in goroutine calls PIN
	return webauthn.Prompts{
		PIN: func(ctx context.Context, retries int) (string, error) {
			wrong := asked
			asked = true
			return r.askPIN(ctx, wrong, retries)
		},
		Touch: func() {
			r.app.Post(func() { progress("Touch your security key.") })
		},
	}
}

// askPIN opens the PIN dialog and waits for it, off the UI goroutine. The
// dialog closes by itself when ctx ends.
func (r *Root) askPIN(ctx context.Context, wrong bool, retries int) (string, error) {
	type answer struct {
		pin string
		err error
	}
	done := make(chan answer, 1)
	var d *ui.Dialog // UI goroutine only
	r.app.Post(func() {
		if ctx.Err() != nil {
			return
		}
		pin := secretText("PIN")
		note := fmt.Sprintf("Attempts left: %d", retries)
		if wrong {
			note = "Wrong PIN. " + note
		}
		form := &formView{inputs: []*input{pin}, note: note}
		submit := func() {
			if pin.field.Text == "" { // not worth one of the attempts
				return
			}
			done <- answer{pin: pin.field.Text}
			d.Close()
		}
		pin.field.OnEnter = submit
		d = &ui.Dialog{Title: "Security key PIN", Body: form, BodySize: ui.Size{W: 360, H: formHeight(1) + noteHeight(note)}}
		d.Right = []ui.DialogButton{
			{Label: "Cancel", Cancel: true, Do: func() { done <- answer{err: webauthn.ErrCanceled} }},
			{Label: "OK", Default: true, Keep: true, Do: submit},
		}
		d.Open(r.app)
	})
	select {
	case a := <-done:
		return a.pin, a.err
	case <-ctx.Done():
		r.app.Post(func() {
			if d != nil {
				d.Close()
			}
		})
		return "", ctx.Err()
	}
}
