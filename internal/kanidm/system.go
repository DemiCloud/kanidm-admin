package kanidm

import (
	"context"
	"net/http"
)

// The lists of the system configuration entry.
const (
	BadlistPassword = "badlist_password"
	DeniedName      = "denied_name"
)

// SystemValues returns the values of one list of the system configuration.
// visible is false when the account may not see that configuration at all: the
// server answers with no entry, which is not the same as an empty list.
func (c *Client) SystemValues(ctx context.Context, attr string) (values []string, visible bool, err error) {
	var out []Entry
	if err := c.do(ctx, http.MethodGet, apiPath("system"), nil, &out); err != nil || len(out) == 0 {
		return nil, false, err
	}
	return out[0].Attrs[attr], true, nil
}

// AddSystemValues appends values to a list. The server stores them lowercased.
func (c *Client) AddSystemValues(ctx context.Context, attr string, values ...string) error {
	if len(values) == 0 {
		return nil
	}
	return c.send(ctx, http.MethodPost, values, "system", "_attr", attr)
}

// RemoveSystemValues removes single values of a list, matched exactly as
// stored.
func (c *Client) RemoveSystemValues(ctx context.Context, attr string, values ...string) error {
	if len(values) == 0 { // an empty list would purge
		return nil
	}
	return c.send(ctx, http.MethodDelete, values, "system", "_attr", attr)
}
