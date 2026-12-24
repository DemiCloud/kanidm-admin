package kanidm

import (
	"context"
	"net/http"
	"strings"
)

// ClientCertificate is a certificate a person can authenticate with, held in an
// entry of its own.
type ClientCertificate struct {
	UUID string
	PEM  string
}

// Certificates returns the client certificates of a person. An account that may
// not see them gets none.
func (c *Client) Certificates(ctx context.Context, id string) ([]ClientCertificate, error) {
	var entries []Entry
	if err := c.do(ctx, http.MethodGet, apiPath(Person, id, "_certificate"), nil, &entries); err != nil {
		return nil, err
	}
	var out []ClientCertificate
	for _, e := range entries {
		// The value is the fingerprint, a newline and then the PEM.
		pem := e.Get("certificate")
		if i := strings.Index(pem, "-----BEGIN"); i >= 0 {
			pem = pem[i:]
		}
		out = append(out, ClientCertificate{e.Get("uuid"), pem})
	}
	return out, nil
}

// AddCertificate gives a person a client certificate.
func (c *Client) AddCertificate(ctx context.Context, id, pem string) error {
	in := map[string]any{"attrs": Attrs{"certificate": {pem}}}
	return c.send(ctx, http.MethodPost, in, Person, id, "_certificate")
}

// RemoveCertificate deletes a client certificate. It has no route of its own.
func (c *Client) RemoveCertificate(ctx context.Context, uuid string) error {
	in := map[string]any{"filter": map[string]any{"and": []any{
		map[string]any{"eq": []string{"class", "client_certificate"}},
		map[string]any{"eq": []string{"uuid", uuid}},
	}}}
	return c.send(ctx, http.MethodPost, in, "raw", "delete")
}
