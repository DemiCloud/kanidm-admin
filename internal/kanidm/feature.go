package kanidm

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
)

// Optional behaviour of the server, switched as a whole. Only admin sees it,
// others get an empty list.

const scimFeature = "/scim/v1/Feature"

// Feature is one such switch.
type Feature struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Enabled     bool   `json:"enabled"`
}

// Features lists the switches. supported is false on releases without them.
func (c *Client) Features(ctx context.Context) (features []Feature, supported bool, err error) {
	var out struct {
		Resources []Feature `json:"resources"`
	}
	err = c.do(ctx, http.MethodGet, scimFeature, nil, &out)
	if noRoute(err) {
		return nil, false, nil
	}
	return out.Resources, err == nil, err
}

// SetFeature turns a feature on or off.
func (c *Client) SetFeature(ctx context.Context, id string, on bool) error {
	return c.do(ctx, http.MethodPost, scimFeature+"/"+url.PathEscape(id)+"/_enable", on, nil)
}

// noRoute reports whether the server has no such call at all.
func noRoute(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Status == http.StatusNotFound && strings.Contains(e.Body, "Route not found")
}
