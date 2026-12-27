package kanidm

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestResetLockout(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
		want   error
	}{
		{"reset", http.StatusOK, "null", nil},
		{"old server", http.StatusBadRequest, `{"invalidattributename":"account_softlock_expire"}`, ErrNoLockoutReset},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var sent []string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPut || r.URL.Path != "/v1/person/uuid-1/_attr/account_softlock_expire" {
					t.Errorf("%s %s", r.Method, r.URL.Path)
				}
				b, _ := io.ReadAll(r.Body)
				_ = json.Unmarshal(b, &sent)
				w.WriteHeader(tt.status)
				_, _ = io.WriteString(w, tt.body)
			}))
			defer srv.Close()
			c, err := New(Options{BaseURL: srv.URL, Token: "token"})
			if err != nil {
				t.Fatal(err)
			}
			if err := c.ResetLockout(context.Background(), "uuid-1"); !errors.Is(err, tt.want) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
			if len(sent) != 1 {
				t.Fatalf("sent %q", sent)
			}
			if at, err := time.Parse(time.RFC3339, sent[0]); err != nil || time.Since(at) > time.Minute {
				t.Errorf("sent %q, want now", sent[0])
			}
		})
	}
}
