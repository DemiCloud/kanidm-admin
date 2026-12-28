// Package config loads kanidm-admin.toml. A file next to the executable makes
// the app portable; otherwise the file lives in the user config directory.
// What the app records itself (the view, session tokens) goes in StateDir.
package config

import (
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/DemiCloud/DemiBase"
)

// FileName is the config file's name.
const FileName = "kanidm-admin.toml"

// appID names the per-user folders.
const appID = "kanidm-admin"

// Cluster is one KanIDM deployment: a global URL and optional per-node URLs.
type Cluster struct {
	Name  string   `toml:"name"`
	URL   string   `toml:"url"` // global URL: identity, links, clipboard
	Nodes []string `toml:"nodes,omitempty"`
	CA    string   `toml:"ca,omitempty"` // PEM bundle; relative to the config dir
	// Environment and Colour tell clusters apart on screen.
	Environment string `toml:"environment,omitempty"` // such as "production"
	Colour      string `toml:"colour,omitempty"`      // "red", "green", ...
}

// GUI is the [gui] table, named as DemiGlass apps name it.
type GUI struct {
	Theme string `toml:"theme,omitempty"` // "dark", "light", "high-contrast"; else the OS's
}

// Config is the parsed file.
type Config struct {
	Default  string    `toml:"default,omitempty"` // cluster to auto-connect to
	User     string    `toml:"user,omitempty"`    // account to sign in as
	Cache    bool      `toml:"cache,omitempty"`   // keep the session token
	GUI      GUI       `toml:"gui,omitempty"`
	Clusters []Cluster `toml:"cluster"`

	Dir      string `toml:"-"` // directory holding the file (and the token cache)
	Path     string `toml:"-"` // file path; where it would be written
	Portable bool   `toml:"-"` // the file sits next to the executable
	StateDir string `toml:"-"` // where the app keeps its own files; "" keeps nothing
}

// IsHTTPS reports whether s is an https address with a host and nothing that
// would end up in a request by accident. Passwords and tokens go to it.
func IsHTTPS(s string) bool {
	u, err := url.Parse(s)
	return err == nil && u.Scheme == "https" && u.Host != "" && u.User == nil && u.RawQuery == ""
}

// NodeURL completes a node entry: a bare host name gets https://.
func NodeURL(s string) string {
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	return strings.TrimRight(s, "/")
}

// Find returns the config file's path and the app's folders. An empty file
// means the default: the portable one if it sits next to the executable, else
// the one in the user config directory (which may not exist yet). A named file
// is never portable.
func Find(file string) (string, demibase.Dirs, error) {
	if file != "" {
		dirs, err := demibase.Find(appID)
		return file, dirs, err
	}
	dirs, err := demibase.Find(appID, FileName)
	if err != nil {
		return "", dirs, err
	}
	if dirs.Config == "" {
		return "", dirs, errors.New("no user config directory; use --config")
	}
	return filepath.Join(dirs.Config, FileName), dirs, nil
}

// Load reads the file at path, with the folders Find gave. A missing file
// yields an empty Config.
func Load(path string, dirs demibase.Dirs) (*Config, error) {
	c := &Config{Path: path, Dir: filepath.Dir(path), Portable: dirs.Portable, StateDir: dirs.State}
	if err := demibase.LoadTOML(path, c); err != nil {
		return nil, err
	}
	for i := range c.Clusters {
		cl := &c.Clusters[i]
		if cl.URL == "" {
			return nil, fmt.Errorf("%s: cluster %q has no url", path, cl.Name)
		}
		if cl.Name == "" {
			cl.Name = cl.URL
		}
		for j, node := range cl.Nodes {
			cl.Nodes[j] = NodeURL(node)
		}
		for _, u := range append([]string{cl.URL}, cl.Nodes...) {
			if !IsHTTPS(u) {
				return nil, fmt.Errorf("%s: cluster %q: %q is not an https:// URL", path, cl.Name, u)
			}
		}
		if cl.CA != "" && !filepath.IsAbs(cl.CA) {
			cl.CA = filepath.Join(c.Dir, cl.CA)
		}
	}
	return c, nil
}

// Cluster returns the named cluster.
func (c *Config) Cluster(name string) (Cluster, bool) {
	for _, cl := range c.Clusters {
		if cl.Name == name {
			return cl, true
		}
	}
	return Cluster{}, false
}

// DefaultCluster returns the cluster named by Default, or the only one.
func (c *Config) DefaultCluster() (Cluster, bool) {
	if c.Default != "" {
		return c.Cluster(c.Default)
	}
	if len(c.Clusters) == 1 {
		return c.Clusters[0], true
	}
	return Cluster{}, false
}

// Save writes the config to Path, keeping the previous file as Path.bak.
// Comments in a hand-edited file are not preserved.
func (c *Config) Save() error {
	out := *c
	out.Clusters = append([]Cluster(nil), c.Clusters...)
	for i := range out.Clusters {
		// Load made CA paths absolute; put ones below Dir back.
		if rel, err := filepath.Rel(c.Dir, out.Clusters[i].CA); err == nil && filepath.IsLocal(rel) && out.Clusters[i].CA != "" {
			out.Clusters[i].CA = rel
		}
	}
	return demibase.SaveTOML(c.Path, out)
}
