package kanidm

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"time"
)

// Session is what a user session token says about itself. It is read without
// verification, for display only; the server decides what is allowed.
type Session struct {
	ID         string    // the session_id the server lists it under
	Expiry     time.Time // zero: does not expire
	WriteUntil time.Time // zero: no write access
}

// CanWrite reports whether the session has write access at now.
func (s Session) CanWrite(now time.Time) bool {
	return now.Before(s.WriteUntil) &&
		(s.Expiry.IsZero() || now.Before(s.Expiry))
}

// ParseSession reads the payload of a user auth token (a compact JWS). It is
// false for anything else, such as a service-account API token.
func ParseSession(token string) (Session, bool) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return Session{}, false
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return Session{}, false
	}
	var claims struct {
		ID      string          `json:"session_id"`
		Expiry  int64           `json:"expiry"`
		Purpose json.RawMessage `json:"purpose"`
	}
	if json.Unmarshal(payload, &claims) != nil || claims.Purpose == nil {
		return Session{}, false
	}
	unix := func(n int64) time.Time {
		if n == 0 {
			return time.Time{}
		}
		return time.Unix(n, 0)
	}
	s := Session{ID: claims.ID, Expiry: unix(claims.Expiry)}
	var mode string
	if json.Unmarshal(claims.Purpose, &mode) == nil {
		return s, mode == "readonly"
	}
	var rw struct {
		ReadWrite *struct {
			Expiry int64 `json:"expiry"`
		} `json:"readwrite"`
	}
	if json.Unmarshal(claims.Purpose, &rw) != nil || rw.ReadWrite == nil {
		return Session{}, false
	}
	// Read-write with no expiry is a session that may re-authenticate to
	// write, not one that can write now.
	s.WriteUntil = unix(rw.ReadWrite.Expiry)
	return s, true
}
