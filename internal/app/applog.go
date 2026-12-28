package app

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/DemiCloud/DemiBase/secret"
	"github.com/DemiCloud/kanidm-admin/internal/kanidm"
)

// The application's own log: writes, sign-ins and errors. Nothing of a request
// or an answer but its method, path, status and a code from a fixed set goes
// in. See docs/dev/decisions.md.

const (
	logFile  = "log.bin"
	logKey   = "events"
	logLimit = 1000
	errorCap = 300

	outcomeOK      = "ok"
	outcomeFailed  = "failed"
	outcomeUnknown = "unknown" // a write that may have been applied
	outcomeRefused = "refused"
)

type logEvent struct {
	Time          time.Time `json:"time"`
	Level         string    `json:"level"` // info, warn or error
	Cluster       string    `json:"cluster,omitempty"`
	Account       string    `json:"account,omitempty"`
	Operation     string    `json:"operation,omitempty"`
	Name          string    `json:"name,omitempty"`
	UUID          string    `json:"uuid,omitempty"`
	Method        string    `json:"method,omitempty"`
	Path          string    `json:"path,omitempty"`
	Status        int       `json:"status,omitempty"`
	Outcome       string    `json:"outcome"`
	Error         string    `json:"error,omitempty"`
	DurationMS    int64     `json:"duration_ms,omitempty"`
	AppVersion    string    `json:"app_version,omitempty"`
	ServerVersion string    `json:"server_version,omitempty"`

	seq uint64 // identifies the row on screen
}

type logStorage int

const (
	logOpening logStorage = iota // or never started
	logKept                      // encrypted on disk
	logMemory                    // no keyring
	logNoDir                     // no state directory given
	logUnsaved                   // the last save failed
)

// appLog holds the newest logLimit events and keeps them, encrypted, on a
// goroutine of its own. The zero value is a log in memory.
type appLog struct {
	mu      sync.Mutex
	events  []logEvent        // oldest first
	names   map[string]string // entry names by uuid
	seq     uint64
	version int // bumped by every change
	dirty   bool
	cleared bool // what is on disk is no longer wanted
	storage logStorage
	store   secretStore
	path    string // of the saved log, "" if there is none
	wake    chan struct{}
	ready   chan struct{} // closed once the file is read
	changed func()        // called after a change, on any goroutine

	saving sync.Mutex
}

// start reads the saved log in dir and keeps it up to date from then on. With
// no dir or no keyring the log stays in memory: it is never written in plain.
func (l *appLog) start(dir string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if dir == "" {
		l.storage = logNoDir
		return
	}
	open := openKeyring
	path := filepath.Join(dir, logFile)
	l.path = path
	l.wake, l.ready = make(chan struct{}, 1), make(chan struct{})
	wake, ready := l.wake, l.ready
	go func() {
		store, err := open(path)
		var saved []logEvent
		unreadable := false
		if err == nil {
			// A file that cannot be read is replaced.
			data, ok, getErr := store.Get(logKey)
			switch {
			case errors.Is(getErr, secret.ErrUnreadable):
				unreadable = true
			case getErr == nil && ok && json.Unmarshal(data, &saved) != nil:
				saved, unreadable = nil, true
			}
		}
		l.mu.Lock()
		if err != nil {
			l.storage = logMemory
		} else {
			l.storage, l.store = logKept, store
			if !l.cleared {
				for i := range saved {
					l.seq++
					saved[i].seq = l.seq
				}
				l.events = trim(append(saved, l.events...))
				l.version++
			}
		}
		l.mu.Unlock()
		if unreadable {
			l.add(logEvent{Level: "warn", Operation: "Load log", Outcome: outcomeFailed,
				Error: "saved log could not be read and was discarded"})
		}
		close(ready)
		l.notify()
		if err != nil {
			return
		}
		for {
			l.save()
			<-wake
		}
	}()
}

func trim(e []logEvent) []logEvent {
	return slices.Clone(e[max(0, len(e)-logLimit):])
}

func (l *appLog) save() {
	l.saving.Lock()
	defer l.saving.Unlock()
	l.mu.Lock()
	store, dirty := l.store, l.dirty
	events := slices.Clone(l.events)
	l.dirty = false
	l.mu.Unlock()
	if store == nil || !dirty {
		return
	}
	data, err := json.Marshal(events)
	if err != nil {
		return
	}
	err = store.Set(logKey, data)
	l.mu.Lock()
	storage := logKept
	if err != nil {
		storage = logUnsaved
		l.dirty = true // tried again with the next event
	}
	changed := l.storage != storage
	l.storage = storage
	l.mu.Unlock()
	if changed {
		l.notify()
	}
}

