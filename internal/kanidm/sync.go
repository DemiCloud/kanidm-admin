package kanidm

import (
	"context"
	"errors"
	"net/http"
	"strings"
)

// A sync account imports entries from another directory, which keeps authority
// over them. Only admin may manage these.

// SyncYield is the attribute listing what Kanidm and users may change on
// imported entries.
const SyncYield = "sync_yield_authority"

// SyncPortal is the URL where users of imported entries change their
// credentials.
const SyncPortal = "sync_credential_portal"

// SyncAccounts lists the sync accounts. A session without access gets none.
func (c *Client) SyncAccounts(ctx context.Context) ([]Entry, error) {
	return c.list(ctx, apiPath(SyncAccount))
}

// NewSyncToken issues the token a sync tool signs in with, destroying any
// earlier one first: 1.11 refuses a second token and 1.12 would keep both.
func (c *Client) NewSyncToken(ctx context.Context, id, label string) (string, error) {
	if err := c.DeleteSyncToken(ctx, id); err != nil {
		return "", err
	}
	var token string
	err := c.do(ctx, http.MethodPost, apiPath(SyncAccount, id, "_sync_token"), label, &token)
	return token, err
}

// DeleteSyncToken destroys the token.
func (c *Client) DeleteSyncToken(ctx context.Context, id string) error {
	return c.send(ctx, http.MethodDelete, nil, SyncAccount, id, "_sync_token")
}

// SetSyncYield replaces the yielded attributes; none returns all authority to
// the sync source.
func (c *Client) SetSyncYield(ctx context.Context, id string, attrs []string) error {
	return c.send(ctx, http.MethodPut, append([]string{}, attrs...), SyncAccount, id, "_attr", SyncYield)
}

// ForceSyncRefresh discards the sync account's position in its source, so the
// sync tool sends everything again on its next run.
func (c *Client) ForceSyncRefresh(ctx context.Context, id string) error {
	return c.Patch(ctx, SyncAccount, id, Attrs{"sync_cookie": {}})
}

// FinaliseSync makes Kanidm the owner of every imported entry and removes the
// sync account. It cannot be undone.
func (c *Client) FinaliseSync(ctx context.Context, id string) error {
	return refused(c.do(ctx, http.MethodGet, apiPath(SyncAccount, id, "_finalise"), nil, nil))
}

// TerminateSync deletes every imported entry and the sync account. It cannot be
// undone.
func (c *Client) TerminateSync(ctx context.Context, id string) error {
	return refused(c.do(ctx, http.MethodGet, apiPath(SyncAccount, id, "_terminate"), nil, nil))
}

// refused gives the 500 "notauthorised" of finalise and terminate the status of
// any other refusal.
func refused(err error) error {
	var e *Error
	if errors.As(err, &e) && e.Status == http.StatusInternalServerError && strings.Contains(e.Body, "notauthorised") {
		out := *e
		out.Status = http.StatusForbidden
		return &out
	}
	return err
}
