package app

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/DemiCloud/kanidm-admin/internal/kanidm"
)

func TestFailedSave(t *testing.T) {
	// The dialog wraps its text, so only the start of each is looked for.
	const unsure = "No answer from"
	tests := []struct {
		name          string
		write, read   int // status of the write and of the read before it
		want, without string
	}{
		{"500", 500, 200, unsure, "HTTP 500"},
		{"400", 400, 200, "HTTP 400", unsure},
		{"failing pre-read", 200, 500, "HTTP 500", unsure},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var reads atomic.Int32
			r, s, wait := signedInSim(t, "", func(w http.ResponseWriter, q *http.Request) {
				switch {
				case q.URL.Path == "/v1/group/g" && q.Method == http.MethodPatch:
					w.WriteHeader(tt.write)
				case q.URL.Path == "/v1/group/g/_attr/name":
					w.WriteHeader(tt.read)
					w.Write([]byte("null"))
				case q.URL.Path == "/v1/person":
					reads.Add(1)
					w.Write([]byte("[]"))
				default:
					w.Write([]byte("[]"))
				}
			})
			r.write = true
			wait("the first load", func() bool { return reads.Load() > 0 })
			before := reads.Load()
			r.run("test", "Save g", true, func(ctx context.Context, c *kanidm.Client) error {
				if _, err := c.Attr(ctx, kanidm.Group, "g", "name"); err != nil && tt.read != http.StatusOK {
					return err
				}
				return c.Patch(ctx, kanidm.Group, "g", kanidm.Attrs{})
			}, nil)
			wait("the reload and the message", func() bool { return reads.Load() > before && s.Has("OK") })
			if d := s.Dump(); !strings.Contains(d, tt.want) || strings.Contains(d, tt.without) {
				t.Errorf("want %q, not %q:\n%s", tt.want, tt.without, d)
			}
		})
	}
}

func TestPartly(t *testing.T) {
	lost := errors.Join(errors.New("reset"), kanidm.ErrUnknown)
	no := errors.New("no")
	tests := []struct {
		name string
		err  error
		want string
	}{
		{"first step refused", partly(nil, []string{"a", "b"}, no), "a, b: no"},
		{"later step refused", partly([]string{"a"}, []string{"b"}, no), "saved: a\nnot confirmed: b\nno"},
		{"later step unknown", partly([]string{"a"}, []string{"b", "c"}, lost),
			"saved: a\nmay have been saved: b\nnot sent: c\n" + noAnswer},
		{"nested", partly([]string{"a"}, []string{"b", "c", "POSIX"}, partly([]string{"b"}, []string{"c"}, lost)),
			"saved: a, b\nmay have been saved: c\nnot sent: POSIX\n" + noAnswer},
	}
	for _, tt := range tests {
		if got := tt.err.Error(); got != tt.want {
			t.Errorf("%s: %q, want %q", tt.name, got, tt.want)
		}
	}
}