// flushWait bounds how long exit waits for a keyring that is still opening, as
// one may be at an unlock prompt.
const flushWait = 5 * time.Second

// flush writes what is pending.
func (l *appLog) flush() {
	l.mu.Lock()
	ready := l.ready
	l.mu.Unlock()
	if ready == nil {
		return
	}
	select {
	case <-ready:
		l.save()
	case <-time.After(flushWait):
	}
}

// touched marks a change. Caller holds l.mu.
func (l *appLog) touched() {
	l.version++
	l.dirty = true
	select {
	case l.wake <- struct{}{}:
	default:
	}
}

func (l *appLog) notify() {
	if l.changed != nil {
		l.changed()
	}
}

func (l *appLog) add(e logEvent) {
	l.mu.Lock()
	if e.Time.IsZero() {
		e.Time = time.Now().Truncate(time.Millisecond)
	}
	if e.Name == "" {
		e.Name = l.names[e.UUID]
	}
	e.Error = capped(e.Error)
	l.seq++
	e.seq = l.seq
	l.events = append(l.events, e)
	if len(l.events) > logLimit {
		l.events = l.events[len(l.events)-logLimit:]
	}
	l.touched()
	l.mu.Unlock()
	l.notify()
}

// clear empties the log and deletes the saved one, which without a keyring or
// after a failed save would otherwise return at a later start.
func (l *appLog) clear() error {
	l.saving.Lock()
	defer l.saving.Unlock()
	l.mu.Lock()
	var err error
	if l.path != "" {
		if err = os.Remove(l.path); errors.Is(err, fs.ErrNotExist) {
			err = nil
		}
	}
	l.events, l.cleared = nil, true
	l.touched()
	l.mu.Unlock()
	l.notify()
	return err
}

// newest is a copy of the events, newest first.
func (l *appLog) newest() []logEvent {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := slices.Clone(l.events)
	slices.Reverse(out)
	return out
}

func (l *appLog) state() (version int, storage logStorage) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.version, l.storage
}

// learn remembers the names of entries, to name what a path gives only by uuid.
func (l *appLog) learn(entries []kanidm.Entry) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.names == nil {
		l.names = map[string]string{}
	}
	for _, e := range entries {
		if id, name := e.Get("uuid"), e.Get("name"); id != "" && name != "" {
			l.names[id] = name
		}
	}
}

// operation names the requests made under a context for the log.
type operation struct {
	name   string
	logged atomic.Bool // a failure of it is in the log
}

type operationKey struct{}

var versionPattern = regexp.MustCompile(`^[0-9A-Za-z.+-]{1,40}$`)

// base is an event with the session it happened in, as far as that still is
// the current one.
func (r *Root) base(cluster string, epoch int) logEvent {
	e := logEvent{Cluster: cluster, AppVersion: r.Version}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.epoch == epoch {
		e.Account = r.who
		if versionPattern.MatchString(r.ver) {
			e.ServerVersion = r.ver
		}
	}
	return e
}

func (e *logEvent) result(err error) {
	if err == nil {
		e.Level, e.Outcome = "info", outcomeOK
		return
	}
	var status int
	e.Error, status, e.Outcome = describe(err)
	if status != 0 {
		e.Status = status
	}
	e.Level = "error"
	if e.Outcome == outcomeRefused {
		e.Level = "warn"
	}
}

// observer logs the writes and failed requests of one connection.
func (r *Root) observer(cluster string, epoch int) func(context.Context, kanidm.Exchange) {
	return func(ctx context.Context, x kanidm.Exchange) {
		// Sign-ins and sign-outs have events of their own.
		if x.Path == "/v1/auth" || x.Path == "/v1/logout" || !x.Write && errors.Is(x.Err, context.Canceled) {
			return
		}
		e := r.base(cluster, epoch)
		if op, ok := ctx.Value(operationKey{}).(*operation); ok {
			e.Operation = op.name
			if x.Err != nil {
				op.logged.Store(true)
			}
		} else if x.Write {
			e.Operation = "Change"
		} else {
			e.Operation = "Load"
		}
		e.Method, e.Path = x.Method, cleanPath(x.Path)
		e.Name, e.UUID = object(x.Path)
		e.Status, e.DurationMS = x.Status, x.Took.Milliseconds()
		e.result(x.Err)
		r.log.add(e)
	}
}

// logFailure records an operation that failed outside a request.
func (r *Root) logFailure(cluster string, epoch int, what string, took time.Duration, err error) {
	e := r.base(cluster, epoch)
	e.Operation, e.DurationMS = what, took.Milliseconds()
	e.result(err)
	r.log.add(e)
}

var accountPattern = regexp.MustCompile(`^\S{1,128}$`)

