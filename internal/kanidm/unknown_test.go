package kanidm

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestUnknownOutcome(t *testing.T) {
	status := func(code int, body string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(code)
			w.Write([]byte(body))
		}
	}
	// raw answers with bytes and drops the connection.
	raw := func(answer string, reset bool) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			conn, _, err := w.(http.Hijacker).Hijack()
			if err != nil {
				return
			}
			conn.Write([]byte(answer))
			if tc, ok := conn.(interface{ NetConn() net.Conn }); ok && reset {
				conn = tc.NetConn()
				conn.(*net.TCPConn).SetLinger(0)
			}
			conn.Close()
		}
	}
	slow := func(http.ResponseWriter, *http.Request) { time.Sleep(300 * time.Millisecond) }
	short := func(code string) string { return "HTTP/1.1 " + code + "\r\nContent-Length: 99\r\n\r\nnu" }

	patch := func(c *Client) error { return c.Patch(context.Background(), Group, "g", Attrs{}) }
	tests := []struct {
		name            string
		h               http.HandlerFunc
		call            func(*Client) error
		down, untrusted bool
		unknown         bool
	}{
		{name: "reset", h: raw("", true), call: patch, unknown: true},
		{name: "EOF", h: raw("", false), call: patch, unknown: true},
		{name: "timeout", h: slow, call: patch, unknown: true},
		{name: "truncated", h: raw(short("200 OK"), false), call: patch, unknown: true},
		{name: "500", h: status(500, "oops"), call: patch, unknown: true},
		{name: "502", h: status(502, ""), call: patch, unknown: true},
		{name: "bad answer", h: status(200, "{"), call: func(c *Client) error {
			_, err := c.Raw(context.Background(), "create", []byte("{}"))
			return err
		}, unknown: true},
		{name: "image upload 500", h: status(500, ""), call: func(c *Client) error {
			return c.SetImage(context.Background(), "c", "a.png", []byte("x"))
		}, unknown: true},
		{name: "write by GET", h: status(500, ""), call: func(c *Client) error {
			_, err := c.GeneratePassword(context.Background(), "s")
			return err
		}, unknown: true},
		{name: "400", h: status(400, "no"), call: patch},
		{name: "truncated 400", h: raw(short("400 Bad Request"), false), call: patch},
		{name: "dial refused", h: status(200, ""), call: patch, down: true},
		{name: "TLS refused", h: status(200, ""), call: patch, untrusted: true},
		{name: "read 500", h: status(500, ""), call: func(c *Client) error {
			_, err := c.Persons(context.Background())
			return err
		}},
		{name: "read reset", h: raw("", true), call: func(c *Client) error {
			_, err := c.Persons(context.Background())
			return err
		}},
		{name: "search by POST", h: status(500, ""), call: func(c *Client) error {
			_, err := c.Raw(context.Background(), RawSearch, []byte("{}"))
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewTLSServer(tt.h)
			defer srv.Close()
			if tt.down {
				srv.Close()
			}
			c, err := New(Options{BaseURL: srv.URL, Insecure: !tt.untrusted, Timeout: 100 * time.Millisecond})
			if err != nil {
				t.Fatal(err)
			}
			err = tt.call(c)
			if err == nil || errors.Is(err, ErrUnknown) != tt.unknown {
				t.Errorf("unknown = %v, want %v: %v", errors.Is(err, ErrUnknown), tt.unknown, err)
			}
		})
	}
}

func TestWriteByGETNotResent(t *testing.T) {
	var second atomic.Int32
	a := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(503) }))
	defer a.Close()
	b := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { second.Add(1) }))
	defer b.Close()
	c, err := New(Options{BaseURL: a.URL, Nodes: []string{b.URL}, Insecure: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.TerminateSync(context.Background(), "s"); !errors.Is(err, ErrUnknown) || second.Load() != 0 {
		t.Errorf("err %v, resent %d times", err, second.Load())
	}
}
