package kanidm

import (
	"context"
	"encoding/json"
	"net/http"
)

// The raw entry operations, which take and answer the server's own JSON.
const (
	RawSearch = "search"
	RawCreate = "create"
	RawModify = "modify"
	RawDelete = "delete"
)

// Raw sends body to one of the raw entry operations.
func (c *Client) Raw(ctx context.Context, op string, body json.RawMessage) (json.RawMessage, error) {
	var out json.RawMessage
	err := c.do(ctx, http.MethodPost, apiPath("raw", op), body, &out)
	return out, err
}

// APIDescription is the server's OpenAPI document.
func (c *Client) APIDescription(ctx context.Context) (json.RawMessage, error) {
	var out json.RawMessage
	err := c.do(ctx, http.MethodGet, "/docs/v1/openapi.json", nil, &out)
	return out, err
}
