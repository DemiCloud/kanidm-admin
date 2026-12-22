package kanidm

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestNewRejectsBadURL(t *testing.T) {
	for _, u := range []string{"", "idm.example.com", "://x"} {
		if _, err := New(Options{BaseURL: u}); err == nil {
			t.Errorf("New(%q): want error", u)
		}
	}
}

func TestStatus(t *testing.T) {
	tests := []struct {
		name    string
		code    int
		body    string
		wantErr bool
	}{
		{"ok", 200, "true", false},
		{"not ready", 200, "false", true},
		{"server error", 503, "down", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/status" {
					t.Errorf("path = %s", r.URL.Path)
				}
				w.Header().Set("X-KANIDM-VERSION", "1.2.3")
				w.WriteHeader(tc.code)
				w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			c, err := New(Options{BaseURL: srv.URL, Insecure: true})
			if err != nil {
				t.Fatal(err)
			}
			ver, err := c.Status(context.Background())
			if ver != "1.2.3" {
				t.Errorf("version = %q", ver)
			}
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tc.wantErr)
			}
			var e *Error
			if tc.code != 200 && !errors.As(err, &e) {
				t.Errorf("want *Error, got %T", err)
			}
		})
	}
}
