package kanidm

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"path/filepath"
	"strings"
	"time"
)

// MaxImage is the largest client image the server accepts, in bytes. It also
// refuses anything over 1024 by 1024 pixels.
const MaxImage = 256 << 10

var imageTypes = map[string]string{
	".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg",
	".gif": "image/gif", ".webp": "image/webp", ".svg": "image/svg+xml",
}

// SetClaimMap sets the values of a custom claim for members of group.
func (c *Client) SetClaimMap(ctx context.Context, rs, claim, group string, values []string) error {
	return c.send(ctx, http.MethodPost, values, OAuth2, rs, "_claimmap", claim, group)
}

// DeleteClaimMap removes group's values of a claim.
func (c *Client) DeleteClaimMap(ctx context.Context, rs, claim, group string) error {
	return c.send(ctx, http.MethodDelete, none, OAuth2, rs, "_claimmap", claim, group)
}

// SetClaimJoin chooses how the values of a claim are joined: "array", "csv"
// or "ssv".
func (c *Client) SetClaimJoin(ctx context.Context, rs, claim, join string) error {
	return c.send(ctx, http.MethodPost, join, OAuth2, rs, "_claimmap", claim)
}

// SetImage uploads a client's image. The type comes from the file name.
func (c *Client) SetImage(ctx context.Context, rs, filename string, data []byte) error {
	return c.upload(ctx, apiPath(OAuth2, rs, "_image"), filename, data)
}

// upload posts an image to path.
func (c *Client) upload(ctx context.Context, path, filename string, data []byte) (err error) {
	start, status := time.Now(), 0
	defer func() { c.observed(ctx, http.MethodPost, path, start, status, err) }()
	ctype := imageTypes[strings.ToLower(filepath.Ext(filename))]
	switch {
	case ctype == "":
		return fmt.Errorf("kanidm: %s is not a PNG, JPEG, GIF, WebP or SVG file", filepath.Base(filename))
	case len(data) > MaxImage:
		return fmt.Errorf("kanidm: image is over %d KiB", MaxImage>>10)
	}
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	h := textproto.MIMEHeader{}
	h.Set("Content-Disposition", multipart.FileContentDisposition("image", filepath.Base(filename)))
	h.Set("Content-Type", ctype)
	part, err := w.CreatePart(h)
	if err != nil {
		return err
	}
	part.Write(data)
	if err := w.Close(); err != nil {
		return err
	}
	resp, err := c.roundTrip(ctx, http.MethodPost, path,
		map[string]string{"Content-Type": w.FormDataContentType()}, body.Bytes())
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	status = resp.StatusCode
	if resp.StatusCode/100 != 2 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
		return answer(true, resp.StatusCode, msg)
	}
	return nil
}

// Image retrieves a client's image.
func (c *Client) Image(ctx context.Context, rs string) (_ []byte, err error) {
	// Served by the web UI rather than the API, but it takes the same token.
	path := "/ui/images/oauth2/" + url.PathEscape(rs)
	start, status := time.Now(), 0
	defer func() { c.observed(ctx, http.MethodGet, path, start, status, err) }()
	resp, err := c.roundTrip(ctx, http.MethodGet, path, nil, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	status = resp.StatusCode
	if resp.StatusCode/100 != 2 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
		return nil, &Error{Status: resp.StatusCode, Body: strings.TrimSpace(string(msg))}
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, MaxImage+1))
	if err != nil {
		return nil, err
	}
	if len(data) > MaxImage {
		return nil, fmt.Errorf("kanidm: image is over %d KiB", MaxImage>>10)
	}
	return data, nil
}

// RotateKeys replaces a client's keys with new ones from at on. What the old
// keys signed stays valid.
func (c *Client) RotateKeys(ctx context.Context, rs string, at time.Time) error {
	return c.send(ctx, http.MethodPost, []string{at.UTC().Format(time.RFC3339)}, OAuth2, rs, "_attr", "key_action_rotate")
}

// RevokeKey stops everything signed or encrypted with a key from working.
func (c *Client) RevokeKey(ctx context.Context, rs, id string) error {
	return c.send(ctx, http.MethodPost, []string{id}, OAuth2, rs, "_attr", "key_action_revoke")
}

// DeleteImage removes a client's image.
func (c *Client) DeleteImage(ctx context.Context, rs string) error {
	return c.send(ctx, http.MethodDelete, none, OAuth2, rs, "_image")
}
