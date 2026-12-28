package kanidm

import (
	"errors"
	"net/http"
	"slices"
	"strings"
)

// ErrUnknown marks a failed write that the server may have applied: it may have
// received the request, but no definite answer came back. Test with errors.Is.
var ErrUnknown = errors.New("kanidm: no answer; the change may have been applied")

type unknownError struct{ err error }

func (e unknownError) Error() string   { return e.err.Error() }
func (e unknownError) Unwrap() []error { return []error{e.err, ErrUnknown} }

// unknown marks err with ErrUnknown if it is the failure of a write.
func unknown(write bool, err error) error {
	if !write {
		return err
	}
	return unknownError{err}
}

// answer is the error for a non-2xx answer: a 5xx leaves a write unknown.
func answer(write bool, status int, body []byte) error {
	return unknown(write && status >= 500, &Error{Status: status, Body: strings.TrimSpace(string(body))})
}

// writes reports whether a request changes something. KanIDM makes some changes
// on a GET, and reads with a POST.
func writes(method, path string) bool {
	seg := strings.Split(strings.Trim(path, "/"), "/")
	last := seg[len(seg)-1]
	switch method {
	case http.MethodGet:
		if i := slices.Index(seg, "_credential"); i >= 0 && i+1 < len(seg) {
			return seg[i+1] == "_generate" || seg[i+1] == "_update_intent"
		}
		return last == "_finalise" || last == "_terminate" || last == "_send_test"
	case http.MethodPost:
		switch path {
		// A login, a search, and a credential session before its commit.
		case "/v1/auth", "/v1/raw/search", "/v1/credential/_update", "/v1/credential/_cancel":
			return false
		}
	}
	return true
}
