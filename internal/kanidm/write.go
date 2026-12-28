package kanidm

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// The object kinds, as they appear in the API path.
const (
	Person         = "person"
	ServiceAccount = "service_account"
	Group          = "group"
	OAuth2         = "oauth2"
	SyncAccount    = "sync_account"
)

// Attrs is the attribute map of an entry being created or changed.
type Attrs = map[string][]string

// apiPath joins parts below /v1, escaping each.
func apiPath(parts ...string) string {
	var b strings.Builder
	b.WriteString("/v1")
	for _, p := range parts {
		b.WriteByte('/')
		b.WriteString(url.PathEscape(p))
	}
	return b.String()
}

func (c *Client) send(ctx context.Context, method string, in any, parts ...string) error {
	return c.do(ctx, method, apiPath(parts...), in, nil)
}

// none is the body the official client sends with a plain DELETE.
var none = []string{}

// Create adds a person, service account or group.
func (c *Client) Create(ctx context.Context, kind string, attrs Attrs) error {
	return c.send(ctx, http.MethodPost, Entry{attrs}, kind)
}

// Delete moves an entry to the recycle bin.
func (c *Client) Delete(ctx context.Context, kind, id string) error {
	return c.send(ctx, http.MethodDelete, none, kind, id)
}

// Patch replaces the given attributes; an empty list clears one.
func (c *Client) Patch(ctx context.Context, kind, id string, attrs Attrs) error {
	return c.send(ctx, http.MethodPatch, Entry{attrs}, kind, id)
}

// Entry returns one person, service account or group, which is empty when there
// is none.
func (c *Client) Entry(ctx context.Context, kind, id string) (Entry, error) {
	var out Entry
	err := c.do(ctx, http.MethodGet, apiPath(kind, id), nil, &out)
	return out, err
}

// Attr returns the values of one attribute.
func (c *Client) Attr(ctx context.Context, kind, id, attr string) ([]string, error) {
	var out []string
	err := c.do(ctx, http.MethodGet, apiPath(kind, id, "_attr", attr), nil, &out)
	return out, err
}

// SetAttr replaces all values of attr, or purges it when there are none.
func (c *Client) SetAttr(ctx context.Context, kind, id, attr string, values ...string) error {
	if len(values) == 0 {
		return c.send(ctx, http.MethodDelete, none, kind, id, "_attr", attr)
	}
	return c.send(ctx, http.MethodPut, values, kind, id, "_attr", attr)
}

// ErrNoLockoutReset is a server that predates lockout reset.
var ErrNoLockoutReset = errors.New("this server cannot reset a lockout")

// ResetLockout ends the temporary lock that failed sign-ins put on a person.
// The server clears a lock that lasts past the given time, so that is now.
func (c *Client) ResetLockout(ctx context.Context, id string) error {
	err := c.SetAttr(ctx, Person, id, "account_softlock_expire", time.Now().UTC().Format(time.RFC3339))
	var e *Error
	if errors.As(err, &e) && strings.Contains(e.Error(), "invalidattributename") {
		return ErrNoLockoutReset
	}
	return err
}

// AddAttr appends values to attr.
func (c *Client) AddAttr(ctx context.Context, kind, id, attr string, values ...string) error {
	return c.send(ctx, http.MethodPost, values, kind, id, "_attr", attr)
}

// RemoveAttr removes single values of a group or OAuth2 attribute. Accounts
// cannot: the server purges the whole attribute for them.
func (c *Client) RemoveAttr(ctx context.Context, kind, id, attr string, values ...string) error {
	if kind != Group && kind != OAuth2 {
		return errors.New("kanidm: " + kind + " values cannot be removed one by one")
	}
	if len(values) == 0 { // an empty list would purge
		return nil
	}
	return c.send(ctx, http.MethodDelete, values, kind, id, "_attr", attr)
}

// UnixExtend gives an account or group POSIX attributes. A nil gid lets the
// server pick; shell is for accounts only.
func (c *Client) UnixExtend(ctx context.Context, kind, id string, gid *uint32, shell string) error {
	body := map[string]any{"gidnumber": gid}
	if kind != Group {
		var s *string
		if shell != "" {
			s = &shell
		}
		body["shell"] = s
	}
	return c.send(ctx, http.MethodPost, body, kind, id, "_unix")
}

