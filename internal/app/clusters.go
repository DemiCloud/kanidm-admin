package app

import (
	"net"
	"net/url"
	"path/filepath"
	"slices"
	"strings"

	"github.com/DemiCloud/DemiGlass/ui"
	"github.com/DemiCloud/kanidm-admin/internal/config"
)

// hostOf is a node URL as it is shown and typed: without the https:// that a
// bare host name gets.
func hostOf(node string) string { return strings.TrimPrefix(node, "https://") }

// hostsOf is the cluster's nodes, each through hostOf.
func hostsOf(cl config.Cluster) []string {
	out := make([]string, len(cl.Nodes))
	for i, node := range cl.Nodes {
		out[i] = hostOf(node)
	}
	return out
}

// shortName is a node's host name up to the first dot; an address stays whole.
func shortName(node string) string {
	u, err := url.Parse(config.NodeURL(node))
	if err != nil || net.ParseIP(u.Hostname()) != nil {
		return hostOf(node)
	}
	name, _, _ := strings.Cut(u.Hostname(), ".")
	if port := u.Port(); port != "" {
		name += ":" + port
	}
	return name
}

// editClusters lists the configured clusters, to add, edit and remove them.
func (r *Root) editClusters() {
	columns := []ui.Column{{Title: "Name", Width: 130}, {Title: "URL", Width: 230}, {Title: "Nodes", Width: 260}, {Title: "At start", Width: 70}}
	m := r.newLocalManager("Add Cluster", columns, func() []item {
		var out []item
		for _, cl := range r.cfg.Clusters {
			start := ""
			if r.cfg.Default == cl.Name {
				start = "yes"
			}
			var names []string
			for _, node := range cl.Nodes {
				names = append(names, shortName(node))
			}
			out = append(out, item{cl.Name, []string{cl.Name, cl.URL, strings.Join(names, " "), start}})
		}
		return out
	}, func() { r.editCluster("") }, r.removeCluster)
	m.none = "No clusters configured"
	m.onEdit(r.editCluster)
	m.table.Chips = func(row, col int) []string {
		if col != 2 {
			return nil
		}
		return splitList(m.items[row].cols[col])
	}
	d := &ui.Dialog{Title: "Clusters", Body: m, BodySize: ui.Size{W: 760, H: 320}}
	d.Right = []ui.DialogButton{{Label: "Close", Cancel: true}}
	d.Open(r.app)
}

// editCluster adds a cluster (name "") or changes the named one.
func (r *Root) editCluster(name string) {
	old, existing := r.cfg.Cluster(name)
	title := "Add cluster"
	if existing {
		title = "Edit cluster"
	}
	n := text("Name", old.Name, "home")
	u := text("URL", old.URL, "https://idm.example.com")
	nodes := tags("Nodes", "optional host names", nil).help("Replica servers behind the URL.")
	nodes.multi.SetValues(hostsOf(old))
	ca := text("CA file", old.CA, "optional PEM, for a private CA")
	env := text("Environment", old.Environment, "optional, such as production")
	colour := choice("Colour", old.Colour, colourNames())
	r.form(title, "Save", func() string {
		cl := config.Cluster{Name: n.val(), URL: strings.TrimRight(u.val(), "/"), Nodes: nodes.multi.Values(), CA: ca.val(),
			Environment: env.val(), Colour: colour.val()}
		if cl.Name == "" || !config.IsHTTPS(cl.URL) {
			return "A name and an https:// URL are required."
		}
		for i, node := range cl.Nodes {
			cl.Nodes[i] = config.NodeURL(node)
			if !config.IsHTTPS(cl.Nodes[i]) {
				return node + " is not an https:// URL."
			}
		}
		if _, taken := r.cfg.Cluster(cl.Name); taken && cl.Name != old.Name {
			return "There is already a cluster with that name."
		}
		if cl.CA != "" && !filepath.IsAbs(cl.CA) {
			cl.CA = filepath.Join(r.cfg.Dir, cl.CA)
		}
		next := *r.cfg
		next.Clusters = slices.Clone(r.cfg.Clusters)
		if i := slices.IndexFunc(next.Clusters, func(c config.Cluster) bool { return existing && c.Name == old.Name }); i >= 0 {
			next.Clusters[i] = cl
		} else {
			next.Clusters = append(next.Clusters, cl)
		}
		if existing && next.Default == old.Name {
			next.Default = cl.Name
		}
		if err := r.saveConfig(next); err != nil {
			return err.Error()
		}
		if existing && (cl.URL != old.URL || cl.Name != old.Name) {
			r.forgetHistory(old.Name)
		}
		if existing && cl.URL != old.URL {
			r.forgetSession(old.URL)
		}
		active, _, _ := r.snapshot()
		if (active == "" && !existing) || (existing && active == old.Name && !onlyLooks(old, cl)) {
			r.Connect(cl)
		}
		return ""
	}, n, u, nodes, ca, env, colour)
}

// onlyLooks reports whether an edit changed how a cluster is shown and nothing
// about how it is reached, so that the session can stay.
func onlyLooks(old, cl config.Cluster) bool {
	looks := old.Environment != cl.Environment || old.Colour != cl.Colour
	return looks && old.Name == cl.Name && old.URL == cl.URL && old.CA == cl.CA && slices.Equal(old.Nodes, cl.Nodes)
}

func (r *Root) removeCluster(name string) {
	r.app.ConfirmDanger("Remove cluster", "Remove "+name+" from the config? Nothing on the server changes.", "Remove", func() {
		next := *r.cfg
		next.Clusters = slices.DeleteFunc(slices.Clone(r.cfg.Clusters), func(c config.Cluster) bool { return c.Name == name })
		if next.Default == name {
			next.Default = ""
		}
		if active, _, _ := r.snapshot(); active == name {
			r.Disconnect()
		}
		if cl, ok := r.cfg.Cluster(name); ok {
			r.forgetSession(cl.URL)
		}
		if err := r.saveConfig(next); err != nil {
			r.app.Alert("Remove cluster failed", err.Error())
			return
		}
		r.forgetHistory(name)
	})
}

// forgetSession drops what is kept of the sign-ins to a URL that a cluster no
// longer has.
func (r *Root) forgetSession(url string) {
	r.mu.Lock()
	cache := r.cache
	delete(r.earlier, url)
	r.mu.Unlock()
	if cache != nil {
		_ = cache.Put(url, "")
	}
}

// saveConfig writes next and, only if that worked, makes it current. Turning
// the session cache off also forgets what it holds.
func (r *Root) saveConfig(next config.Config) error {
	if err := next.Save(); err != nil {
		return err
	}
	if !next.Cache && r.cache != nil {
		for _, cl := range r.cfg.Clusters {
			_ = r.cache.Put(cl.URL, "")
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	*r.cfg = next
	r.openCache()
	return nil
}

// openCache sets r.cache according to the config. Caller holds r.mu, or no
// other goroutine exists yet.
func (r *Root) openCache() {
	if r.cfg.StateDir != "" {
		removePlainTokens(r.cfg.StateDir)
	}
	switch {
	case !r.cfg.Cache:
		r.cache = nil
	case r.cache == nil:
		if r.cfg.StateDir != "" {
			var redraw func()
			if a := r.app; a != nil {
				redraw = func() { a.Post(func() {}) }
			}
			r.cache = newTokenCache(r.cfg.StateDir, redraw)
		}
	}
}
