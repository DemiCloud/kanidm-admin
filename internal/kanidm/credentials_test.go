package kanidm

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"testing"
)

func TestPassword(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		want       *Password
	}{
		{"none", `{"creds":[]}`, nil},
		{"plain", `{"creds":[{"type_":"Password"}]}`, &Password{Kind: "Password"}},
		{"generated", `{"creds":[{"type_":"GeneratedPassword"}]}`, &Password{Kind: "GeneratedPassword"}},
		{"mfa", `{"creds":[{"type_":{"PasswordMfa":[["phone"],["key"],8]}}]}`,
			&Password{Kind: "PasswordMfa", TOTP: []string{"phone"}, SecurityKeys: []string{"key"}, BackupCodes: 8}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := serve(t, func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, tc.body) })
			got, err := c.Password(context.Background(), Person, "alice")
			if err != nil || !reflect.DeepEqual(got, tc.want) {
				t.Errorf("got %+v, %v; want %+v", got, err, tc.want)
			}
		})
	}
}

// An account that may not see a password is told so, however the server words
// it; other failures stay failures.
func TestPasswordHidden(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		hidden bool
	}{
		{"no entry", http.StatusNotFound, `"nomatchingentries"`, true},
		{"high-privilege service account", http.StatusInternalServerError, `{"missingattribute":"displayname"}`, true},
		{"another failure", http.StatusInternalServerError, `"backend"`, false},
		{"not found otherwise", http.StatusNotFound, ``, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := serve(t, func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				io.WriteString(w, tc.body)
			})
			_, err := c.Password(context.Background(), ServiceAccount, "backup")
			if err == nil || errors.Is(err, ErrCredentialHidden) != tc.hidden {
				t.Errorf("got %v, want hidden %v", err, tc.hidden)
			}
		})
	}
}

func TestRemoveCredentials(t *testing.T) {
	const (
		begin  = "GET /v1/person/alice/_credential/_update"
		update = `POST /v1/credential/_update [`
		commit = `POST /v1/credential/_commit "s"`
		cancel = `POST /v1/credential/_cancel "s"`
		labels = "GET /v1/person/alice/_attr/passkeys"
	)
	for _, tc := range []struct {
		name      string
		passkeys  string
		canCommit string
		remove    func(*Client) error
		want      []string
		err       error
	}{
		{"backup codes", "", "true",
			func(c *Client) error { return c.RemoveBackupCodes(context.Background(), "alice") },
			[]string{begin, update + `"backupcoderemove","s"]`, commit}, nil},
		{"refused by policy", "", "false",
			func(c *Client) error { return c.RemoveTOTP(context.Background(), "alice", "phone") },
			[]string{begin, update + `{"totpremove":"phone"},"s"]`, cancel}, ErrCredentialPolicy},
		{"one of two passkeys", `["laptop","phone"]`, "true",
			func(c *Client) error { return c.RemovePasskey(context.Background(), "alice", "passkeys", "phone") },
			[]string{labels, begin, update + `{"passkeyremove":"u2"},"s"]`, commit}, nil},
		{"the last passkey", `["laptop"]`, "true",
			func(c *Client) error { return c.RemovePasskey(context.Background(), "alice", "passkeys", "laptop") },
			[]string{labels, "DELETE /v1/person/alice/_attr/passkeys []"}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got []string
			c := serve(t, func(w http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				line := r.Method + " " + r.URL.Path
				if len(body) > 0 {
					line += " " + string(body)
				}
				got = append(got, line)
				state := `{"can_commit":` + tc.canCommit + `,"passkeys":[{"uuid":"u1","tag":"laptop"},{"uuid":"u2","tag":"phone"}]}`
				switch line := r.Method + " " + r.URL.Path; {
				case line == begin:
					io.WriteString(w, `["s",`+state+`]`)
				case line == labels:
					io.WriteString(w, tc.passkeys)
				case r.URL.Path == "/v1/credential/_update":
					io.WriteString(w, state)
				default:
					io.WriteString(w, "null")
				}
			})
			if err := tc.remove(c); !errors.Is(err, tc.err) {
				t.Errorf("error %v, want %v", err, tc.err)
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("requests %q\nwant %q", got, tc.want)
			}
		})
	}
}

// serve returns a client of a fake server.
func serve(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewTLSServer(h)
	t.Cleanup(srv.Close)
	c, err := New(Options{BaseURL: srv.URL, Token: "t", Insecure: true})
	if err != nil {
		t.Fatal(err)
	}
	return c
}
