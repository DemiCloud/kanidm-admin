// Package kanidm is a small client for the KanIDM REST API (/v1/...).
// It has no UI imports: the GUI and the TUI both sit on top of it.
// Endpoint list and auth flow: docs/dev/kanidm-api.md.
package kanidm

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// Options configure a Client.
type Options struct {
	BaseURL  string // https://idm.example.com
	CAPath   string // PEM bundle to trust, for a private CA; empty is the system pool
	Token    string // bearer token (user session or service-account API token)
	Insecure bool   // skip certificate verification; development only
	Timeout  time.Duration
	Nodes    []string // per-node URLs, tried when BaseURL cannot be reached
}

// Client talks to one KanIDM deployment.
type Client struct {
	urls  []string // the global URL first, then the nodes
	route *route   // shared by copies of the client
	token string
	http  *http.Client
	// observe is told how requests end; see Observe.
	observe func(context.Context, Exchange)
}

// New returns a client for opts. It does not contact the server.
func New(opts Options) (*Client, error) {
	var urls []string
	for _, raw := range append([]string{opts.BaseURL}, opts.Nodes...) {
		u, err := url.Parse(strings.TrimRight(raw, "/"))
		if err != nil || u.Scheme == "" || u.Host == "" {
			return nil, fmt.Errorf("kanidm: bad server URL %q", raw)
		}
		urls = append(urls, u.String())
	}
	tc := &tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: opts.Insecure}
	if opts.CAPath != "" {
		pem, err := os.ReadFile(opts.CAPath)
		if err != nil {
			return nil, fmt.Errorf("kanidm: read CA: %w", err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("kanidm: no certificates in %s", opts.CAPath)
		}
		tc.RootCAs = pool
	}
	to := opts.Timeout
	if to <= 0 {
		to = 15 * time.Second
	}
	return &Client{
		urls:  urls,
		route: &route{},
		token: opts.Token,
		http: &http.Client{Timeout: to, Transport: &http.Transport{
			TLSClientConfig: tc,
			Proxy:           http.ProxyFromEnvironment,
			DialContext:     (&net.Dialer{Timeout: 4 * time.Second}).DialContext,
		},
			// A redirect would take the token or a password elsewhere.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}, nil
}

// Error is a non-2xx answer from the server.
type Error struct {
	Status int
	Body   string
}

func (e *Error) Error() string {
	if e.Status == http.StatusTooManyRequests {
		return "kanidm: HTTP 429: too many requests; try again later"
	}
	return fmt.Sprintf("kanidm: HTTP %d: %s", e.Status, e.Body)
}

// A request answered 429 was not processed, so it is safe to send again. A
// server that asks for longer than maxRetryWait is not waited for.
const (
	retries      = 2
	maxRetryWait = 10 * time.Second
)

// retryAfter is how long a Retry-After header asks to wait: seconds or a date,
// one second when it says neither.
func retryAfter(v string, now time.Time) time.Duration {
	if n, err := strconv.Atoi(v); err == nil && n >= 0 {
		return time.Duration(min(n, 3600)) * time.Second
	}
	if t, err := http.ParseTime(v); err == nil {
		return max(t.Sub(now), 0)
	}
	return time.Second
}

// do sends method path with an optional JSON body and decodes a JSON answer
// into out (nil to discard).
func (c *Client) do(ctx context.Context, method, path string, in, out any) error {
	_, err := c.doH(ctx, method, path, nil, in, out)
	return err
}

// doH is do with extra request headers; it returns the response headers.
func (c *Client) doH(ctx context.Context, method, path string, hdr map[string]string, in, out any) (_ http.Header, err error) {
	start, status := time.Now(), 0
	defer func() { c.observed(ctx, method, path, start, status, err) }()
	var body []byte
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return nil, err
		}
		body = b
	}
	resp, err := c.roundTrip(ctx, method, path, hdr, body)
	for try := 0; err == nil && resp.StatusCode == http.StatusTooManyRequests && try < retries; try++ {
		wait := retryAfter(resp.Header.Get("Retry-After"), time.Now())
		if wait > maxRetryWait {
			break
		}
		resp.Body.Close()
		status = resp.StatusCode
		select {
		case <-ctx.Done():
			// Refused, so nothing was written.
			return nil, &Error{Status: status}
		case <-time.After(wait):
		}
		resp, err = c.roundTrip(ctx, method, path, hdr, body)
	}
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	status = resp.StatusCode
	write := writes(method, path)
	data, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	// A status that says no is definite, however much of the body arrived.
	if resp.StatusCode/100 != 2 {
		return resp.Header, answer(write, resp.StatusCode, data)
	}
	if err != nil {
		return nil, unknown(write, err)
	}
	if out == nil || len(data) == 0 {
		return resp.Header, nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return resp.Header, unknown(write, err)
	}
	return resp.Header, nil
}

// Origin is the web origin of the deployment, which WebAuthn signs over.
func (c *Client) Origin() string {
	u, err := url.Parse(c.urls[0])
	if err != nil {
		return ""
	}
	host := u.Host
	if u.Scheme == "https" {
		host = strings.TrimSuffix(host, ":443")
	}
	return u.Scheme + "://" + host
}

// Token returns the bearer token in use.
func (c *Client) Token() string { return c.token }

// WithToken returns a copy of c that authenticates with token.
func (c *Client) WithToken(token string) *Client {
	n := *c
	n.token = token
	return &n
}

// NeedsWrite reports whether err is a 403, which on KanIDM usually means the
// session is read-only and must re-authenticate to write.
func NeedsWrite(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Status == http.StatusForbidden
}

// Rejected reports whether err means the server no longer accepts the token,
// as opposed to the request failing for some other reason.
func Rejected(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Status == http.StatusUnauthorized
}

// Status reports whether the server answers /status (no auth needed) and the
// version it advertises, which may be empty.
func (c *Client) Status(ctx context.Context) (version string, err error) {
	var ok bool
	h, err := c.doH(ctx, http.MethodGet, "/status", nil, nil, &ok)
	version = h.Get("X-KANIDM-VERSION")
	if err != nil {
		return version, err
	}
	if !ok {
		return version, errors.New("kanidm: server reports not ready")
	}
	return version, nil
}