func (r *Root) logSignIn(cluster string, epoch int, user string, privileged bool, took time.Duration, err error) {
	if errors.Is(err, context.Canceled) {
		return
	}
	e := r.base(cluster, epoch)
	e.Operation, e.Account, e.DurationMS = "Sign in", "", took.Milliseconds()
	if privileged {
		e.Operation = "Enter write mode"
	}
	// A name the server did not accept may be a password typed in the wrong
	// field.
	var start *startError
	if !errors.As(err, &start) && accountPattern.MatchString(user) {
		e.Account = user
	}
	e.result(err)
	r.log.add(e)
}

func (r *Root) logSignOut(cluster, who, ver string, errs []error) {
	e := logEvent{Cluster: cluster, Account: who, Operation: "Sign out", AppVersion: r.Version}
	if versionPattern.MatchString(ver) {
		e.ServerVersion = ver
	}
	var first error
	if len(errs) > 0 {
		first = errs[0]
	}
	e.result(first)
	r.log.add(e)
}

// safeError is a failure whose message is fixed text of this program.
type safeError string

func (e safeError) Error() string { return string(e) }

// deniedError is the server's reason for refusing a credential.
type deniedError string

func (e deniedError) Error() string { return string(e) }

// startError is a sign-in the server would not begin.
type startError struct{ err error }

func (e *startError) Error() string { return e.err.Error() }
func (e *startError) Unwrap() error { return e.err }

// codePattern is what the server's error codes look like. Anything else in an
// answer may repeat what was sent, and is left out.
var codePattern = regexp.MustCompile(`^[a-z_]{1,40}$`)

func serverCode(body string) string {
	var name string
	var object map[string]json.RawMessage
	switch {
	case json.Unmarshal([]byte(body), &name) == nil:
	case json.Unmarshal([]byte(body), &object) == nil && len(object) == 1:
		for k := range object {
			name = k
		}
	}
	if !codePattern.MatchString(name) {
		return ""
	}
	return name
}

// cause says what went wrong in words of this program only: no message of err
// is copied, as it can quote a URL, a path, a header or what was typed.
func cause(err error) string {
	var (
		e        *kanidm.Error
		safe     safeError
		denied   deniedError
		hostname x509.HostnameError
		invalid  x509.CertificateInvalidError
		dns      *net.DNSError
		timeout  net.Error
		op       *net.OpError
		file     *fs.PathError
		syntax   *json.SyntaxError
		mistyped *json.UnmarshalTypeError
		address  *url.Error
	)
	switch {
	case errors.As(err, &e):
		text := "HTTP " + strconv.Itoa(e.Status)
		if e.Status/100 == 3 {
			return text + ": redirect not followed"
		}
		if code := serverCode(e.Body); code != "" {
			text += ": " + code
		}
		return text
	case errors.As(err, &safe):
		return string(safe)
	case errors.As(err, &denied):
		return "sign-in denied"
	case errors.As(err, &hostname):
		return "certificate is for another name"
	case errors.As(err, &invalid) && invalid.Reason == x509.Expired:
		return "certificate expired or not yet valid"
	case kanidm.IsCertificateError(err):
		return "certificate not trusted"
	case errors.As(err, &dns):
		return "server name not found"
	case errors.Is(err, syscall.ECONNREFUSED):
		return "connection refused"
	case errors.As(err, &file):
		var errno syscall.Errno
		if errors.As(err, &errno) {
			return "file error: " + errno.Error()
		}
		return "file error"
	case errors.As(err, &timeout) && timeout.Timeout():
		return "timed out"
	case errors.As(err, &op):
		return "network error"
	case errors.Is(err, context.Canceled):
		return "cancelled"
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return "connection closed"
	case errors.As(err, &syntax), errors.As(err, &mistyped):
		return "unreadable answer"
	case errors.Is(err, errChangedSince):
		return errChangedSince.Error()
	case errors.Is(err, errClientGone):
		return errClientGone.Error()
	case errors.As(err, &address):
		return "request failed"
	}
	return "failed"
}

// advice is what to do about err, where that is known.
func advice(err error) string {
	var (
		e   *kanidm.Error
		op  *net.OpError
		dns *net.DNSError
		to  net.Error
	)
	switch {
	case errors.As(err, &e):
		switch {
		case e.Status == http.StatusUnauthorized:
			return "Sign in again."
		case e.Status == http.StatusForbidden:
			return "Needs write mode, or an account with the privilege."
		case e.Status/100 == 3:
			return "Check the server URL."
		}
	case kanidm.IsCertificateError(err):
		return "Check the server certificate, or the cluster's CA file."
	case errors.As(err, &dns), errors.As(err, &op), errors.As(err, &to) && to.Timeout():
		return "Check the server URL and your network."
	}
	return ""
}

