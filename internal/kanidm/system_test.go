package kanidm

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

func TestSystemValues(t *testing.T) {
	tests := []struct {
		name, body string
		status     int
		want       []string
		visible    bool
		fails      bool
	}{
		{"listed", `[{"attrs":{"badlist_password":["a","b"]}}]`, 200, []string{"a", "b"}, true, false},
		{"empty list", `[{"attrs":{}}]`, 200, nil, true, false},
		{"not visible", `[]`, 200, nil, false, false},
		{"refused", `"accessdenied"`, 403, nil, false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.Path != "/v1/system" {
					t.Errorf("%s %s", r.Method, r.URL.Path)
				}
				w.WriteHeader(tt.status)
				io.WriteString(w, tt.body)
			}))
			defer srv.Close()
			c, err := New(Options{BaseURL: srv.URL, Insecure: true})
			if err != nil {
				t.Fatal(err)
			}
			got, visible, err := c.SystemValues(context.Background(), BadlistPassword)
			if (err != nil) != tt.fails || visible != tt.visible || !slices.Equal(got, tt.want) {
				t.Errorf("got %q visible %v error %v", got, visible, err)
			}
		})
	}
}

func TestSystemWrites(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name string
		do   func(c *Client) error
		want string // "" when nothing may be sent
	}{
		{"add", func(c *Client) error { return c.AddSystemValues(ctx, BadlistPassword, "a b", "c") },
			`POST /v1/system/_attr/badlist_password ["a b","c"]`},
		{"remove", func(c *Client) error { return c.RemoveSystemValues(ctx, DeniedName, "bob") },
			`DELETE /v1/system/_attr/denied_name ["bob"]`},
		{"add nothing", func(c *Client) error { return c.AddSystemValues(ctx, BadlistPassword) }, ""},
		{"remove nothing", func(c *Client) error { return c.RemoveSystemValues(ctx, BadlistPassword) }, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ""
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b, _ := io.ReadAll(r.Body)
				got = r.Method + " " + r.URL.Path + " " + string(b)
			}))
			defer srv.Close()
			c, err := New(Options{BaseURL: srv.URL, Insecure: true})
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