// UnixRemove takes the POSIX attributes, and with them a person's POSIX
// password, away from a person or group. The v1 API has no route for this, so
// it is a raw modify, which needs idm_admins. The server refuses it for
// service accounts.
func (c *Client) UnixRemove(ctx context.Context, kind, uuid string) error {
	class, purge := "posixaccount", []string{"gidnumber", "loginshell", "unix_password"}
	switch kind {
	case Person:
	case Group:
		class, purge = "posixgroup", purge[:1] // the others are not group attributes
	default:
		return errors.New("kanidm: POSIX cannot be removed from a " + kind)
	}
	mods := []any{map[string]any{"removed": []string{"class", class}}}
	for _, attr := range purge {
		mods = append(mods, map[string]string{"purged": attr})
	}
	return c.send(ctx, http.MethodPost, map[string]any{
		"filter":  map[string]any{"eq": []string{"uuid", uuid}},
		"modlist": map[string]any{"mods": mods},
	}, "raw", "modify")
}

// SetUnixPassword sets a person's POSIX password; empty removes it.
func (c *Client) SetUnixPassword(ctx context.Context, id, password string) error {
	if password == "" {
		return c.send(ctx, http.MethodDelete, nil, Person, id, "_unix", "_credential")
	}
	return c.send(ctx, http.MethodPut, map[string]string{"value": password}, Person, id, "_unix", "_credential")
}

// AddSSHKey stores a public key under tag.
func (c *Client) AddSSHKey(ctx context.Context, kind, id, tag, key string) error {
	return c.send(ctx, http.MethodPost, []string{tag, key}, kind, id, "_ssh_pubkeys")
}

// DeleteSSHKey removes the key stored under tag.
func (c *Client) DeleteSSHKey(ctx context.Context, kind, id, tag string) error {
	return c.send(ctx, http.MethodDelete, none, kind, id, "_ssh_pubkeys", tag)
}

// ResetToken lets a person set their own credentials until it expires.
type ResetToken struct {
	Token  string `json:"token"`
	Expiry int64  `json:"expiry_time"`
}

// ResetIntent creates a credential reset token. ttl is seconds; 0 is the
// server's default.
func (c *Client) ResetIntent(ctx context.Context, id string, ttl int) (ResetToken, error) {
	parts := []string{Person, id, "_credential", "_update_intent"}
	if ttl > 0 {
		parts = append(parts, strconv.Itoa(ttl))
	}
	var out ResetToken
	err := c.do(ctx, http.MethodGet, apiPath(parts...), nil, &out)
	return out, err
}

// ResetIntentEmail has the server mail a reset link. An empty email means the
// person's own address.
func (c *Client) ResetIntentEmail(ctx context.Context, id string, ttl int, email string) error {
	body := map[string]any{"ttl": nil, "email": nil}
	if ttl > 0 {
		body["ttl"] = ttl
	}
	if email != "" {
		body["email"] = email
	}
	return c.send(ctx, http.MethodPost, body, Person, id, "_credential", "_update_intent_send")
}

// APIToken describes a service account's API token (not its secret).
type APIToken struct {
	TokenID string `json:"token_id"`
	Label   string `json:"label"`
	Expiry  *int64 `json:"expiry"`
	Issued  int64  `json:"issued_at"`
	Purpose string `json:"purpose"`
}

// APITokens lists a service account's tokens.
func (c *Client) APITokens(ctx context.Context, id string) ([]APIToken, error) {
	var out []APIToken
	err := c.do(ctx, http.MethodGet, apiPath(ServiceAccount, id, "_api_token"), nil, &out)
	return out, err
}

// NewAPIToken issues a token and returns its secret, which is shown only now.
// expiry is unix seconds; 0 never expires.
func (c *Client) NewAPIToken(ctx context.Context, id, label string, expiry int64, readWrite bool) (string, error) {
	body := map[string]any{"label": label, "expiry": nil, "read_write": readWrite, "compact": false}
	if expiry > 0 {
		body["expiry"] = expiry
	}
	var out string
	err := c.do(ctx, http.MethodPost, apiPath(ServiceAccount, id, "_api_token"), body, &out)
	return out, err
}

// DeleteAPIToken revokes a token.
func (c *Client) DeleteAPIToken(ctx context.Context, id, tokenID string) error {
	return c.send(ctx, http.MethodDelete, none, ServiceAccount, id, "_api_token", tokenID)
}

