//go:build compat

// The compatibility test changes a real server. scripts/compat.sh starts a
// throwaway one and runs it (make compat); it refuses any host but loopback.

package kanidm

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"image"
	"image/png"
	"math/big"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

const testSSHKey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIMKmH7A3D1PbKNc0X1RY1uPVlvyAHBo7Yn6pXbZb8Y2n alice@example.com"

func compatClient(t *testing.T, ctx context.Context, name, passwordEnv string) *Client {
	t.Helper()
	base := os.Getenv("KANIDM_COMPAT_URL")
	u, err := url.Parse(base)
	if err != nil || u.Hostname() != "localhost" && u.Hostname() != "127.0.0.1" {
		t.Fatalf("KANIDM_COMPAT_URL must be a throwaway server on loopback, got %q", base)
	}
	password, err := os.ReadFile(os.Getenv(passwordEnv))
	if err != nil {
		t.Fatal(err)
	}
	c, err := New(Options{BaseURL: base, CAPath: os.Getenv("KANIDM_COMPAT_CA")})
	if err != nil {
		t.Fatal(err)
	}
	a, _, err := c.StartAuth(ctx, name, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = a.Begin(ctx, "password"); err != nil {
		t.Fatal(err)
	}
	st, err := a.Cred(ctx, "password", strings.TrimSpace(string(password)))
	if err != nil || !st.Finished {
		t.Fatalf("sign-in: %v %s", err, st.Denied)
	}
	return c.WithToken(st.Token)
}

// testCertificate is a fresh self-signed certificate in PEM form.
func testCertificate(t *testing.T) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "alice"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}

