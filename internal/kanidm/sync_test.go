package kanidm

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSync(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name       string
		status     int
		reply      string
		call       func(c *Client) (string, error)
		want, got  string
		needsWrite bool
		fails      bool
	}{
		{name: "list", reply: `[{"attrs":{"name":["ipa"]}}]`, call: func(c *Client) (string, error) {
			all, err := c.SyncAccounts(ctx)
			if len(all) != 1 {
				return "", err
			}
			return all[0].Get("name"), err
		}, want: `GET /v1/sync_account `, got: "ipa"},
		{name: "create", reply: `null`, call: func(c *Client) (string, error) {
			return "", c.Create(ctx, SyncAccount, Attrs{"name": {"ipa"}})
		}, want: `POST /v1/sync_account {"attrs":{"name":["ipa"]}}`},
		{name: "token", reply: `"tok"`, call: func(c *Client) (string, error) {
			return c.NewSyncToken(ctx, "u1", "main")
		}, want: `DELETE /v1/sync_account/u1/_sync_token POST /v1/sync_account/u1/_sync_token "main"`, got: "tok"},
		{name: "destroy token", reply: `null`, call: func(c *Client) (string, error) {
			return "", c.DeleteSyncToken(ctx, "u1")
		}, want: `DELETE /v1/sync_account/u1/_sync_token `},
		{name: "yield", reply: `null`, call: func(c *Client) (string, error) {
			return "", c.SetSyncYield(ctx, "u1", []string{"mail"})
		}, want: `PUT /v1/sync_account/u1/_attr/sync_yield_authority ["mail"]`},
		{name: "yield nothing", reply: `null`, call: func(c *Client) (string, error) {
			return "", c.SetSyncYield(ctx, "u1", nil)
		}, want: `PUT /v1/sync_account/u1/_attr/sync_yield_authority []`},
		{name: "finalise", reply: `null`, call: func(c *Client) (string, error) {
			return "", c.FinaliseSync(ctx, "u1")
		}, want: `GET /v1/sync_account/u1/_finalise `},
		{name: "terminate refused", status: 500, reply: `"notauthorised"`, call: func(c *Client) (string, error) {
			return "", c.TerminateSync(ctx, "u1")
		}, want: `GET /v1/sync_account/u1/_terminate `, needsWrite: true, fails: true},
		{name: "terminate broken", status: 500, reply: `"backend"`, call: func(c *Client) (string, error) {
			return "", c.TerminateSync(ctx, "u1")
		}, want: `GET /v1/sync_account/u1/_terminate `, fails: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var sent string
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b, _ := io.ReadAll(r.Body)
				sent += r.Method + " " + r.URL.Path + " " + string(b)
				if tc.status != 0 {
					w.WriteHeader(tc.status)
				}
				w.Write([]byte(tc.reply))
			}))
			defer srv.Close()
			c, err := New(Options{BaseURL: srv.URL, Token: "t", Insecure: true})
			if err != nil {
				t.Fatal(err)
			}
			got, err := tc.call(c)
			if (err != nil) != tc.fails || NeedsWrite(err) != tc.needsWrite {
				t.Errorf("error %v (needs write %v)", err, NeedsWrite(err))
			}
			if sent != tc.want {
				t.Errorf("sent %q, want %q", sent, tc.want)
			}
			if got != tc.got {
				t.Errorf("got %q, want %q", got, tc.got)
			}
		})
	}
}
