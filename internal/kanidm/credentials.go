package kanidm

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
)

// ErrCredentialPolicy says that a removal would leave credentials the account
// policy does not accept, such as a password without its second factor.
var ErrCredentialPolicy = errors.New("kanidm: the account policy does not allow removing this on its own")

// Password describes the password of an account and what goes with it. No
// secret is part of it.
type Password struct {
	Kind         string // "Password", "GeneratedPassword", "PasswordMfa"
	TOTP         []string
	SecurityKeys []string
	BackupCodes  int // unused ones
}

// ErrCredentialHidden is returned by Password for an account that the signed-in
// one may not see the password of.
var ErrCredentialHidden = errors.New("kanidm: this account may not see the password")

// Password returns what the account of kind has, or nil without a password.
// Passkeys are not part of it; see the passkeys and attested_passkeys
// attributes.
func (c *Client) Password(ctx context.Context, kind, id string) (*Password, error) {
	var out struct {
		Creds []struct {
			Type json.RawMessage `json:"type_"`
		} `json:"creds"`
	}
	err := c.do(ctx, http.MethodGet, apiPath(kind, id, "_credential", "_status"), nil, &out)
	// The server says it as a missing entry, or for a service account in a
	// high-privilege group as a missing attribute.
	var e *Error
	if errors.As(err, &e) && (e.Status == http.StatusNotFound && strings.Contains(e.Body, "nomatchingentries") ||
		e.Status == http.StatusInternalServerError && strings.Contains(e.Body, "missingattribute")) {
		return nil, ErrCredentialHidden
	}
	if err != nil || len(out.Creds) == 0 {
		return nil, err
	}
	// The type is a name, or an object with the name as its only key.
	var p Password
	if json.Unmarshal(out.Creds[0].Type, &p.Kind) == nil {
		return &p, nil
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(out.Creds[0].Type, &obj); err != nil {
		return nil, err
	}
	for name, v := range obj {
		p.Kind = name
		if name == "PasswordMfa" {
			if err := json.Unmarshal(v, &[]any{&p.TOTP, &p.SecurityKeys, &p.BackupCodes}); err != nil {
				return nil, err
			}
		}
	}
	return &p, nil
}

// RemovePassword removes the password of an account, with its TOTP, security
// keys and backup codes.
func (c *Client) RemovePassword(ctx context.Context, kind, id string) error {
	return c.send(ctx, http.MethodDelete, none, kind, id, "_attr", "primary_credential")
}

// RemoveTOTP removes one TOTP from a person's password.
func (c *Client) RemoveTOTP(ctx context.Context, id, label string) error {
	return c.updateCredentials(ctx, id, func(credentialState) (any, error) {
		return map[string]string{"totpremove": label}, nil
	})
}

// RemoveBackupCodes removes a person's backup codes.
func (c *Client) RemoveBackupCodes(ctx context.Context, id string) error {
	return c.updateCredentials(ctx, id, func(credentialState) (any, error) {
		return "backupcoderemove", nil
	})
}

// RemovePasskey removes a person's passkey. attr is "passkeys" or
// "attested_passkeys".
func (c *Client) RemovePasskey(ctx context.Context, id, attr, label string) error {
	labels, err := c.Attr(ctx, Person, id, attr)
	if err != nil {
		return err
	}
	missing := errors.New("kanidm: no passkey " + label)
	if !slices.Contains(labels, label) {
		return missing
	}
	// The last one is removed with its attribute: an update session refuses to
	// leave a person without any credential.
	if len(labels) == 1 {
		return c.send(ctx, http.MethodDelete, none, Person, id, "_attr", attr)
	}
	return c.updateCredentials(ctx, id, func(st credentialState) (any, error) {
		keys, request := st.Passkeys, "passkeyremove"
		if attr == "attested_passkeys" {
			keys, request = st.Attested, "attestedpasskeyremove"
		}
		for _, k := range keys {
			if k.Tag == label {
				return map[string]string{request: k.UUID}, nil
			}
		}
		return nil, missing
	})
}

type passkey struct {
	UUID string `json:"uuid"`
	Tag  string `json:"tag"`
}

// credentialState is the part of a credential update session that removals
// need.
type credentialState struct {
	CanCommit bool      `json:"can_commit"`
	Passkeys  []passkey `json:"passkeys"`
	Attested  []passkey `json:"attested_passkeys"`
}

// updateCredentials makes one change in a credential update session of the
// person, and cancels the session if it cannot be committed. It is only for
// removals: the app never sets a credential for anyone.
func (c *Client) updateCredentials(ctx context.Context, id string, request func(credentialState) (any, error)) (err error) {
	var begun []json.RawMessage // session token, state
	if err := c.do(ctx, http.MethodGet, apiPath(Person, id, "_credential", "_update"), nil, &begun); err != nil {
		return err
	}
	if len(begun) != 2 {
		return errors.New("kanidm: no credential update session")
	}
	session := begun[0]
	defer func() {
		if err != nil {
			// Best effort: the server expires an abandoned session.
			_ = c.send(context.WithoutCancel(ctx), http.MethodPost, session, "credential", "_cancel")
		}
	}()
	var st credentialState
	if err := json.Unmarshal(begun[1], &st); err != nil {
		return err
	}
	req, err := request(st)
	if err != nil {
		return err
	}
	if err := c.do(ctx, http.MethodPost, apiPath("credential", "_update"), []any{req, session}, &st); err != nil {
		return err
	}
	if !st.CanCommit {
		return ErrCredentialPolicy
	}
	return c.send(ctx, http.MethodPost, session, "credential", "_commit")
}
