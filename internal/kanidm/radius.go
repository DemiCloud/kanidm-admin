package kanidm

import (
	"context"
	"net/http"
)

// RadiusSecret returns a person's RADIUS secret, or "" when the server shows
// none.
func (c *Client) RadiusSecret(ctx context.Context, id string) (string, error) {
	var out *string
	err := c.do(ctx, http.MethodGet, apiPath(Person, id, "_radius"), nil, &out)
	if err != nil || out == nil {
		return "", err
	}
	return *out, nil
}

// NewRadiusSecret makes the server generate a person's RADIUS secret, replacing
// any there was, and returns it.
func (c *Client) NewRadiusSecret(ctx context.Context, id string) (string, error) {
	var out string
	err := c.do(ctx, http.MethodPost, apiPath(Person, id, "_radius"), nil, &out)
	return out, err
}

// DeleteRadiusSecret removes a person's RADIUS secret.
func (c *Client) DeleteRadiusSecret(ctx context.Context, id string) error {
	return c.send(ctx, http.MethodDelete, nil, Person, id, "_radius")
}
