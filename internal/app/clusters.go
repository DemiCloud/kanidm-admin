package app

import (
	"net/url"
	"path/filepath"
	"slices"
	"strings"

	"github.com/DemiCloud/kanidm-admin/internal/config"
)

// httpsURL reports whether s is an https address with a host and nothing that
// would end up in a request by accident.
func httpsURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && u.Scheme == "https" && u.Host != "" && u.User == nil && u.RawQuery == ""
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
	nodes := text("Node URLs", strings.Join(old.Nodes, " "), "optional host names, separated by spaces")
	ca := text("CA file", old.CA, "optional PEM, for a private CA")
	user := text("Sign in as", r.cfg.User, "optional, all clusters")
	def := toggle("Connect at start", existing && r.cfg.Default == old.Name)
	keep := toggle("Keep me signed in", r.cfg.Cache)
	r.form(title, "Save", func() string {
		cl := config.Cluster{Name: n.val(), URL: strings.TrimRight(u.val(), "/"), Nodes: nodes.list(), CA: ca.val()}
		if cl.Name == "" || !httpsURL(cl.URL) {
			return "A name and an https:// URL are required."
		}
		for i, node := range cl.Nodes {
			if !strings.Contains(node, "://") { // a bare host name
				node = "https://" + node
			}
			cl.Nodes[i] = strings.TrimRight(node, "/")
			if !httpsURL(node) {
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
		switch {
		case def.sw.On:
			next.Default = cl.Name
		case next.Default == old.Name:
			next.Default = ""
		}
		next.User, next.Cache = user.val(), keep.sw.On
		if err := r.saveConfig(next); err != nil {
			return err.Error()
		}
		active, _, _ := r.snapshot()
		if active == "" || (existing && active == old.Name) {
			r.Connect(cl)
		}
		return ""
	}, n, u, nodes, ca, user, def, keep)
}

func (r *Root) removeCluster(name string) {
	r.app.ConfirmDanger("Remove cluster", "Remove "+name+" from the config? Nothing on the server changes.", func() {
		next := *r.cfg
		next.Clusters = slices.DeleteFunc(slices.Clone(r.cfg.Clusters), func(c config.Cluster) bool { return c.Name == name })
		if next.Default == name {
			next.Default = ""
		}
		if active, _, _ := r.snapshot(); active == name {
			r.Disconnect()
		}
		if cl, ok := r.cfg.Cluster(name); ok && r.cache != nil {
			_ = r.cache.Put(cl.URL, "")
		}
		if err := r.saveConfig(next); err != nil {
			r.app.Alert("Remove cluster failed", err.Error())
		}
	})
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
	switch {
	case !r.cfg.Cache:
		r.cache = nil
	case r.cache == nil:
		if r.cfg.StateDir != "" {
			r.cache = &tokenCache{path: filepath.Join(r.cfg.StateDir, "tokens.json")}
		}
	}
}
