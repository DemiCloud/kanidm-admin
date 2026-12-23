//go:build compat

package app

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/DemiCloud/kanidm-admin/internal/kanidm"
)

type totpSecret struct {
	Secret []int  `json:"secret"`
	Step   uint64 `json:"step"`
	Algo   string `json:"algo"`
	Digits int    `json:"digits"`
}

// code is the RFC 6238 code at t, as six or eight digits.
func (s totpSecret) code(t time.Time) int {
	h := map[string]func() hash.Hash{"sha1": sha1.New, "sha256": sha256.New, "sha512": sha512.New}[strings.ToLower(s.Algo)]
	var key []byte
	for _, n := range s.Secret {
		key = append(key, byte(n))
	}
	m := hmac.New(h, key)
	_ = binary.Write(m, binary.BigEndian, uint64(t.Unix())/s.Step)
	sum := m.Sum(nil)
	n := binary.BigEndian.Uint32(sum[sum[len(sum)-1]&0xf:]) & 0x7fffffff
	mod := uint32(1)
	for range s.Digits {
		mod *= 10
	}
	return int(n % mod)
}

// compatHTTP trusts the throwaway server's certificate.
func compatHTTP(t *testing.T) *http.Client {
	t.Helper()
	pem, err := os.ReadFile(os.Getenv("KANIDM_COMPAT_CA"))
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(pem)
	return &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool}}}
}

// compatLogout ends the session of token on the server.
func compatLogout(t *testing.T, token string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, os.Getenv("KANIDM_COMPAT_URL")+"/v1/logout", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := compatHTTP(t).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("logout: %d", resp.StatusCode)
	}
}

// compatPost sends in as JSON to the throwaway server, without a token.
func compatPost(t *testing.T, path string, in, out any) {
	t.Helper()
	body, _ := json.Marshal(in)
	resp, err := compatHTTP(t).Post(os.Getenv("KANIDM_COMPAT_URL")+path, "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("%s: %d %s", path, resp.StatusCode, data)
	}
	if out != nil {
		if err := json.Unmarshal(data, out); err != nil {
			t.Fatalf("%s: %v in %s", path, err, data)
		}
	}
}

// compatCredentials opens the credential update session that a reset link
// does. update returns the registration step the server is waiting on.
func compatCredentials(t *testing.T, ctx context.Context, admin *kanidm.Client, user string) (update func(any) map[string]json.RawMessage, commit func()) {
	t.Helper()
	intent, err := admin.ResetIntent(ctx, user, 600)
	if err != nil {
		t.Fatal(err)
	}
	var session []json.RawMessage
	compatPost(t, "/v1/credential/_exchange_intent", intent.Token, &session)
	update = func(req any) map[string]json.RawMessage {
		var st struct {
			MFAReg json.RawMessage `json:"mfaregstate"`
		}
		compatPost(t, "/v1/credential/_update", []any{req, session[0]}, &st)
		var reg map[string]json.RawMessage
		_ = json.Unmarshal(st.MFAReg, &reg) // "None" when nothing is pending
		return reg
	}
	return update, func() { compatPost(t, "/v1/credential/_commit", session[0], nil) }
}

// TestCompatSignIn signs in the ways the app offers, as a person who has a
// password, TOTP and backup codes.
func TestCompatSignIn(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	admin := compatSignIn(t, ctx, "idm_admin", "KANIDM_COMPAT_PASSWORD_FILE")
	const user, pass = "judy", "a long throwaway passphrase 42"
	if err := admin.Create(ctx, kanidm.Person, kanidm.Attrs{"name": {user}, "displayname": {"Judy"}}); err != nil {
		t.Fatal(err)
	}
	update, commit := compatCredentials(t, ctx, admin, user)
	update(map[string]any{"password": pass})
	var secret totpSecret
	if err := json.Unmarshal(update("totpgenerate")["TotpCheck"], &secret); err != nil {
		t.Fatal(err)
	}
	update(map[string]any{"totpverify": []any{secret.code(time.Now()), "phone"}})
	var codes []string
	if err := json.Unmarshal(update("backupcodegenerate")["BackupCodes"], &codes); err != nil {
		t.Fatal(err)
	}
	commit()

	totp := func() string { return fmt.Sprintf("%06d", secret.code(time.Now())) }
	anon := admin.WithToken("")
	tests := []struct {
		name       string
		code       func() string
		privileged bool
		ok         bool
	}{
		{"totp", totp, false, true},
		{"totp, write mode", totp, true, true},
		{"backup code", func() string { return codes[0] }, false, true},
		{"backup code, write mode", func() string { return codes[1] }, true, true},
		{"no code", func() string { return "" }, false, false},
		{"backup code used twice", func() string { return codes[0] }, false, false},
		{"wrong code", func() string { return fmt.Sprintf("%06d", (secret.code(time.Now())+500000)%1000000) }, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tok, err := authenticate(ctx, anon, user, pass, tt.code(), tt.privileged, nil)
			if (err == nil) != tt.ok {
				t.Fatalf("ok = %v, want %v: %v", err == nil, tt.ok, err)
			}
			if err != nil {
				t.Log(err)
				time.Sleep(3 * time.Second) // the server locks the account briefly after a failure
				return
			}
			if s, ok := kanidm.ParseSession(tok); !ok || s.CanWrite(time.Now()) != tt.privileged {
				t.Errorf("session %+v, want write mode %v", s, tt.privileged)
			}
			// The server must agree about whether the session can write.
			self := anon.WithToken(tok)
			err = self.SetAttr(ctx, kanidm.Person, user, "displayname", "Judy")
			if (err == nil) != tt.privileged || err != nil && !kanidm.NeedsWrite(err) {
				t.Errorf("write: %v, want allowed %v", err, tt.privileged)
			}

			// An ended session is one the app asks to sign in again.
			compatLogout(t, tok)
			if _, err := self.Self(ctx); !kanidm.Rejected(err) {
				t.Errorf("after logout: %v, want rejected", err)
			}
		})
	}
}