// SessionState is when a login session ends. The server sends
// {"expiresat": N}, "neverexpires" or "revoked".
type SessionState struct {
	Expiry  int64 // unix seconds; 0 if never or revoked
	Revoked bool
}

// UnmarshalJSON implements json.Unmarshaler.
func (s *SessionState) UnmarshalJSON(b []byte) error {
	var name string
	if json.Unmarshal(b, &name) == nil {
		if name != "neverexpires" && name != "revoked" {
			return errors.New("kanidm: unknown session state " + strconv.Quote(name))
		}
		*s = SessionState{Revoked: name == "revoked"}
		return nil
	}
	var at struct {
		Expiry *int64 `json:"expiresat"`
	}
	if err := json.Unmarshal(b, &at); err != nil || at.Expiry == nil {
		return errors.New("kanidm: unknown session state")
	}
	*s = SessionState{Expiry: *at.Expiry}
	return nil
}

// AuthSession is one login session of an account.
type AuthSession struct {
	SessionID string       `json:"session_id"`
	State     SessionState `json:"state"`
	Issued    int64        `json:"issued_at"`
	Purpose   string       `json:"purpose"`
}

// AuthSessions lists an account's login sessions.
func (c *Client) AuthSessions(ctx context.Context, id string) ([]AuthSession, error) {
	var out []AuthSession
	err := c.do(ctx, http.MethodGet, apiPath("account", id, "_user_auth_token"), nil, &out)
	return out, err
}

// DeleteAuthSession revokes a login session.
func (c *Client) DeleteAuthSession(ctx context.Context, id, sessionID string) error {
	return c.send(ctx, http.MethodDelete, none, "account", id, "_user_auth_token", sessionID)
}

// GeneratePassword replaces a service account's password and returns it.
func (c *Client) GeneratePassword(ctx context.Context, id string) (string, error) {
	var out string
	err := c.do(ctx, http.MethodGet, apiPath(ServiceAccount, id, "_credential", "_generate"), nil, &out)
	return out, err
}

// CreateOAuth2 adds a public or a confidential ("basic") client.
func (c *Client) CreateOAuth2(ctx context.Context, public bool, attrs Attrs) error {
	kind := "_basic"
	if public {
		kind = "_public"
	}
	return c.send(ctx, http.MethodPost, Entry{attrs}, OAuth2, kind)
}

func scopePath(sup bool) string {
	if sup {
		return "_sup_scopemap"
	}
	return "_scopemap"
}

// SetScopeMap grants group the scopes (or supplementary scopes) on a client.
func (c *Client) SetScopeMap(ctx context.Context, rs, group string, sup bool, scopes []string) error {
	return c.send(ctx, http.MethodPost, scopes, OAuth2, rs, scopePath(sup), group)
}

// DeleteScopeMap removes group's map.
func (c *Client) DeleteScopeMap(ctx context.Context, rs, group string, sup bool) error {
	return c.send(ctx, http.MethodDelete, none, OAuth2, rs, scopePath(sup), group)
}

// BasicSecret returns a confidential client's secret.
func (c *Client) BasicSecret(ctx context.Context, rs string) (string, error) {
	var out string
	err := c.do(ctx, http.MethodGet, apiPath(OAuth2, rs, "_basic_secret"), nil, &out)
	return out, err
}

// ResetBasicSecret makes the server issue a new client secret.
func (c *Client) ResetBasicSecret(ctx context.Context, rs string) error {
	return c.Patch(ctx, OAuth2, rs, Attrs{"oauth2_rs_basic_secret": {}})
}

// Groups lists all groups.
func (c *Client) Groups(ctx context.Context) ([]Entry, error) { return c.list(ctx, "/v1/group") }

// OAuth2Clients lists all OAuth2 clients.
func (c *Client) OAuth2Clients(ctx context.Context) ([]Entry, error) {
	return c.list(ctx, "/v1/oauth2")
}

// RecycleBin lists deleted entries.
func (c *Client) RecycleBin(ctx context.Context) ([]Entry, error) {
	return c.list(ctx, "/v1/recycle_bin")
}

// Revive restores a deleted entry.
func (c *Client) Revive(ctx context.Context, id string) error {
	return c.send(ctx, http.MethodPost, json.RawMessage("null"), "recycle_bin", id, "_revive")
}

// Logout ends the session of the client's token on the server.
func (c *Client) Logout(ctx context.Context) error {
	return c.do(ctx, http.MethodGet, apiPath("logout"), nil, nil)
}
