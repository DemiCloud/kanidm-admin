package kanidm

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

func TestWrites(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name string
		do   func(*Client) error
		want string // method, escaped path, body
	}{
		{"create", func(c *Client) error { return c.Create(ctx, Group, Attrs{"name": {"ops"}}) },
			`POST /v1/group {"attrs":{"name":["ops"]}}`},
		{"delete", func(c *Client) error { return c.Delete(ctx, Person, "u1") }, `DELETE /v1/person/u1 []`},
		{"purge", func(c *Client) error { return c.SetAttr(ctx, Group, "g1", "mail") }, `DELETE /v1/group/g1/_attr/mail []`},
		{"set", func(c *Client) error { return c.SetAttr(ctx, Group, "g1", "mail", "ops@example.com") },
			`PUT /v1/group/g1/_attr/mail ["ops@example.com"]`},
		{"remove member", func(c *Client) error { return c.RemoveAttr(ctx, Group, "g1", "member", "bob") },
			`DELETE /v1/group/g1/_attr/member ["bob"]`},
		{"remove nothing", func(c *Client) error { return c.RemoveAttr(ctx, Group, "g1", "member") }, ""},
		{"escaping", func(c *Client) error { return c.DeleteSSHKey(ctx, Person, "u1", "a/b") },
			`DELETE /v1/person/u1/_ssh_pubkeys/a%2Fb []`},
		{"public client", func(c *Client) error { return c.CreateOAuth2(ctx, true, Attrs{"name": {"cli"}}) },
			`POST /v1/oauth2/_public {"attrs":{"name":["cli"]}}`},
		{"scope map", func(c *Client) error { return c.SetScopeMap(ctx, "wiki", "ops", true, []string{"openid"}) },
			`POST /v1/oauth2/wiki/_sup_scopemap/ops ["openid"]`},
		{"revive", func(c *Client) error { return c.Revive(ctx, "u1") }, `POST /v1/recycle_bin/u1/_revive null`},
		{"unix group", func(c *Client) error { return c.UnixExtend(ctx, Group, "g1", nil, "") },
			`POST /v1/group/g1/_unix {"gidnumber":null}`},
		{"unix off person", func(c *Client) error { return c.UnixRemove(ctx, Person, "u1") },
			`POST /v1/raw/modify {"filter":{"eq":["uuid","u1"]},"modlist":{"mods":[{"removed":["class","posixaccount"]},` +
				`{"purged":"gidnumber"},{"purged":"loginshell"},{"purged":"unix_password"}]}}`},
		{"unix off group", func(c *Client) error { return c.UnixRemove(ctx, Group, "g1") },
			`POST /v1/raw/modify {"filter":{"eq":["uuid","g1"]},"modlist":{"mods":[{"removed":["class","posixgroup"]},{"purged":"gidnumber"}]}}`},
		{"delete radius", func(c *Client) error { return c.DeleteRadiusSecret(ctx, "u1") }, `DELETE /v1/person/u1/_radius `},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b, _ := io.ReadAll(r.Body)
				got = r.Method + " " + r.URL.EscapedPath() + " " + string(b)
			}))
			defer srv.Close()
			c, err := New(Options{BaseURL: srv.URL, Token: "t"})
			if err != nil {
				t.Fatal(err)
			}
			if err := tt.do(c); err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("sent %q, want %q", got, tt.want)
			}
		})
	}
}

func TestAuthSessions(t *testing.T) {
	ctx := context.Background()
	entry := func(state string) string {
		return `[{"account_id":"u1","session_id":"s1","state":` + state + `,"issued_at":100,"purpose":"readonly"}]`
	}
	tests := []struct {
		name, state string
		want        SessionState
		bad         bool
	}{
		{"expires", `{"expiresat":200}`, SessionState{Expiry: 200}, false},
		{"never", `"neverexpires"`, SessionState{}, false},
		{"revoked", `"revoked"`, SessionState{Revoked: true}, false},
		{"unknown name", `"paused"`, SessionState{}, true},
		{"unknown object", `{"other":1}`, SessionState{}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got []string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b, _ := io.ReadAll(r.Body)
				got = append(got, r.Method+" "+r.URL.EscapedPath()+" "+string(b))
				if r.Method == http.MethodGet {
					io.WriteString(w, entry(tt.state))
				}
			}))
			defer srv.Close()
			c, err := New(Options{BaseURL: srv.URL, Token: "t"})
			if err != nil {
				t.Fatal(err)
			}
			list, err := c.AuthSessions(ctx, "u1")
			if (err != nil) != tt.bad {
				t.Fatalf("err = %v, want error %v", err, tt.bad)
			}
			if tt.bad {
				return
			}
			want := AuthSession{SessionID: "s1", State: tt.want, Issued: 100, Purpose: "readonly"}
			if len(list) != 1 || list[0] != want {
				t.Fatalf("got %+v, want %+v", list, want)
			}
			if err := c.DeleteAuthSession(ctx, "u1", "s1"); err != nil {
				t.Fatal(err)
			}
			sent := []string{"GET /v1/account/u1/_user_auth_token ", "DELETE /v1/account/u1/_user_auth_token/s1 []"}
			if !slices.Equal(got, sent) {
				t.Errorf("sent %q, want %q", got, sent)
			}
		})
	}
}

// An account's values cannot be removed one by one: the server would purge all.
func TestRemoveAttrRefusesAccounts(t *testing.T) {
	c, err := New(Options{BaseURL: "https://idm.example.com"})
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{Person, ServiceAccount} {
		if c.RemoveAttr(context.Background(), kind, "u1", "mail", "a@example.com") == nil {
			t.Errorf("%s: no error", kind)
		}
	}
}

func TestNodeFallback(t *testing.T) {
	var hits int
	node := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits++ }))
	defer node.Close()
	down := httptest.NewServer(http.NotFoundHandler())
	down.Close() // nothing listens: the dial fails
	c, err := New(Options{BaseURL: down.URL, Nodes: []string{node.URL}, Token: "t"})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Delete(context.Background(), Group, "g1"); err != nil {
		t.Fatal(err)
	}
	if hits != 1 || c.Via() != node.URL {
		t.Errorf("hits %d via %q", hits, c.Via())
	}
}
