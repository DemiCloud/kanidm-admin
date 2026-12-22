package kanidm

import (
	"context"
	"net/http"
)

// Entry is a directory object as the REST API sends it.
type Entry struct {
	Attrs map[string][]string `json:"attrs"`
}

// Get returns the first value of attr, or "".
func (e Entry) Get(attr string) string {
	if v := e.Attrs[attr]; len(v) > 0 {
		return v[0]
	}
	return ""
}

func (c *Client) list(ctx context.Context, path string) ([]Entry, error) {
	var out []Entry
	err := c.do(ctx, http.MethodGet, path, nil, &out)
	return out, err
}

// Persons lists the accounts of people.
func (c *Client) Persons(ctx context.Context) ([]Entry, error) {
	return c.list(ctx, "/v1/person")
}

// ServiceAccounts lists the accounts of services.
func (c *Client) ServiceAccounts(ctx context.Context) ([]Entry, error) {
	return c.list(ctx, "/v1/service_account")
}
