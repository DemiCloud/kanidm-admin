package kanidm

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"strings"
	"sync"
	"time"
)

// retryGlobal is how long a client stays on a node before trying the global
// URL again.
const retryGlobal = 30 * time.Second

// route is which URL answered last.
type route struct {
	mu    sync.Mutex
	cur   int
	since time.Time // when the global URL was last tried and failed
	cert  *Certificate
}

// Via returns the node URL requests are going to, or "" for the global URL.
func (c *Client) Via() string {
	c.route.mu.Lock()
	defer c.route.mu.Unlock()
	if c.route.cur == 0 {
		return ""
	}
	return c.urls[c.route.cur]
}

// order lists the URLs to try, best first.
func (c *Client) order(pinned bool) []int {
	c.route.mu.Lock()
	cur, since := c.route.cur, c.route.since
	c.route.mu.Unlock()
	if pinned {
		return []int{cur}
	}
	first := cur
	if cur != 0 && time.Since(since) > retryGlobal {
		first = 0
	}
	out := []int{first}
	for i := range c.urls {
		if i != first {
			out = append(out, i)
		}
	}
	return out
}

// roundTrip sends one request, moving to another node when the URL in use is
// down. A login step (it carries sessionHeader) is pinned to the URL in use. A
// write is only resent if it never reached a server, and its failure is
// ErrUnknown if it may have.
func (c *Client) roundTrip(ctx context.Context, method, path string, hdr map[string]string, body []byte) (*http.Response, error) {
	// Escaping leaves these alone, and a server or proxy would resolve them.
	for _, seg := range strings.Split(path, "/") {
		if seg == "." || seg == ".." {
			return nil, fmt.Errorf("kanidm: %q is not a valid name or id", seg)
		}
	}
	write := writes(method, path)
	order := c.order(hdr[sessionHeader] != "")
	for n, i := range order {
		var rd io.Reader
		if body != nil {
			rd = bytes.NewReader(body)
		}
		// Without a connection, TLS included, nothing was sent.
		connected := false
		traced := httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
			GotConn: func(httptrace.GotConnInfo) { connected = true },
		})
		req, err := http.NewRequestWithContext(traced, method, c.urls[i]+path, rd)
		if err != nil {
			return nil, err
		}
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if c.token != "" {
			req.Header.Set("Authorization", "Bearer "+c.token)
		}
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		resp, err := c.http.Do(req)
		last := n == len(order)-1
		var op *net.OpError
		switch {
		case err != nil:
			if last || ctx.Err() != nil || ((write || method != http.MethodGet) && !(errors.As(err, &op) && op.Op == "dial")) {
				return nil, unknown(write && connected, err)
			}
		case !last && method == http.MethodGet && !write && down(resp.StatusCode):
			resp.Body.Close()
		default:
			c.route.mu.Lock()
			if i != 0 && (c.route.cur == 0 || order[0] == 0) {
				c.route.since = time.Now()
			}
			c.route.cur = i
			c.route.cert = certificate(resp)
			c.route.mu.Unlock()
			if resp.StatusCode/100 == 3 {
				resp.Body.Close()
				return nil, redirected(resp)
			}
			return resp, nil
		}
	}
	return nil, errors.New("kanidm: no URL to try")
}

// redirected is the error for a redirect, which is never followed.
func redirected(resp *http.Response) error {
	to := "elsewhere"
	if u, err := resp.Location(); err == nil {
		to = u.Scheme + "://" + u.Host
	}
	return &Error{Status: resp.StatusCode, Body: "redirect to " + to + " not followed; check the server URL"}
}

func down(status int) bool {
	return status == http.StatusBadGateway || status == http.StatusServiceUnavailable || status == http.StatusGatewayTimeout
}
