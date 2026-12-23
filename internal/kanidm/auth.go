package kanidm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
)

const sessionHeader = "X-KANIDM-AUTH-SESSION-ID"

// Auth is one run of the /v1/auth state machine.
type Auth struct {
	c  *Client
	id string
}

// AuthState is the server's answer to a step.
type AuthState struct {
	Choose   []string // mechanisms to pick from
	Allowed  []string // credential kinds to send next ("password", "totp", ...)
	Token    string   // set on success
	Denied   string   // set when denied
	Finished bool     // true on success

	// Challenges has the WebAuthn request options sent with an allowed
	// "passkey".
	Challenges map[string]json.RawMessage
}

type authResp struct {
	State map[string]json.RawMessage `json:"state"`
}

// names turns ["password", {"passkey": {...}}] into ["password", "passkey"].
func names(raw json.RawMessage) []string {
	var items []json.RawMessage
	if json.Unmarshal(raw, &items) != nil {
		return nil
	}
	var out []string
	for _, it := range items {
		var s string
		if json.Unmarshal(it, &s) == nil {
			out = append(out, s)
			continue
		}
		var m map[string]json.RawMessage
		if json.Unmarshal(it, &m) == nil {
			for k := range m {
				out = append(out, k)
			}
		}
	}
	return out
}

// challenges picks the object items of a list apart: [{"passkey": x}] gives x
// under "passkey".
func challenges(raw json.RawMessage) map[string]json.RawMessage {
	var items []json.RawMessage
	_ = json.Unmarshal(raw, &items)
	out := map[string]json.RawMessage{}
	for _, it := range items {
		var m map[string]json.RawMessage
		if json.Unmarshal(it, &m) == nil {
			for k, v := range m {
				out[k] = v
			}
		}
	}
	return out
}

func parseState(r authResp) (AuthState, error) {
	var st AuthState
	switch {
	case r.State["choose"] != nil:
		st.Choose = names(r.State["choose"])
	case r.State["continue"] != nil:
		st.Allowed = names(r.State["continue"])
		st.Challenges = challenges(r.State["continue"])
	case r.State["success"] != nil:
		if err := json.Unmarshal(r.State["success"], &st.Token); err != nil {
			return st, err
		}
		st.Finished = true
	case r.State["denied"] != nil:
		_ = json.Unmarshal(r.State["denied"], &st.Denied)
		if st.Denied == "" {
			st.Denied = "denied"
		}
	default:
		return st, errors.New("kanidm: unknown auth state")
	}
	return st, nil
}

// step posts one auth step and parses the answer.
func (a *Auth) step(ctx context.Context, step any) (AuthState, error) {
	var r authResp
	hdr := map[string]string{}
	if a.id != "" {
		hdr[sessionHeader] = a.id
	}
	h, err := a.c.doH(ctx, http.MethodPost, "/v1/auth", hdr, map[string]any{"step": step}, &r)
	if err != nil {
		return AuthState{}, err
	}
	if id := h.Get(sessionHeader); id != "" {
		a.id = id
	}
	return parseState(r)
}

// StartAuth begins authenticating user. privileged asks for a write session.
func (c *Client) StartAuth(ctx context.Context, user string, privileged bool) (*Auth, AuthState, error) {
	a := &Auth{c: c.WithToken("")}
	st, err := a.step(ctx, map[string]any{"init2": map[string]any{
		"username": user, "issue": "token", "privileged": privileged,
	}})
	return a, st, err
}

// Begin picks a mechanism from AuthState.Choose.
func (a *Auth) Begin(ctx context.Context, mech string) (AuthState, error) {
	return a.step(ctx, map[string]any{"begin": mech})
}

// Cred sends a credential. kind is "password", "totp" (value is a number),
// "backupcode" or "passkey" (a PublicKeyCredential).
func (a *Auth) Cred(ctx context.Context, kind string, value any) (AuthState, error) {
	return a.step(ctx, map[string]any{"cred": map[string]any{kind: value}})
}

// Self is the part of /v1/self the app shows.
type Self struct {
	SPN         string
	UUID        string
	DisplayName string
	Groups      []string // SPNs of the groups it is in
}

// Self returns the authenticated account.
func (c *Client) Self(ctx context.Context) (Self, error) {
	var r struct {
		YouAre struct {
			Attrs map[string][]string `json:"attrs"`
		} `json:"youare"`
	}
	if err := c.do(ctx, http.MethodGet, "/v1/self", nil, &r); err != nil {
		return Self{}, err
	}
	// The entry arrives as {"youare": {"attrs": {name: [values]}}}.
	first := func(k string) string {
		if v := r.YouAre.Attrs[k]; len(v) > 0 {
			return v[0]
		}
		return ""
	}
	s := Self{SPN: first("spn"), UUID: first("uuid"), DisplayName: first("displayname"), Groups: r.YouAre.Attrs["memberof"]}
	if s.UUID == "" {
		return s, fmt.Errorf("kanidm: /v1/self had no uuid")
	}
	return s, nil
}
