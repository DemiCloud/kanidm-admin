// Package app is the widget tree shared by the GUI and the TUI: DemiGlass
// draws the same View in a window or in a terminal.
package app

import (
	"context"
	"sync"
	"time"

	"github.com/DemiCloud/DemiBase/webauthn"
	"github.com/DemiCloud/DemiGlass/ui"
	"github.com/DemiCloud/kanidm-admin/internal/config"
	"github.com/DemiCloud/kanidm-admin/internal/kanidm"
)

// Connector builds a client for a cluster's global URL.
type Connector func(cl config.Cluster) (*kanidm.Client, error)

type state int

const (
	idle state = iota
	connecting
	ready
	failed
)

// Root is the application's single View: menu bar, tabs and the selected tab.
type Root struct {
	app     *ui.App
	connect Connector
	cfg     *config.Config
	menu    ui.MenuBar
	title   ui.TitleBar
	tabs    ui.Tabs

	Version  string   // shown in About
	Insecure bool     // certificates are not verified; a warning stays on screen
	assert   asserter // passkeys and security keys; nil where unsupported
	phone    asserter // passkeys on a phone, by a code it scans
	// phoneReady is nil when this computer can reach a phone.
	phoneReady func(context.Context) error
	overview   *overview
	managers   []string    // SPNs "Managed by" offers in a table cell
	pages      []*listPage // by tab; nil for the overview
	users      *listPage
	groups     *listPage
	clients    *listPage
	syncs      *listPage
	images     map[string]clientPreview // by hash; UI goroutine only

	mu     sync.Mutex
	active string // cluster name, "" when disconnected
	st     state
	msg    string
	client *kanidm.Client
	who    string // signed-in account (spn)
	write  bool   // session was authenticated for writes
	warned string // token already reported as about to expire
	ver    string // server version
	cache  *tokenCache
	log    *appLog
	logs   *logView
	gen    int // bumped after a change, so pages reload; UI goroutine only
	// epoch counts connects and disconnects: an answer asked for in an
	// earlier one is not for what is on screen. Guarded by mu.
	epoch int

	bar     ui.StatusBar
	caption string // window title as last set; UI goroutine only

	history []*change // for undo; UI goroutine only

	secret    string // copied and not yet cleared; UI goroutine only
	stopClear func()
	own       ownSaves // what saves replaced, to tell them from other admins'
	// earlier holds sessions this run replaced, such as the read-only one
	// behind write mode, by cacheKey, for signOut to end. Guarded by mu.
	earlier map[string][]string
	// outs counts sign outs, by cacheKey: what was asked for before one must
	// not show a secret or become undoable after it. UI goroutine only.
	outs map[string]int

	prefs prefs // UI goroutine only
	saved prefs // as last read or written
}

// New returns the root view; Start binds it to an app.
func New(connect Connector, cfg *config.Config) *Root {
	r := &Root{connect: connect, cfg: cfg, phone: webauthn.GetWith, phoneReady: webauthn.HybridAvailable, log: &appLog{}}
	r.prefs = r.readState()
	if webauthn.Available() {
		r.assert = webauthn.GetWith
	}
	return r
}

func (r *Root) snapshot() (name string, st state, msg string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.active, r.st, r.msg
}

// Connect makes cl the active cluster and probes it without blocking the UI.
func (r *Root) Connect(cl config.Cluster) {
	client, err := r.connect(cl)
	r.managers = nil // names of the cluster left
	r.mu.Lock()
	r.epoch++
	epoch := r.epoch
	if err == nil {
		client.Observe(r.observer(cl.Name, epoch))
	}
	r.active, r.client, r.who, r.write, r.ver = cl.Name, client, "", false, ""
	if err != nil {
		r.st, r.msg = failed, err.Error()
		r.mu.Unlock()
		// The error may quote the URL or a file path.
		r.log.add(logEvent{Level: "error", Cluster: cl.Name, Operation: "Connect", Outcome: outcomeFailed,
			Error: "bad cluster settings. Check them in Edit clusters.", AppVersion: r.Version})
		return
	}
	r.st, r.msg = connecting, ""
	r.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		ver, err := client.Status(ctx)
		r.app.Post(func() {
			r.mu.Lock()
			if r.client != client { // superseded
				r.mu.Unlock()
				return
			}
			r.ver = ver
			if err != nil {
				r.st, r.msg = failed, withAdvice(err.Error(), err)
				r.mu.Unlock()
				return
			}
			r.st, r.msg = ready, ""
			r.mu.Unlock()
			go r.resume(client, epoch)
		})
	}()
}

// connection identifies the current connect, for connection() != then.
func (r *Root) connection() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.epoch
}

// Disconnect drops the active cluster.
func (r *Root) Disconnect() {
	r.managers = nil
	r.mu.Lock()
	r.epoch++
	r.active, r.client, r.st, r.msg, r.who, r.write, r.ver = "", nil, idle, "", "", false, ""
	r.mu.Unlock()
}

func (st state) String() string {
	return [...]string{"not connected", "connecting...", "Online", "Offline"}[st]
}

func (st state) dot() ui.RGBA {
	switch st {
	case ready:
		return ui.RGBA{R: 60, G: 170, B: 80, A: 255}
	case failed:
		return ui.RGBA{R: 200, G: 60, B: 60, A: 255}
	case connecting:
		return ui.RGBA{R: 210, G: 160, B: 40, A: 255}
	}
	return ui.RGBA{}
}
