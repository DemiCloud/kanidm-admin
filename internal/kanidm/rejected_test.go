package kanidm

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"
)

func TestRejected(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"unauthorized", &Error{Status: http.StatusUnauthorized}, true},
		{"wrapped", fmt.Errorf("self: %w", &Error{Status: http.StatusUnauthorized}), true},
		{"forbidden", &Error{Status: http.StatusForbidden}, false},
		{"server error", &Error{Status: http.StatusBadGateway}, false},
		{"timeout", context.DeadlineExceeded, false},
		{"network", errors.New("connection refused"), false},
		{"none", nil, false},
	}
	for _, tt := range tests {
		if got := Rejected(tt.err); got != tt.want {
			t.Errorf("%s: Rejected = %v, want %v", tt.name, got, tt.want)
		}
	}
}