// withAdvice is msg with the advice for err under it.
func withAdvice(msg string, err error) string {
	if a := advice(err); a != "" {
		return msg + "\n" + a
	}
	return msg
}

// describe is err as the log records it.
func describe(err error) (text string, status int, outcome string) {
	text, outcome = cause(err), outcomeFailed
	if a := advice(err); a != "" {
		text += ". " + a
	}
	var e *kanidm.Error
	var denied deniedError
	var safe safeError
	if errors.As(err, &e) {
		status = e.Status
		if status/100 == 4 {
			outcome = outcomeRefused
		}
	}
	if errors.As(err, &denied) || errors.As(err, &safe) {
		outcome = outcomeRefused
	}
	if errors.Is(err, kanidm.ErrUnknown) {
		outcome = outcomeUnknown
	}
	return text, status, outcome
}

func capped(s string) string {
	if r := []rune(s); len(r) > errorCap {
		return string(r[:errorCap])
	}
	return s
}

// pathKinds are the segments an entry's id or name follows.
var pathKinds = []string{"person", "service_account", "group", "oauth2", "recycle_bin",
	"sync_account", "account", "openid", "Application", "Feature", "Message"}

// idLiterals follow a kind without being an id.
var idLiterals = []string{"_basic", "_public", "openid"}

var (
	segmentPattern = regexp.MustCompile(`^[A-Za-z0-9._~%@:+!$'()*,;=&-]{0,128}$`)
	uuidPattern    = regexp.MustCompile(`^[0-9a-fA-F]{8}(-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}$`)
	// jwtPattern is what a session or API token looks like.
	jwtPattern = regexp.MustCompile(`^eyJ|^[A-Za-z0-9_-]{16,}\.[A-Za-z0-9_-]{16,}\.`)
)

func isID(seg []string, i int) bool {
	return i > 0 && slices.Contains(pathKinds, seg[i-1]) && !slices.Contains(idLiterals, seg[i])
}

// cleanPath is path without a query and without segments that hold what a user
// typed freely or what looks like a token.
func cleanPath(path string) string {
	path, _, _ = strings.Cut(path, "?")
	path, _, _ = strings.Cut(path, "#")
	seg := strings.Split(path, "/")
	for i, s := range seg {
		switch {
		case i > 0 && seg[i-1] == "_ssh_pubkeys":
			seg[i] = "{tag}"
		case !segmentPattern.MatchString(s) || jwtPattern.MatchString(s):
			seg[i] = "{redacted}"
		}
	}
	return strings.Join(seg, "/")
}

// object is the entry a path is about, by name or by uuid.
func object(path string) (name, uuid string) {
	seg := strings.Split(cleanPath(path), "/")
	for i := range seg {
		if !isID(seg, i) || seg[i] == "{redacted}" {
			continue
		}
		id, err := url.PathUnescape(seg[i])
		if err != nil {
			return "", ""
		}
		if uuidPattern.MatchString(id) {
			return "", id
		}
		return id, ""
	}
	return "", ""
}

// pathLiterals are the segments of an API path that name nothing of a
// deployment.
var pathLiterals = []string{"", "v1", "scim", "person", "service_account", "group", "oauth2", "recycle_bin",
	"sync_account", "account", "domain", "system", "raw", "search", "create", "modify", "delete", "credential",
	"status", "self", "docs", "ui", "images", "openid", "Application", "Feature", "Message", "openapi.json",
	".well-known", "openid-configuration", "_attr", "_api_token", "_basic", "_public", "_basic_secret",
	"_certificate", "_claimmap", "_commit", "_cancel", "_credential", "_enable", "_finalise", "_generate",
	"_image", "_radius", "_resend", "_revive", "_scopemap", "_sup_scopemap", "_send_test", "_sent",
	"_ssh_pubkeys", "_status", "_sync_token", "_terminate", "_unix", "_update", "_update_intent",
	"_update_intent_send", "_user_auth_token"}

var attrPattern = regexp.MustCompile(`^[a-z0-9_]{1,64}$`)

// pathShape is path with everything that names something replaced, for a
// report that leaves the deployment.
func pathShape(path string) string {
	seg := strings.Split(path, "/")
	named := false // past a segment that only names follow
	for i, s := range seg {
		keep := !named && !isID(seg, i) && slices.Contains(pathLiterals, s) ||
			i > 0 && seg[i-1] == "_attr" && attrPattern.MatchString(s)
		named = named || s == "_scopemap" || s == "_sup_scopemap" || s == "_claimmap"
		if !keep {
			seg[i] = "{id}"
		}
	}
	return strings.Join(seg, "/")
}
