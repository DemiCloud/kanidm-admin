package kanidm

import (
	"context"
	"errors"
	"time"
)

// Exchange is how one request ended. It carries no headers and no bodies; Err
// may quote what the server sent, so it must not be shown in a log as it is.
type Exchange struct {
	Method, Path string
	Status       int // 0 without an answer
	Write        bool
	Took         time.Duration
	Err          error
}

// Observe has fn told of every write and every failed request, on the
// goroutine that made it. Set it before the client is used; copies made by
// WithToken keep it.
func (c *Client) Observe(fn func(context.Context, Exchange)) { c.observe = fn }

// observed reports a request that ended with status and err.
func (c *Client) observed(ctx context.Context, method, path string, start time.Time, status int, err error) {
	write := writes(method, path)
	if c.observe == nil || !write && err == nil {
		return
	}
	var e *Error
	if errors.As(err, &e) {
		status = e.Status
	}
	c.observe(ctx, Exchange{Method: method, Path: path, Status: status, Write: write, Took: time.Since(start), Err: err})
}