// TestCompat makes the calls the app makes, in an order an empty directory
// allows. The steps build on each other, so it stops at the first failure.
func TestCompat(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	c := compatClient(t, ctx, "idm_admin", "KANIDM_COMPAT_PASSWORD_FILE")
	// The recycle bin is for idm_recycle_bin_admins, which idm_admin is not in.
	admin := compatClient(t, ctx, "admin", "KANIDM_COMPAT_ADMIN_PASSWORD_FILE")

	// find returns the uuid of the listed entry whose attr is value.
	find := func(list func(context.Context) ([]Entry, error), attr, value string) (string, error) {
		all, err := list(ctx)
		if err != nil {
			return "", err
		}
		for _, e := range all {
			if e.Get(attr) == value {
				return e.Get("uuid"), nil
			}
		}
		return "", fmt.Errorf("%s is not listed", value)
	}
	var alice, team, bot string // uuids
	const app = "wiki"          // OAuth2 routes take the name
	// holds lists again and compares all values of attr on the named entry.
	holds := func(list func(context.Context) ([]Entry, error), name, attr string, want ...string) error {
		all, err := list(ctx)
		if err != nil {
			return err
		}
		for _, e := range all {
			if e.Get("name") != name && e.Get("oauth2_rs_name") != name {
				continue
			}
			got := slices.Sorted(slices.Values(e.Attrs[attr]))
			if !slices.Equal(got, slices.Sorted(slices.Values(want))) {
				return fmt.Errorf("%s of %s: %q, want %q", attr, name, got, want)
			}
			return nil
		}
		return fmt.Errorf("%s is not listed", name)
	}

	steps := []struct {
		name string
		do   func() error
	}{
		{"status", func() error { v, err := c.Status(ctx); t.Log("server", v); return err }},
		{"self", func() error { _, err := c.Self(ctx); return err }},
		{"create person", func() error {
			return c.Create(ctx, Person, Attrs{"name": {"alice"}, "displayname": {"Alice"}})
		}},
		{"list people", func() (err error) { alice, err = find(c.Persons, "name", "alice"); return err }},
		{"create group", func() error { return c.Create(ctx, Group, Attrs{"name": {"team"}}) }},
		{"list groups", func() (err error) { team, err = find(c.Groups, "name", "team"); return err }},
		{"patch person", func() error { return c.Patch(ctx, Person, alice, Attrs{"displayname": {"Alice A"}}) }},
		{"set attribute", func() error { return c.SetAttr(ctx, Person, alice, "mail", "alice@example.com") }},
		{"read back person", func() error {
			return errors.Join(holds(c.Persons, "alice", "displayname", "Alice A"),
				holds(c.Persons, "alice", "mail", "alice@example.com"))
		}},
		{"validity", func() error {
			// An offset must come back as the same instant, which the app parses.
			at := "2099-01-02T03:04:05+02:00"
			if err := c.Patch(ctx, Person, alice, Attrs{"account_expire": {at}, "account_valid_from": {"2000-01-01T00:00:00Z"}}); err != nil {
				return err
			}
			got, err := c.Attr(ctx, Person, alice, "account_expire")
			if err != nil || len(got) != 1 {
				return fmt.Errorf("account_expire: %q %v", got, err)
			}
			want, _ := time.Parse(time.RFC3339, at)
			if t, err := time.Parse(time.RFC3339, got[0]); err != nil || !t.Equal(want) {
				return fmt.Errorf("account_expire: %q %v", got[0], err)
			}
			return nil
		}},
		{"client certificate", func() error {
			if err := c.AddCertificate(ctx, alice, testCertificate(t)); err != nil {
				return err
			}
			got, err := c.Certificates(ctx, alice)
			if err != nil || len(got) != 1 || !strings.HasPrefix(got[0].PEM, "-----BEGIN CERTIFICATE-----") {
				return fmt.Errorf("certificates: %q %v", got, err)
			}
			if err := c.RemoveCertificate(ctx, got[0].UUID); err != nil {
				return err
			}
			if got, err = c.Certificates(ctx, alice); err != nil || len(got) != 0 {
				return fmt.Errorf("after removal: %q %v", got, err)
			}
			return nil
		}},
		{"message queue", func() error {
			if err := c.Patch(ctx, Person, alice, Attrs{"mail": {"alice@example.com"}}); err != nil {
				return err
			}
			if err := c.SendTestMessage(ctx, alice); err != nil {
				return err
			}
			queued := func() (Message, error) {
				all, err := c.Messages(ctx)
				if err != nil || len(all) != 1 || !slices.Equal(all[0].To, []string{"alice@example.com"}) || all[0].Template == "" {
					return Message{}, fmt.Errorf("queue: %+v %v", all, err)
				}
				return all[0], nil
			}
			msg, err := queued()
			if err != nil || msg.SentAt != "" {
				return fmt.Errorf("new message: %+v %v", msg, err)
			}
			if err := c.MarkSent(ctx, msg.ID); err != nil {
				return err
			}
			if msg, err = queued(); err != nil || msg.SentAt == "" {
				return fmt.Errorf("after marking: %+v %v", msg, err)
			}
			switch err := c.Resend(ctx, msg.ID); {
			case errors.Is(err, ErrNoResend):
				t.Log("no resend on this release")
			case err != nil:
				return err
			default:
				if msg, err = queued(); err != nil || msg.SentAt != "" {
					return fmt.Errorf("after resend: %+v %v", msg, err)
				}
			}
			return nil
		}},
		{"features", func() error {
			got, supported, err := admin.Features(ctx)
			if err != nil {
				return err
			}
			if !supported {
				t.Log("no features on this release")
				return nil
			}
			if len(got) == 0 {
				return errors.New("admin sees no features")
			}
			if theirs, _, err := c.Features(ctx); err != nil || len(theirs) != 0 {
				return fmt.Errorf("idm_admin: %+v %v", theirs, err)
			}
			for _, on := range []bool{!got[0].Enabled, got[0].Enabled} {
				if err := admin.SetFeature(ctx, got[0].ID, on); err != nil {
					return err
				}
				now, _, err := admin.Features(ctx)
				i := slices.IndexFunc(now, func(f Feature) bool { return f.ID == got[0].ID })
				if err != nil || i < 0 || now[i].Enabled != on {
					return fmt.Errorf("set %v: %+v %v", on, now, err)
				}
			}
			return nil
		}},
		{"clear validity", func() error {
			if err := c.Patch(ctx, Person, alice, Attrs{"account_expire": {}}); err != nil {
				return err
			}
			if err := c.SetAttr(ctx, Person, alice, "account_valid_from"); err != nil {
				return err
			}
			return errors.Join(holds(c.Persons, "alice", "account_expire"),
				holds(c.Persons, "alice", "account_valid_from"))
		}},
		{"add member", func() error { return c.AddAttr(ctx, Group, team, "member", "alice") }},
		{"read members", func() error {
			m, err := c.Attr(ctx, Group, team, "member")
			if err == nil && !slices.Contains(m, "alice@localhost") {
				err = fmt.Errorf("members: %v", m)
			}
			return err
		}},
		{"remove member", func() error { return c.RemoveAttr(ctx, Group, team, "member", "alice") }},
		{"remove one of two members", func() error {
			if err := c.AddAttr(ctx, Group, team, "member", "alice", "idm_admin"); err != nil {
				return err
			}
			if err := c.RemoveAttr(ctx, Group, team, "member", "alice"); err != nil {
				return err
			}
			return holds(c.Groups, "team", "member", "idm_admin@localhost")
		}},
		{"attestation CA list", func() error {
			list, err := testCAList()
			if err != nil {
				return err
			}
			if err := c.AddAttr(ctx, Group, team, "class", "account_policy"); err != nil {
				return err
			}
			if err := c.SetAttr(ctx, Group, team, "webauthn_attestation_ca_list", list); err != nil {
				return fmt.Errorf("set: %w", err)
			}
			if err := c.SetAttr(ctx, Group, team, "webauthn_attestation_ca_list"); err != nil {
				return fmt.Errorf("clear: %w", err)
			}
			return nil
		}},
		{"account policy", func() error {
			if err := c.AddAttr(ctx, Group, team, "class", "account_policy"); err != nil {
				return err
			}
			for attr, values := range map[string][]string{
				"authsession_expiry":           {"3600"},
				"privilege_expiry":             {"600"},
				"auth_password_minimum_length": {"16"},
				"limit_search_max_results":     {"0", "4294967295"},
				"limit_search_max_filter_test": {"2048"},
				"allow_primary_cred_fallback":  {"true", "false"},
				"credential_type_minimum":      {"any", "mfa", "passkey", "attested_passkey"},
			} {
				for _, v := range values {
					if err := c.SetAttr(ctx, Group, team, attr, v); err != nil {
						return fmt.Errorf("%s=%s: %w", attr, v, err)
					}
					if err := holds(c.Groups, "team", attr, v); err != nil {
						return err
					}
				}
				if err := c.SetAttr(ctx, Group, team, attr); err != nil {
					return fmt.Errorf("clear %s: %w", attr, err)
				}
				if err := holds(c.Groups, "team", attr); err != nil {
					return err
				}
			}
			return nil
		}},
		{"posix group", func() error { return c.UnixExtend(ctx, Group, team, nil, "") }},
		{"posix person", func() error { return c.UnixExtend(ctx, Person, alice, nil, "/bin/sh") }},
		{"posix password", func() error { return c.SetUnixPassword(ctx, alice, "a long throwaway passphrase 42") }},
		{"remove posix person", func() error { return c.UnixRemove(ctx, Person, alice) }},
		{"remove posix group", func() error { return c.UnixRemove(ctx, Group, team) }},
		{"add ssh key", func() error { return c.AddSSHKey(ctx, Person, alice, "laptop", testSSHKey) }},
		{"read ssh key", func() error {
			got, err := c.Attr(ctx, Person, alice, "ssh_publickey")
			if err == nil && !slices.Equal(got, []string{"laptop: " + testSSHKey}) {
				err = fmt.Errorf("keys: %q", got)
			}
			return err
		}},
		{"delete ssh key", func() error { return c.DeleteSSHKey(ctx, Person, alice, "laptop") }},
		{"credentials", func() error { _, err := c.Password(ctx, Person, alice); return err }},
		{"reset link", func() error { _, err := c.ResetIntent(ctx, alice, 600); return err }},
		{"radius secret", func() error {
			// is compares what who is shown with want.
			is := func(who *Client, want string) error {
				got, err := who.RadiusSecret(ctx, alice)
				if err == nil && got != want {
					err = errors.New("unexpected secret, or none") // never print it
				}
				return err
			}
			if err := is(c, ""); err != nil {
				return err
			}
			made, err := c.NewRadiusSecret(ctx, alice)
			if err != nil || made == "" {
				return fmt.Errorf("generate: %w", err)
			}
			// admin is not shown it, and may not make or delete one.
			if err := errors.Join(is(c, made), is(admin, "")); err != nil {
				return err
			}
			if _, err := admin.NewRadiusSecret(ctx, alice); err == nil {
				return errors.New("admin generated one")
			}
			if admin.DeleteRadiusSecret(ctx, alice) == nil {
				return errors.New("admin deleted one")
			}
			again, err := c.NewRadiusSecret(ctx, alice)
			if err != nil || again == made {
				return fmt.Errorf("regenerate: %w", err)
			}
			if err := c.DeleteRadiusSecret(ctx, alice); err != nil {
				return err
			}
			return is(c, "")
		}},
		{"create service account", func() error {
			return c.Create(ctx, ServiceAccount, Attrs{"name": {"bot"}, "displayname": {"Bot"}, "entry_managed_by": {"idm_admins"}})
		}},
		{"list service accounts", func() (err error) { bot, err = find(c.ServiceAccounts, "name", "bot"); return err }},
		{"generate password", func() error { _, err := c.GeneratePassword(ctx, bot); return err }},
		{"api token", func() error {
			if _, err := c.NewAPIToken(ctx, bot, "test", 0, false); err != nil {
				return err
			}
			tokens, err := c.APITokens(ctx, bot)
			if err != nil {
				return err
			}
			if len(tokens) != 1 {
				return errors.New("want one token listed")
			}
			return c.DeleteAPIToken(ctx, bot, tokens[0].TokenID)
		}},
		{"create client", func() error {
			return c.CreateOAuth2(ctx, false, Attrs{
				"name": {app}, "displayname": {"Wiki"},
				"oauth2_rs_origin_landing": {"https://wiki.example.com"}, "oauth2_strict_redirect_uri": {"true"},
			})
		}},
		{"list clients", func() error { _, err := find(c.OAuth2Clients, "name", app); return err }},
		{"patch client", func() error { return c.Patch(ctx, OAuth2, app, Attrs{"displayname": {"Team wiki"}}) }},
		{"scope map", func() error { return c.SetScopeMap(ctx, app, "team", false, []string{"openid"}) }},
		{"read scope map", func() error {
			return holds(c.OAuth2Clients, app, "oauth2_rs_scope_map", `team@localhost: {"openid"}`)
		}},
		{"redirect urls", func() error {
			const a, one, two = "oauth2_rs_origin", "https://wiki.example.com/a", "https://wiki.example.com/b"
			for _, u := range []string{one, two} {
				if err := c.AddAttr(ctx, OAuth2, app, a, u); err != nil {
					return err
				}
			}
			if err := c.RemoveAttr(ctx, OAuth2, app, a, one); err != nil {
				return err
			}
			return holds(c.OAuth2Clients, app, a, two)
		}},
		{"device sign-in and refresh lifetime", func() error {
			for attr, v := range map[string]string{"oauth2_device_flow_enable": "true", "oauth2_refresh_token_expiry": "3600"} {
				if err := c.Patch(ctx, OAuth2, app, Attrs{attr: {v}}); err != nil {
					// Lifetimes came in 1.10.
					if attr == "oauth2_refresh_token_expiry" && strings.Contains(err.Error(), "invalidattributename") {
						t.Log("not supported by this server:", attr)
						continue
					}
					return fmt.Errorf("%s: %w", attr, err)
				}
				if err := holds(c.OAuth2Clients, app, attr, v); err != nil {
					return err
				}
				if err := c.Patch(ctx, OAuth2, app, Attrs{attr: {}}); err != nil {
					return fmt.Errorf("clear %s: %w", attr, err)
				}
				if err := holds(c.OAuth2Clients, app, attr); err != nil {
					return err
				}
			}
			return nil
		}},
		{"client keys", func() error {
			// keys is the ids of the client's keys with the given status.
			keys := func(status string) (ids []string, err error) {
				all, err := c.OAuth2Clients(ctx)
				for _, e := range all {
					for _, v := range e.Attrs["key_internal_data"] {
						if id, rest, _ := strings.Cut(v, ":"); strings.HasPrefix(strings.TrimSpace(rest), status+" ") {
							ids = append(ids, id)
						}
					}
				}
				return ids, err
			}
			before, err := keys("valid")
			if err != nil || len(before) == 0 {
				return fmt.Errorf("keys: %v %v", before, err)
			}
			if err := c.RotateKeys(ctx, app, time.Now()); err != nil {
				return fmt.Errorf("rotate: %w", err)
			}
			after, err := keys("valid")
			if err != nil || len(after) <= len(before) {
				return fmt.Errorf("keys after rotating: %d of %d, %v", len(after), len(before), err)
			}
			if err := c.RevokeKey(ctx, app, before[0]); err != nil {
				return fmt.Errorf("revoke: %w", err)
			}
			revoked, err := keys("revoked")
			if err == nil && !slices.Contains(revoked, before[0]) {
				err = fmt.Errorf("revoked: %v", revoked)
			}
			return err
		}},
		{"client settings", func() error {
			for _, a := range []string{"oauth2_allow_insecure_client_disable_pkce", "oauth2_consent_prompt_enable",
				"oauth2_prefer_short_username", "oauth2_strict_redirect_uri", "oauth2_jwt_legacy_crypto_enable"} {
				missing := false
				for _, v := range []string{"true", "false"} {
					if err := c.Patch(ctx, OAuth2, app, Attrs{a: {v}}); err != nil {
						// 1.8 has no consent setting.
						if a == "oauth2_consent_prompt_enable" && strings.Contains(err.Error(), "invalidattributename") {
							t.Log("not supported by this server:", a)
							missing = true
							break
						}
						return fmt.Errorf("%s=%s: %w", a, v, err)
					}
					if err := holds(c.OAuth2Clients, app, a, v); err != nil {
						return err
					}
				}
				if missing {
					continue
				}
				if err := c.Patch(ctx, OAuth2, app, Attrs{a: {}}); err != nil {
					return fmt.Errorf("clear %s: %w", a, err)
				}
			}
			return nil
		}},
		{"localhost redirect", func() error {
			const a, pub = "oauth2_allow_localhost_redirect", "cli"
			if err := c.CreateOAuth2(ctx, true, Attrs{"name": {pub}, "displayname": {"CLI"},
				"oauth2_rs_origin_landing": {"https://cli.example.com/"}}); err != nil {
				return err
			}
			if err := c.Patch(ctx, OAuth2, pub, Attrs{a: {"true"}}); err != nil {
				return err
			}
			return holds(c.OAuth2Clients, pub, a, "true")
		}},
		{"claim map", func() error {
			const a = "oauth2_rs_claim_map"
			if err := c.SetClaimMap(ctx, app, "role", "team", []string{"reader", "writer"}); err != nil {
				return err
			}
			// The app parses these: claim:group:<join character>:"values".
			for _, j := range [][2]string{{"csv", ","}, {"ssv", " "}, {"array", ";"}} {
				if err := c.SetClaimJoin(ctx, app, "role", j[0]); err != nil {
					return err
				}
				if err := holds(c.OAuth2Clients, app, a, "role:team@localhost:"+j[1]+`:"reader,writer"`); err != nil {
					return err
				}
			}
			if err := c.DeleteClaimMap(ctx, app, "role", "team"); err != nil {
				return err
			}
			return holds(c.OAuth2Clients, app, a)
		}},
		{"image", func() error {
			var b bytes.Buffer
			if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 8, 8))); err != nil {
				return err
			}
			if err := c.SetImage(ctx, app, "logo.png", b.Bytes()); err != nil {
				return err
			}
			all, err := c.OAuth2Clients(ctx)
			if err != nil {
				return err
			}
			if !slices.ContainsFunc(all, func(e Entry) bool { return e.Get("name") == app && len(e.Attrs["image"]) > 0 }) {
				return fmt.Errorf("%s lists no image", app)
			}
			if err := c.DeleteImage(ctx, app); err != nil {
				return err
			}
			return holds(c.OAuth2Clients, app, "image")
		}},
		{"delete scope map", func() error { return c.DeleteScopeMap(ctx, app, "team", false) }},
		{"client secret", func() error { _, err := c.BasicSecret(ctx, app); return err }},
		{"reset client secret", func() error { return c.ResetBasicSecret(ctx, app) }},
		{"delete client", func() error { return c.Delete(ctx, OAuth2, app) }},
		{"delete person", func() error { return c.Delete(ctx, Person, alice) }},
		{"recycle bin", func() error { _, err := find(admin.RecycleBin, "uuid", alice); return err }},
		{"revive", func() error { return admin.Revive(ctx, alice) }},
		{"revived", func() error { _, err := find(c.Persons, "uuid", alice); return err }},
		{"password badlist", func() error {
			list := func() ([]string, error) {
				got, visible, err := c.SystemValues(ctx, BadlistPassword)
				if err == nil && !visible {
					err = errors.New("idm_admin cannot see the system configuration")
				}
				return got, err
			}
			before, err := list()
			if err != nil || len(before) == 0 {
				return fmt.Errorf("default list has %d values: %w", len(before), err)
			}
			// Stored lowercased; spaces and commas are part of a value.
			if err := c.AddSystemValues(ctx, BadlistPassword, "Compat Test, one", "compat-two"); err != nil {
				return err
			}
			added, err := list()
			if err != nil || len(added) != len(before)+2 || !slices.Contains(added, "compat test, one") || !slices.Contains(added, "compat-two") {
				return fmt.Errorf("after adding: %d values, was %d: %w", len(added), len(before), err)
			}
			if err := c.RemoveSystemValues(ctx, BadlistPassword, "compat test, one"); err != nil {
				return err
			}
			left, err := list()
			if err != nil || len(left) != len(before)+1 || slices.Contains(left, "compat test, one") || !slices.Contains(left, "compat-two") {
				return fmt.Errorf("after removing one: %d values, was %d: %w", len(left), len(before), err)
			}
			// An emptied list is still visible, not mistaken for a hidden one.
			if err := c.RemoveSystemValues(ctx, BadlistPassword, left...); err != nil {
				return err
			}
			if got, err := list(); err != nil || len(got) != 0 {
				return fmt.Errorf("after removing all: %d values: %w", len(got), err)
			}
			return c.AddSystemValues(ctx, BadlistPassword, before...)
		}},
		{"system configuration hidden", func() error {
			if _, visible, err := admin.SystemValues(ctx, BadlistPassword); err != nil || visible {
				return fmt.Errorf("admin: visible %v: %w", visible, err)
			}
			return nil
		}},
		{"denied names", func() error {
			// The app shows them read only. Some releases (1.9) accept a change,
			// later ones answer 403.
			err := c.AddSystemValues(ctx, DeniedName, "compatname")
			switch {
			case err == nil:
				if err := c.RemoveSystemValues(ctx, DeniedName, "compatname"); err != nil {
					return fmt.Errorf("remove: %w", err)
				}
			case !NeedsWrite(err):
				return fmt.Errorf("add: want success or a 403, got %w", err)
			}
			got, _, err := c.SystemValues(ctx, DeniedName)
			if err != nil || len(got) != 0 {
				return fmt.Errorf("denied names %q: %w", got, err)
			}
			return nil
		}},
		{"sync account edit", func() error {
			if err := admin.Create(ctx, SyncAccount, Attrs{"name": {"edit"}}); err != nil {
				return err
			}
			e, err := find(admin.SyncAccounts, "name", "edit")
			if err != nil {
				return err
			}
			const url = "https://ipa.example.com/"
			if err := admin.Patch(ctx, SyncAccount, e, Attrs{"name": {"edited"}, "description": {"New"}, SyncPortal: {url}}); err != nil {
				return err
			}
			for attr, want := range map[string]string{"description": "New", SyncPortal: url} {
				if err := holds(admin.SyncAccounts, "edited", attr, want); err != nil {
					return err
				}
			}
			if err := admin.Patch(ctx, SyncAccount, e, Attrs{"description": {}, SyncPortal: {}}); err != nil {
				return err
			}
			for _, attr := range []string{"description", SyncPortal} {
				if err := holds(admin.SyncAccounts, "edited", attr); err != nil {
					return err
				}
			}
			return admin.TerminateSync(ctx, e)
		}},
		{"sync accounts", func() error {
			const yield = "sync_yield_authority"
			var ipa string
			make := func() (err error) {
				if err = admin.Create(ctx, SyncAccount, Attrs{"name": {"ipa"}, "description": {"Old directory"}}); err == nil {
					ipa, err = find(admin.SyncAccounts, "name", "ipa")
				}
				return err
			}
			if err := c.Create(ctx, SyncAccount, Attrs{"name": {"ipa"}}); !NeedsWrite(err) {
				return fmt.Errorf("idm_admin create: want a 403, got %v", err)
			}
			if err := make(); err != nil {
				return err
			}
			if all, err := c.SyncAccounts(ctx); err != nil || len(all) != 0 {
				return fmt.Errorf("idm_admin lists %d: %w", len(all), err)
			}
			for _, want := range [][]string{{"legalname", "mail"}, nil} {
				if err := admin.SetSyncYield(ctx, ipa, want); err != nil {
					return err
				}
				if err := holds(admin.SyncAccounts, "ipa", yield, want...); err != nil {
					return err
				}
			}
			// The app shows whether there is a token by this attribute.
			tokens := func(want int) error {
				all, err := admin.SyncAccounts(ctx)
				if err != nil || len(all) != 1 || len(all[0].Attrs["sync_token_session"]) != want {
					return fmt.Errorf("want %d token sessions: %v", want, err)
				}
				return nil
			}
			var issued []string
			for range 2 { // the second replaces the first
				token, err := admin.NewSyncToken(ctx, ipa, "compat")
				if err != nil || token == "" {
					return fmt.Errorf("token: %w", err)
				}
				issued = append(issued, token)
				if err := tokens(1); err != nil {
					return err
				}
			}
			for i, token := range issued {
				tool := *admin
				tool.token = token
				if err := tool.do(ctx, "GET", "/scim/v1/Sync", nil, nil); (err == nil) != (i == 1) {
					return fmt.Errorf("token %d signs in: %v", i+1, err)
				}
			}
			if err := admin.DeleteSyncToken(ctx, ipa); err != nil {
				return err
			}
			if err := tokens(0); err != nil {
				return err
			}
			if err := admin.ForceSyncRefresh(ctx, ipa); err != nil {
				return fmt.Errorf("force refresh: %w", err)
			}
			for name, end := range map[string]func(*Client) error{
				"finalise":  func(who *Client) error { return who.FinaliseSync(ctx, ipa) },
				"terminate": func(who *Client) error { return who.TerminateSync(ctx, ipa) },
			} {
				if ipa == "" {
					if err := make(); err != nil {
						return err
					}
				}
				if err := end(c); !NeedsWrite(err) {
					return fmt.Errorf("idm_admin %s: want a refusal, got %v", name, err)
				}
				if err := end(admin); err != nil {
					return fmt.Errorf("%s: %w", name, err)
				}
				if all, err := admin.SyncAccounts(ctx); err != nil || len(all) != 0 {
					return fmt.Errorf("after %s: %d left: %w", name, len(all), err)
				}
				ipa = ""
			}
			return nil
		}},
		{"applications", func() error {
			if err := c.NewApplication(ctx, "mailapp", "Mail", "team"); err != nil {
				return err
			}
			id, err := find(c.Applications, "name", "mailapp")
			if err != nil {
				return err
			}
			// Changed and undone the way of a service account, by uuid and SPN.
			groups, err := c.Attr(ctx, ServiceAccount, id, LinkedGroup)
			if err != nil || len(groups) != 1 {
				return fmt.Errorf("linked group %q: %w", groups, err)
			}
			if err := c.Create(ctx, Group, Attrs{"name": {"mailers"}}); err != nil {
				return err
			}
			mailers, err := find(c.Groups, "name", "mailers")
			if err != nil {
				return err
			}
			spn, err := c.Attr(ctx, Group, mailers, "spn")
			if err != nil || len(spn) != 1 {
				return fmt.Errorf("spn %q: %w", spn, err)
			}
			if err := c.Patch(ctx, ServiceAccount, id, Attrs{"name": {"postapp"}, "displayname": {"Post"}, LinkedGroup: {spn[0]}}); err != nil {
				return err
			}
			if err := errors.Join(holds(c.Applications, "postapp", "displayname", "Post"),
				holds(c.Applications, "postapp", LinkedGroup, spn[0])); err != nil {
				return err
			}
			if err := c.SetAttr(ctx, ServiceAccount, id, LinkedGroup, groups...); err != nil {
				return fmt.Errorf("restore group: %w", err)
			}
			if all, err := admin.Applications(ctx); err != nil || len(all) != 0 {
				return fmt.Errorf("admin lists %d: %w", len(all), err)
			}
			if err := c.Delete(ctx, ServiceAccount, id); err != nil {
				return err
			}
			if err := admin.Revive(ctx, id); err != nil {
				return fmt.Errorf("revive: %w", err)
			}
			team, err := c.Attr(ctx, Group, team, "spn")
			if err != nil {
				return err
			}
			if err := holds(c.Applications, "postapp", LinkedGroup, team...); err != nil {
				return fmt.Errorf("after revive: %w", err)
			}
			return c.Delete(ctx, ServiceAccount, id)
		}},
		// Last: revoking a domain key can end the sessions used above.
		{"raw entries", func() error {
			filter := `{"eq":["name","rawgroup"]}`
			for _, s := range []struct{ op, body, want string }{
				{RawCreate, `{"entries":[{"attrs":{"class":["group"],"name":["rawgroup"]}}]}`, ""},
				{RawModify, `{"filter":` + filter + `,"modlist":{"mods":[{"present":["description","raw"]}]}}`, ""},
				{RawSearch, `{"filter":` + filter + `}`, `"description":["raw"]`},
				{RawDelete, `{"filter":` + filter + `}`, ""},
				{RawSearch, `{"filter":` + filter + `}`, `"entries":[]`},
			} {
				out, err := c.Raw(ctx, s.op, json.RawMessage(s.body))
				if err != nil {
					return fmt.Errorf("%s: %w", s.op, err)
				}
				if !strings.Contains(string(out), s.want) {
					return fmt.Errorf("%s: %s, want %s", s.op, out, s.want)
				}
			}
			return nil
		}},
		{"API description", func() error {
			out, err := c.APIDescription(ctx)
			if err == nil && !strings.Contains(string(out), `"openapi"`) {
				err = fmt.Errorf("not OpenAPI: %.200s", out)
			}
			return err
		}},
		{"domain settings", func() error {
			if _, visible, err := c.Domain(ctx); err != nil && !is404(err) || visible {
				return fmt.Errorf("idm_admin: visible %v: %w", visible, err)
			}
			domain := func() (Entry, error) {
				e, visible, err := admin.Domain(ctx)
				if err == nil && !visible {
					err = errors.New("admin cannot see the domain")
				}
				return e, err
			}
			for attr, v := range map[string]string{
				DomainDisplayName: "Compat", DomainLDAPBaseDN: "dc=compat,dc=example,dc=com", LDAPMaxAttrs: "32",
				DomainRecovery: "true", DomainEasterEggs: "true", LDAPUnixBind: "false",
			} {
				err := admin.SetDomainAttr(ctx, attr, v)
				// 1.8 does not let admin change the easter eggs.
				if err != nil && (strings.Contains(err.Error(), "invalidattributename") || attr == DomainEasterEggs && NeedsWrite(err)) {
					t.Logf("no %s on this release", attr)
					continue
				}
				if err != nil {
					return fmt.Errorf("set %s: %w", attr, err)
				}
				if e, err := domain(); err != nil || e.Get(attr) != v {
					return fmt.Errorf("%s reads %q: %w", attr, e.Get(attr), err)
				}
				if err := admin.SetDomainAttr(ctx, attr); err != nil {
					return fmt.Errorf("clear %s: %w", attr, err)
				}
				if e, err := domain(); err != nil || e.Get(attr) == v {
					return fmt.Errorf("%s still set: %w", attr, err)
				}
			}
			var b bytes.Buffer
			if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 8, 8))); err != nil {
				return err
			}
			if err := admin.SetDomainImage(ctx, "logo.png", b.Bytes()); err != nil {
				return fmt.Errorf("image: %w", err)
			}
			if e, err := domain(); err != nil || e.Get("image") == "" {
				return fmt.Errorf("image not shown: %w", err)
			}
			if err := admin.DeleteDomainImage(ctx); err != nil {
				return fmt.Errorf("delete image: %w", err)
			}
			if e, err := domain(); err != nil || e.Get("image") != "" {
				return fmt.Errorf("image still shown: %w", err)
			}
			e, err := domain()
			if err != nil {
				return err
			}
			for _, v := range e.Attrs["key_internal_data"] {
				if id, rest, ok := strings.Cut(v, ":"); ok && strings.HasPrefix(strings.TrimSpace(rest), "valid jws_es256") {
					if err := admin.RevokeDomainKey(ctx, id); err != nil {
						return fmt.Errorf("revoke: %w", err)
					}
					return nil
				}
			}
			return fmt.Errorf("no signing key in %q", e.Attrs["key_internal_data"])
		}},
	}
	for _, s := range steps {
		if err := s.do(); err != nil {
			t.Fatalf("%s: %v", s.name, err)
		}
		t.Log("ok", s.name)
	}
}

func is404(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Status == 404
}

// testCAList is a list of one made-up maker of security keys.
func testCAList() (string, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return "", err
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Example key CA", Organization: []string{"Example"}},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return "", err
	}
	sum, enc := sha256.Sum256(der), base64.RawURLEncoding
	return fmt.Sprintf(`{"cas":{%q:{"ca":%q,"aaguids":{"00000000-0000-0000-0000-000000000001":{"en":"Example","localised":{}}},"blanket_allow":false}}}`,
		enc.EncodeToString(sum[:]), enc.EncodeToString(der)), nil
}
