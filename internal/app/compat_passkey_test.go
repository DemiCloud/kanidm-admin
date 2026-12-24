//go:build compat

// Passkey sign-in against a throwaway server, with a software authenticator:
// see scripts/compat.sh.

package app

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/DemiCloud/DemiBase/webauthn"
	"github.com/DemiCloud/kanidm-admin/internal/kanidm"
)

var b64 = base64.RawURLEncoding.EncodeToString

// softKey is one ES256 credential held in memory.
type softKey struct {
	t    *testing.T
	id   []byte
	priv *ecdsa.PrivateKey
}

func newSoftKey(t *testing.T) *softKey {
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	id := make([]byte, 32)
	_, _ = rand.Read(id)
	return &softKey{t, id, priv}
}

// request reads the challenge and relying party of either ceremony.
func (k *softKey) request(options []byte) (challenge, rpID string) {
	var o struct {
		PublicKey struct {
			Challenge string `json:"challenge"`
			RPID      string `json:"rpId"`
			RP        struct {
				ID string `json:"id"`
			} `json:"rp"`
		} `json:"publicKey"`
	}
	if err := json.Unmarshal(options, &o); err != nil {
		k.t.Fatalf("options: %v in %s", err, options)
	}
	p := o.PublicKey
	return p.Challenge, p.RPID + p.RP.ID
}

func clientData(kind, challenge, origin string) []byte {
	b, _ := json.Marshal(map[string]any{"type": kind, "challenge": challenge, "origin": origin, "crossOrigin": false})
	return b
}

// authData has the user present and verified.
func authData(rpID string, flags byte) []byte {
	h := sha256.Sum256([]byte(rpID))
	return binary.BigEndian.AppendUint32(append(h[:], 0x05|flags), 0)
}

// cbor encodes the few shapes an attestation needs; lengths below 65536.
func cbor(major byte, n int) []byte {
	switch {
	case n < 24:
		return []byte{major<<5 | byte(n)}
	case n < 256:
		return []byte{major<<5 | 24, byte(n)}
	}
	return []byte{major<<5 | 25, byte(n >> 8), byte(n)}
}

func cborBytes(b []byte) []byte { return append(cbor(2, len(b)), b...) }
func cborText(s string) []byte  { return append(cbor(3, len(s)), s...) }

// register answers a creation challenge with a "none" attestation.
func (k *softKey) register(origin string, options []byte) map[string]any {
	challenge, rpID := k.request(options)
	point, err := k.priv.PublicKey.Bytes() // 0x04, x, y
	if err != nil {
		k.t.Fatal(err)
	}
	data := authData(rpID, 0x40)
	data = append(data, make([]byte, 16)...) // AAGUID
	data = binary.BigEndian.AppendUint16(data, uint16(len(k.id)))
	data = append(data, k.id...)
	// COSE key {1: 2 (EC2), 3: -7 (ES256), -1: 1 (P-256), -2: x, -3: y}
	data = append(data, 0xa5, 0x01, 0x02, 0x03, 0x26, 0x20, 0x01, 0x21)
	data = append(data, cborBytes(point[1:33])...)
	data = append(append(data, 0x22), cborBytes(point[33:])...)

	att := append(cbor(5, 3), cborText("fmt")...)
	att = append(append(att, cborText("none")...), cborText("attStmt")...)
	att = append(append(att, cbor(5, 0)...), cborText("authData")...)
	att = append(att, cborBytes(data)...)
	return map[string]any{
		"id": b64(k.id), "rawId": b64(k.id), "type": "public-key", "extensions": map[string]any{},
		"response": map[string]any{
			"attestationObject": b64(att),
			"clientDataJSON":    b64(clientData("webauthn.create", challenge, origin)),
		},
	}
}

// assert is an asserter.
func (k *softKey) assert(_ context.Context, origin string, options []byte, _ webauthn.Prompts) ([]byte, error) {
	challenge, rpID := k.request(options)
	data, client := authData(rpID, 0), clientData("webauthn.get", challenge, origin)
	hash := sha256.Sum256(client)
	signed := sha256.Sum256(append(data[:len(data):len(data)], hash[:]...))
	sig, err := ecdsa.SignASN1(rand.Reader, k.priv, signed[:])
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{
		"id": b64(k.id), "rawId": b64(k.id), "type": "public-key", "extensions": map[string]any{},
		"response": map[string]any{"authenticatorData": b64(data), "clientDataJSON": b64(client), "signature": b64(sig)},
	})
}

