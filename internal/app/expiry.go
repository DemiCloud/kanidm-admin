package app

import (
	"time"

	"github.com/DemiCloud/DemiGlass/ui"
	"github.com/DemiCloud/kanidm-admin/internal/kanidm"
)

const (
	expiryWarning = time.Minute     // how long before a session ends to say so
	expiryPoll    = 5 * time.Second // a single long timer would stall while the computer sleeps
)

// watchExpiry warns once about each session that is about to end.
func (r *Root) watchExpiry() {
	go func() {
		for now := range time.Tick(expiryPoll) {
			if client := r.expiring(now); client != nil {
				r.app.Post(func() { r.warnExpiry(client) })
			}
		}
	}()
}

// expiring returns the client whose session ends within expiryWarning of now,
// or nil if there is none or it was already returned.
func (r *Root) expiring(now time.Time) *kanidm.Client {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.client == nil || r.client.Token() == r.warned {
		return nil
	}
	s, ok := kanidm.ParseSession(r.client.Token())
	if !ok || s.Expiry.IsZero() {
		return nil
	}
	if left := s.Expiry.Sub(now); left <= 0 || left > expiryWarning {
		return nil
	}
	r.warned = r.client.Token()
	return r.client
}

// warnExpiry tells the user, outside the window where the system can. A click
// signs in again, unless client has been replaced by then.
func (r *Root) warnExpiry(client *kanidm.Client) {
	r.app.Notify(ui.Notification{
		Title:  "Session expiring",
		Body:   "Your KanIDM session expires in 1 minute.",
		Urgent: true,
		OnClick: func() {
			r.mu.Lock()
			current := r.client == client
			r.mu.Unlock()
			if current {
				r.signIn("Sign in again", "A new sign-in starts a new session.", false, nil)
			}
		},
	})
}
