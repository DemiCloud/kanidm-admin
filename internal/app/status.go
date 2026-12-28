package app

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/DemiCloud/DemiGlass/ui"
	"github.com/DemiCloud/kanidm-admin/internal/config"
	"github.com/DemiCloud/kanidm-admin/internal/kanidm"
)

// lineView is a View that draws lines of text, recomputed on every frame so
// that late answers show up in an open dialog.
type lineView func() []string

func (l lineView) Draw(c *ui.Canvas, r ui.Rect) {
	th := c.Theme()
	y := r.Y
	for _, s := range l() {
		// "Label: value" lines up in two columns; indented lines do not.
		if label, value, ok := strings.Cut(s, ": "); ok && !strings.HasPrefix(s, " ") {
			c.Text(label, r.X, y, 14, false, th.Muted)
			c.Text(value, r.X+c.Cols(100, 11), y, 14, false, th.Text)
		} else {
			c.Text(s, r.X, y, 14, false, th.Text)
		}
		y += lineHeight(c)
	}
}

func (lineView) Event(ui.Event) bool { return false }

// status opens the Status dialog and probes the cluster's nodes.
func (r *Root) status() {
	active, _, _ := r.snapshot()
	cl, ok := r.cfg.Cluster(active)
	nodes := make([]string, 0, len(cl.Nodes))
	if ok {
		for _, url := range cl.Nodes {
			nodes = append(nodes, "  "+url+": checking...")
		}
		for i, url := range cl.Nodes {
			line := &nodes[i]
			go r.probe(config.Cluster{Name: cl.Name, URL: url, CA: cl.CA}, func(p probed) {
				*line = "  " + url + ": " + nodeStatus(p.st, p.ver)
			})
		}
	}
	body := lineView(func() []string {
		lines := r.statusLines(active, time.Now())
		if len(nodes) > 0 {
			lines = append(append(lines, "Nodes:"), nodes...)
		}
		return lines
	})
	// Room for every line that can appear after opening.
	n := len(r.statusLines(active, time.Now()))
	if _, state, _ := r.snapshot(); state == connecting {
		n += 5
	}
	if len(nodes) > 0 {
		n += 1 + len(nodes)
	}
	d := &ui.Dialog{Title: "Connection status", Body: body, BodySize: ui.Size{W: 460, H: textHeight(n)}}
	d.Right = []ui.DialogButton{{Label: "OK", Default: true, Cancel: true}}
	d.Open(r.app)
}

// probe checks one node and reports on the UI goroutine.
func (r *Root) probe(node config.Cluster, done func(probed)) {
	ver := ""
	var cert *kanidm.Certificate
	client, err := r.connect(node)
	if err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		ver, err = client.Status(ctx)
		if got, ok := client.Certificate(); ok {
			cert = &got
		}
	}
	r.app.Post(func() {
		p := probed{st: ready, ver: ver, cert: cert}
		if err != nil {
			p.st = failed
			if kanidm.IsCertificateError(err) {
				p.refused = err.Error()
			}
		}
		done(p)
	})
}

// probed is what asking a server for its status told.
type probed struct {
	st      state
	ver     string
	cert    *kanidm.Certificate // nil without an answer
	refused string              // why its certificate was not accepted
}

// nodeStatus is a node's probe result as words.
func nodeStatus(st state, ver string) string {
	if ver != "" {
		return st.String() + " (" + versionLabel(ver) + ")"
	}
	return st.String()
}

// statusLines describes the active cluster and session as of now.
func (r *Root) statusLines(active string, now time.Time) []string {
	name, st, msg := r.snapshot()
	if active == "" || name != active {
		return []string{"Not connected"}
	}
	lines := []string{"Cluster: " + name}
	if cl, ok := r.cfg.Cluster(name); ok && cl.Environment != "" {
		lines = append(lines, "Environment: "+cl.Environment)
	}
	lines = append(lines, "Server: "+st.String())
	if msg != "" {
		lines = append(lines, msg)
	}
	r.mu.Lock()
	who, write, ver, client := r.who, r.write, r.ver, r.client
	r.mu.Unlock()
	if ver != "" {
		lines = append(lines, "Version: "+versionLabel(ver))
	}
	if who != "" {
		lines = append(lines, "Signed in: "+who)
		s, ok := kanidm.ParseSession(client.Token())
		lines = append(lines, sessionLines(s, ok, write, now)...)
	}
	if cl, ok := r.cfg.Cluster(name); ok {
		lines = append(lines, "URL: "+cl.URL)
	}
	if client != nil {
		if cert, ok := client.Certificate(); ok {
			check := "verified"
			if !cert.Verified {
				check = "not verified"
			}
			lines = append(lines, "Certificate: "+check+", expires "+cert.Expires.Local().Format("2006-01-02"))
		}
	}
	if client != nil {
		via := client.Via()
		if via == "" {
			via = "global URL"
		}
		lines = append(lines, "Answering: "+via)
	}
	return lines
}

// sessionLines reports access mode and expiry. write is what was asked for at
// sign-in, used only when the token cannot be read.
func sessionLines(s kanidm.Session, ok, write bool, now time.Time) []string {
	if !ok {
		if write {
			return []string{"Access: write"}
		}
		return []string{"Access: read-only"}
	}
	access := "Access: read-only"
	if s.CanWrite(now) {
		access = "Access: write until " + until(s.WriteUntil, now)
	}
	expiry := "Session: no expiry"
	if !s.Expiry.IsZero() {
		if now.Before(s.Expiry) {
			expiry = "Session: expires " + until(s.Expiry, now)
		} else {
			expiry = "Session: expired"
		}
	}
	return []string{access, expiry}
}

// until formats a future time as local clock time, with the date if that is not
// today, and the time left.
func until(t, now time.Time) string {
	at, today := t.Local(), now.Local()
	layout := "15:04"
	if at.YearDay() != today.YearDay() || at.Year() != today.Year() {
		layout = "2006-01-02 15:04"
	}
	left := int(t.Sub(now).Minutes())
	if left < 60 {
		return fmt.Sprintf("%s (in %dm)", at.Format(layout), left)
	}
	return fmt.Sprintf("%s (in %dh %dm)", at.Format(layout), left/60, left%60)
}