func TestCompatPasskey(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	admin := compatSignIn(t, ctx, "idm_admin", "KANIDM_COMPAT_PASSWORD_FILE")
	anon := admin.WithToken("")
	const user = "frank"
	if err := admin.Create(ctx, kanidm.Person, kanidm.Attrs{"name": {user}, "displayname": {"Frank"}}); err != nil {
		t.Fatal(err)
	}
	key := newSoftKey(t)
	update, commit := compatCredentials(t, ctx, admin, user)
	options := update("passkeyinit")["Passkey"]
	update(map[string]any{"passkeyfinish": []any{"soft", key.register(anon.Origin(), options)}})
	commit()

	for _, privileged := range []bool{false, true} {
		tok, err := authenticate(ctx, anon, user, "", "", privileged, key.assert, webauthn.Prompts{})
		if err != nil {
			t.Fatalf("privileged %v: %v", privileged, err)
		}
		if s, ok := kanidm.ParseSession(tok); !ok || s.CanWrite(time.Now()) != privileged {
			t.Errorf("session %+v, want write mode %v", s, privileged)
		}
	}
	if _, err := authenticate(ctx, anon, user, "", "", false, nil, webauthn.Prompts{}); err == nil {
		t.Error("signed in without an authenticator")
	}
	other := newSoftKey(t)
	other.id = key.id // the right credential id, the wrong key
	if _, err := authenticate(ctx, anon, user, "", "", false, other.assert, webauthn.Prompts{}); err == nil {
		t.Error("signed in with the wrong key")
	}
}

// TestCompatRemoveCredentials removes, as idm_admin, what a person and a
// service account sign in with.
func TestCompatRemoveCredentials(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	admin := compatSignIn(t, ctx, "idm_admin", "KANIDM_COMPAT_PASSWORD_FILE")
	anon := admin.WithToken("")
	const user, bot = "mallory", "batch"
	if err := admin.Create(ctx, kanidm.Person, kanidm.Attrs{"name": {user}, "displayname": {"Mallory"}}); err != nil {
		t.Fatal(err)
	}
	if err := admin.Create(ctx, kanidm.ServiceAccount, kanidm.Attrs{"name": {bot}, "displayname": {"Batch"}, "entry_managed_by": {"idm_admins"}}); err != nil {
		t.Fatal(err)
	}
	update, commit := compatCredentials(t, ctx, admin, user)
	for _, label := range []string{"laptop", "phone"} {
		options := update("passkeyinit")["Passkey"]
		update(map[string]any{"passkeyfinish": []any{label, newSoftKey(t).register(anon.Origin(), options)}})
	}
	update(map[string]any{"password": "a long throwaway passphrase 42"})
	var secret totpSecret
	if err := json.Unmarshal(update("totpgenerate")["TotpCheck"], &secret); err != nil {
		t.Fatal(err)
	}
	update(map[string]any{"totpverify": []any{secret.code(time.Now()), "authenticator"}})
	update("backupcodegenerate")
	commit()

	password := func(kind, id string) *kanidm.Password {
		t.Helper()
		p, err := admin.Password(ctx, kind, id)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	passkeys := func(want ...string) {
		t.Helper()
		got, err := admin.Attr(ctx, kanidm.Person, user, "passkeys")
		slices.Sort(got)
		if err != nil || !slices.Equal(got, want) {
			t.Fatalf("passkeys %q, %v; want %q", got, err, want)
		}
	}
	remove := func(what string, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("remove %s: %v", what, err)
		}
	}
	if p := password(kanidm.Person, user); p == nil || len(p.TOTP) != 1 || p.BackupCodes == 0 {
		t.Fatalf("password %+v", p)
	}
	passkeys("laptop", "phone")
	if _, err := admin.Attr(ctx, kanidm.Person, user, "attested_passkeys"); err != nil {
		t.Fatal(err)
	}

	if err := admin.RemoveTOTP(ctx, user, "authenticator"); !errors.Is(err, kanidm.ErrCredentialPolicy) {
		t.Errorf("removing the only TOTP: %v", err)
	}
	remove("backup codes", admin.RemoveBackupCodes(ctx, user))
	if p := password(kanidm.Person, user); p == nil || p.BackupCodes != 0 {
		t.Errorf("after removing backup codes: %+v", p)
	}
	remove("one passkey", admin.RemovePasskey(ctx, user, "passkeys", "phone"))
	passkeys("laptop")
	remove("password", admin.RemovePassword(ctx, kanidm.Person, user))
	if p := password(kanidm.Person, user); p != nil {
		t.Errorf("after removing the password: %+v", p)
	}
	remove("last passkey", admin.RemovePasskey(ctx, user, "passkeys", "laptop"))
	passkeys()

	if p := password(kanidm.ServiceAccount, bot); p != nil {
		t.Errorf("new service account: %+v", p)
	}
	if _, err := admin.GeneratePassword(ctx, bot); err != nil {
		t.Fatal(err)
	}
	if p := password(kanidm.ServiceAccount, bot); p == nil {
		t.Error("no password after generating one")
	}
	// admin may list the API tokens of this one but not see its password.
	if err := admin.AddAttr(ctx, kanidm.Group, "idm_radius_servers", "member", bot); err != nil {
		t.Fatal(err)
	}
	other := compatSignIn(t, ctx, "admin", "KANIDM_COMPAT_ADMIN_PASSWORD_FILE")
	for kind, id := range map[string]string{kanidm.Person: user, kanidm.ServiceAccount: bot} {
		if _, err := other.Password(ctx, kind, id); !errors.Is(err, kanidm.ErrCredentialHidden) {
			t.Errorf("%s as admin: %v", kind, err)
		}
	}
	remove("service account password", admin.RemovePassword(ctx, kanidm.ServiceAccount, bot))
	if p := password(kanidm.ServiceAccount, bot); p != nil {
		t.Errorf("after removing: %+v", p)
	}
}
