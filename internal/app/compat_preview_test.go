//go:build compat

// The token preview against a real sign-in: see scripts/compat.sh.

package app

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/DemiCloud/DemiBase/webauthn"
	"github.com/DemiCloud/kanidm-admin/internal/kanidm"
)

func TestCompatTokenPreview(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	admin := compatSignIn(t, ctx, "idm_admin", "KANIDM_COMPAT_PASSWORD_FILE")
	must := func(what string, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
	}
	const user, pass, rs = "peggy", "a long throwaway passphrase 43", "preview"
	const callback = "https://preview.example.com/cb"
	const sshKey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIMKmH7A3D1PbKNc0X1RY1uPVlvyAHBo7Yn6pXbZb8Y2n peggy@example.com"

	must("person", admin.Create(ctx, kanidm.Person, kanidm.Attrs{"name": {user}, "displayname": {"Peggy"}}))
	must("mail", admin.SetAttr(ctx, kanidm.Person, user, "mail", "peggy@example.com", "margaret@example.com"))
	must("ssh key", admin.AddSSHKey(ctx, kanidm.Person, user, "laptop", sshKey))
	for _, g := range []string{"preview_editors", "preview_auditors", "preview_others"} {
		must("group "+g, admin.Create(ctx, kanidm.Group, kanidm.Attrs{"name": {g}}))
		if g != "preview_others" {
			must("member of "+g, admin.SetAttr(ctx, kanidm.Group, g, "member", user))
		}
	}
	must("client", admin.CreateOAuth2(ctx, false, kanidm.Attrs{"name": {rs}, "displayname": {"Preview"},
		"oauth2_rs_origin_landing": {"https://preview.example.com/"}}))
	must("redirect", admin.AddAttr(ctx, kanidm.OAuth2, rs, "oauth2_rs_origin", callback))
	must("scope map", admin.SetScopeMap(ctx, rs, "preview_editors", false,
		[]string{"openid", "profile", "email", "groups", "groups_name", "groups_spn", "ssh_publickeys"}))
	must("sup map", admin.SetScopeMap(ctx, rs, "preview_auditors", true, []string{"audit_read"}))
	must("other sup map", admin.SetScopeMap(ctx, rs, "preview_others", true, []string{"hidden"}))
	for _, m := range []struct {
		claim, group, join string
		values             []string
	}{
		{"role", "preview_editors", "array", []string{"writer", "reader"}},
		{"role", "preview_auditors", "", []string{"reader", "auditor"}},
		{"tags", "preview_editors", "csv", []string{"b", "a"}},
		{"flags", "preview_editors", "ssv", []string{"y", "x"}},
		{"unseen", "preview_others", "", []string{"no"}},
	} {
		must("claim map", admin.SetClaimMap(ctx, rs, m.claim, m.group, m.values))
		if m.join != "" {
			must("claim join", admin.SetClaimJoin(ctx, rs, m.claim, m.join))
		}
	}
	secret, err := admin.BasicSecret(ctx, rs)
	must("secret", err)

	update, commit := compatCredentials(t, ctx, admin, user)
	update(map[string]any{"password": pass})
	var totp totpSecret
	must("totp", json.Unmarshal(update("totpgenerate")["TotpCheck"], &totp))
	update(map[string]any{"totpverify": []any{totp.code(time.Now()), "phone"}})
	commit()
	token, err := authenticate(ctx, admin.WithToken(""), user, pass, fmt.Sprintf("%06d", totp.code(time.Now())), false, nil, webauthn.Prompts{})
	must("sign-in", err)

	issuer, err := admin.Issuer(ctx, rs)
	must("issuer", err)

	hc := compatHTTP(t)
	hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	base := os.Getenv("KANIDM_COMPAT_URL")
	call := func(method, path, auth, contentType, body string) (*http.Response, []byte) {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, method, base+path, strings.NewReader(body))
		must(path, err)
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		resp, err := hc.Do(req)
		must(path, err)
		defer resp.Body.Close()
		data, err := io.ReadAll(resp.Body)
		must(path, err)
		return resp, data
	}

	// signIn does the authorization code flow an application would, and returns
	// the claims of the ID token and of userinfo.
	signIn := func(t *testing.T, scopes []string) (id, info map[string]any) {
		t.Helper()
		const verifier = "throwaway-verifier-throwaway-verifier-throwaway"
		sum := sha256.Sum256([]byte(verifier))
		body, _ := json.Marshal(map[string]any{
			"response_type": "code", "client_id": rs, "state": "s", "nonce": "n",
			"code_challenge": base64.RawURLEncoding.EncodeToString(sum[:]), "code_challenge_method": "S256",
			"redirect_uri": callback, "scope": strings.Join(scopes, " "),
		})
		resp, data := call(http.MethodPost, "/oauth2/authorise", "Bearer "+token, "application/json", string(body))
		if resp.Header.Get("Location") == "" { // consent is asked for once per set of scopes
			var consent struct {
				ConsentRequested struct {
					Token string `json:"consent_token"`
				}
			}
			if err := json.Unmarshal(data, &consent); err != nil || consent.ConsentRequested.Token == "" {
				t.Fatalf("authorise: %d %s", resp.StatusCode, data)
			}
			resp, data = call(http.MethodGet, "/oauth2/authorise/permit?token="+url.QueryEscape(consent.ConsentRequested.Token), "Bearer "+token, "", "")
		}
		to, err := url.Parse(resp.Header.Get("Location"))
		if err != nil || to.Query().Get("code") == "" {
			t.Fatalf("no code: %d %s %q", resp.StatusCode, data, resp.Header.Get("Location"))
		}
		form := url.Values{"grant_type": {"authorization_code"}, "code": {to.Query().Get("code")},
			"redirect_uri": {callback}, "code_verifier": {verifier}}
		basic := "Basic " + base64.StdEncoding.EncodeToString([]byte(rs+":"+secret))
		resp, data = call(http.MethodPost, "/oauth2/token", basic, "application/x-www-form-urlencoded", form.Encode())
		var tokens struct {
			ID     string `json:"id_token"`
			Access string `json:"access_token"`
		}
		if err := json.Unmarshal(data, &tokens); err != nil || tokens.ID == "" {
			t.Fatalf("token: %d %s", resp.StatusCode, data)
		}
		parts := strings.Split(tokens.ID, ".")
		payload, err := base64.RawURLEncoding.DecodeString(parts[1])
		must("id token", err)
		must("id token", json.Unmarshal(payload, &id))
		resp, data = call(http.MethodGet, "/oauth2/openid/"+rs+"/userinfo", "Bearer "+tokens.Access, "", "")
		if err := json.Unmarshal(data, &info); err != nil {
			t.Fatalf("userinfo: %d %s", resp.StatusCode, data)
		}
		return id, info
	}

	// comparable sorts the groups, whose order does not matter.
	comparable := func(claims map[string]any) map[string]any {
		if g, ok := claims["groups"].([]any); ok {
			slices.SortFunc(g, func(a, b any) int { return strings.Compare(a.(string), b.(string)) })
		}
		return claims
	}
	// Releases do not report their version, so the script says which it started.
	var major, minor int
	_, err = fmt.Sscanf(os.Getenv("KANIDM_COMPAT_VERSION"), "%d.%d", &major, &minor)
	must("KANIDM_COMPAT_VERSION", err)
	older := func(than int) bool { return major == 1 && minor < than }

	tests := []struct {
		name   string
		short  bool
		scopes []string
	}{
		{"openid only", false, []string{"openid"}},
		{"profile and email", false, []string{"openid", "profile", "email"}},
		{"all groups", false, []string{"openid", "groups"}},
		{"group names", false, []string{"openid", "groups_name"}},
		{"group spns", false, []string{"openid", "groups_spn"}},
		{"ssh keys", false, []string{"openid", "ssh_publickeys"}},
		{"short username", true, []string{"openid", "profile"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.short {
				must("short username", admin.Patch(ctx, kanidm.OAuth2, rs, kanidm.Attrs{"oauth2_prefer_short_username": {"true"}}))
			}
			clients, err := admin.OAuth2Clients(ctx)
			must("clients", err)
			people, err := admin.Persons(ctx)
			must("persons", err)
			groups, err := admin.Groups(ctx)
			must("groups", err)
			named := func(list []kanidm.Entry, name string) kanidm.Entry {
				i := slices.IndexFunc(list, func(e kanidm.Entry) bool { return e.Get("name") == name })
				if i < 0 {
					t.Fatalf("no entry %q", name)
				}
				return list[i]
			}
			claims, err := previewClaims(issuer, named(clients, rs), named(people, user), groups, tt.scopes, time.Now())
			must("preview", err)
			b, _ := json.Marshal(claims)
			var want map[string]any
			must("preview", json.Unmarshal(b, &want))
			want = comparable(want)
			if older(11) {
				delete(want, "auth_time")
			}
			if older(10) {
				delete(want, "updated_at")
			}

			id, info := signIn(t, tt.scopes)
			for what, got := range map[string]map[string]any{"ID token": id, "userinfo": info} {
				got = comparable(got)
				expect := maps.Clone(want)
				if got["updated_at"] == nil { // 1.8 sends null
					delete(got, "updated_at")
				}
				// What differs with every sign-in only has to be of the same type.
				for _, k := range []string{"iat", "nbf", "exp", "auth_time", "nonce", "jti", "updated_at"} {
					if _, ok := got[k]; ok && reflect.TypeOf(got[k]) == reflect.TypeOf(expect[k]) {
						got[k] = expect[k]
					}
				}
				for k, v := range got {
					if !reflect.DeepEqual(v, expect[k]) {
						t.Errorf("%s %s: server %v, preview %v", what, k, v, expect[k])
					}
				}
				for k, v := range expect {
					if _, ok := got[k]; !ok {
						t.Errorf("%s %s: only in the preview: %v", what, k, v)
					}
				}
			}
		})
	}
}
