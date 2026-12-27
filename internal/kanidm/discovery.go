package kanidm

import (
	"context"
	"net/http"
	"net/url"
)

// Issuer is the address a client's tokens name as their issuer.
func (c *Client) Issuer(ctx context.Context, rs string) (string, error) {
	var out struct {
		Issuer string `json:"issuer"`
	}
	err := c.do(ctx, http.MethodGet, "/oauth2/openid/"+url.PathEscape(rs)+"/.well-known/openid-configuration", nil, &out)
	return out.Issuer, err
}
