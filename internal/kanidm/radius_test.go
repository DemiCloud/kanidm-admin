package kanidm

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRadiusSecret(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name   string
		do     func(*Client) (string, error)
		reply  string
		status int
		want   string // the secret
		sent   string
		write  bool // the error asks for write mode
	}{
		{"set", func(c *Client) (string, error) { return c.RadiusSecret(ctx, "u1") },
			`"example"`, 200, "example", "GET /v1/person/u1/_radius", false},
		{"none", func(c *Client) (string, error) { return c.RadiusSecret(ctx, "u1") },
			`null`, 200, "", "GET /v1/person/u1/_radius", false},
		{"generate", func(c *Client) (string, error) { return c.NewRadiusSecret(ctx, "u1") },
			`"example"`, 200, "example", "POST /v1/person/u1/_radius", false},
		{"read only", func(c *Client) (string, error) { return c.NewRadiusSecret(ctx, "u1") },
			`"accessdenied"`, 403, "", "POST /v1/person/u1/_radius", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var sent string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				sent = r.Method + " " + r.URL.EscapedPath()
				w.WriteHeader(tt.status)
				io.WriteString(w, tt.reply)
			}))
			defer srv.Close()
			c, err := New(Options{BaseURL: srv.URL, Token: "t"})
			if err != nil {
				t.Fatal(err)
			}
			got, err := tt.do(c)
			if NeedsWrite(err) != tt.write || (err != nil) != (tt.status != 200) {
				t.Fatalf("err = %v", err)
			}
			if got != tt.want || sent != tt.sent {
				t.Errorf("got %q after %q, want %q after %q", got, sent, tt.want, tt.sent)
			}
		})
	}
}
