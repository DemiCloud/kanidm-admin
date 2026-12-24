package kanidm

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"net/url"
	"slices"
)

// Mail the server has queued for a mail sender to deliver. idm_admins see it,
// others get an empty list.

const scimMessage = "/scim/v1/Message"

// Message is one queued mail. Times are RFC 3339; SentAt is empty until a
// sender has delivered it.
type Message struct {
	ID        string
	Template  string // what it is, such as TestMessageV1
	To        []string
	SendAfter string
	SentAt    string
}

// Messages lists the queue.
func (c *Client) Messages(ctx context.Context) ([]Message, error) {
	var out struct {
		Resources []struct {
			ID          string `json:"id"`
			Destination []struct {
				Value string `json:"value"`
			} `json:"mail_destination"`
			Template  map[string]any `json:"message_template"`
			SendAfter string         `json:"send_after"`
			SentAt    string         `json:"sent_at"`
		} `json:"resources"`
	}
	if err := c.do(ctx, http.MethodGet, scimMessage, nil, &out); err != nil {
		return nil, err
	}
	msgs := make([]Message, 0, len(out.Resources))
	for _, m := range out.Resources {
		msg := Message{ID: m.ID, SendAfter: m.SendAfter, SentAt: m.SentAt}
		for _, k := range slices.Sorted(maps.Keys(m.Template)) {
			msg.Template = k
		}
		for _, d := range m.Destination {
			msg.To = append(msg.To, d.Value)
		}
		msgs = append(msgs, msg)
	}
	return msgs, nil
}

// MarkSent records a message as delivered, so that no sender sends it.
func (c *Client) MarkSent(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodPost, scimMessage+"/"+url.PathEscape(id)+"/_sent", nil, nil)
}

// ErrNoResend is what Resend returns on releases without it.
var ErrNoResend = errors.New("this server cannot send a message again")

// Resend queues a delivered message again.
func (c *Client) Resend(ctx context.Context, id string) error {
	err := c.do(ctx, http.MethodPost, scimMessage+"/"+url.PathEscape(id)+"/_resend", nil, nil)
	if noRoute(err) {
		return ErrNoResend
	}
	return err
}

// SendTestMessage queues a test mail to a person's address.
func (c *Client) SendTestMessage(ctx context.Context, person string) error {
	return c.do(ctx, http.MethodGet, "/scim/v1/Person/"+url.PathEscape(person)+"/_message/_send_test", nil, nil)
}
