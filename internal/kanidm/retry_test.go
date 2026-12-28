package kanidm

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestRetryAfter(t *testing.T) {
	now := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	tests := []struct {
		header string
		want   time.Duration
	}{
		{"", time.Second},
		{"0", 0},
		{"7", 7 * time.Second},
		{"-3", time.Second},
		{"soon", time.Second},
		{"Wed, 02 Jan 2030 03:04:08 GMT", 3 * time.Second},
		{"Wed, 02 Jan 2030 03:00:00 GMT", 0},
	}
	for _, tt := range tests {
		if got := retryAfter(tt.header, now); got != tt.want {
			t.Errorf("%q: got %v, want %v", tt.header, got, tt.want)
		}
	}
}

func TestTooManyRequests(t *testing.T) {
	tests := []struct {
		name    string
		refuse  int // answers of 429 before success
		after   string
		sent    int
		refused bool
	}{
		{"once", 1, "0", 2, false},
		{"twice", 2, "0", 3, false},
		{"keeps refusing", 9, "0", 3, true},
		{"too long a wait", 9, "3600", 1, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sent := 0
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if sent++; sent <= tt.refuse {
					w.Header().Set("Retry-After", tt.after)
					w.WriteHeader(http.StatusTooManyRequests)
				}
			}))
			defer srv.Close()
			c, err := New(Options{BaseURL: srv.URL, Token: "t", Insecure: true})
			if err != nil {
				t.Fatal(err)
			}
			err = c.SetAttr(context.Background(), Group, "crew", "mail", "crew@example.com")
			var e *Error
			if refused := errors.As(err, &e) && e.Status == http.StatusTooManyRequests; refused != tt.refused || !tt.refused && err != nil {
				t.Errorf("got %v", err)
			}
			if sent != tt.sent {
				t.Errorf("sent %d times, want %d", sent, tt.sent)
			}
		})
	}
}
