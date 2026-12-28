package app

import (
	"context"

	"github.com/DemiCloud/DemiBase/webauthn"
	"github.com/DemiCloud/DemiGlass/ui"
)

// phoneView is the code a phone scans to sign in with its passkey, then the
// progress of that sign-in.
type phoneView struct {
	note string
	qr   *ui.QR // nil once the phone has scanned it
	app  *ui.App
	d    *ui.Dialog
}

func (v *phoneView) Draw(c *ui.Canvas, r ui.Rect) {
	th := c.Theme()
	y := r.Y
	for _, line := range c.Wrap(v.note, r.W, 14) {
		c.Text(line, r.X, y, 14, false, th.Text)
		y += lineHeight(c)
	}
	y += c.Rows(10, 0)
	var h int32
	if v.qr != nil && v.qr.Err() == nil {
		h = v.qr.Size(c).H
	}
	// A code's height differs between a window and a terminal, so the dialog
	// is sized to it here.
	if want := (y+h-r.Y)*1000/c.Px(1000) + 1; want != v.d.BodySize.H {
		v.d.BodySize.H = want
		v.app.Invalidate()
	}
	if h > 0 && !v.qr.Draw(c, ui.Rect{X: r.X, Y: y, W: r.W, H: r.Y + r.H - y}) {
		c.Text(c.Ellipsize("Enlarge the window for a QR code.", r.W, 14, false), r.X, y, 14, false, th.Muted)
	}
}

func (*phoneView) Event(ui.Event) bool { return false }

// phonePrompts shows the code and progress of a sign-in with a phone. cancel
// ends the sign-in; close drops the dialog once it is over, and runs on the UI
// goroutine, as cancel does.
func (r *Root) phonePrompts(cancel context.CancelFunc) (h *webauthn.Hybrid, close func()) {
	var v *phoneView // UI goroutine only
	h = &webauthn.Hybrid{
		QR: func(uri string) {
			r.app.Post(func() {
				v = &phoneView{note: "Scan with your phone's camera.", qr: &ui.QR{Text: uri}, app: r.app}
				v.d = &ui.Dialog{Title: "Sign in with phone", Body: v, BodySize: ui.Size{W: 440, H: 300}}
				v.d.Right = []ui.DialogButton{{Label: "Cancel", Cancel: true, Do: cancel}}
				v.d.Open(r.app)
			})
		},
		Status: func(s webauthn.HybridStatus) {
			r.app.Post(func() {
				switch {
				case v == nil:
					return
				case s == webauthn.HybridConnecting:
					v.note, v.qr = "Connecting to your phone...", nil
				case s == webauthn.HybridConnected:
					v.note, v.qr = "Confirm on your phone.", nil
				}
				r.app.Invalidate()
			})
		},
	}
	return h, func() {
		if v != nil {
			v.d.Close()
			v = nil
		}
	}
}
