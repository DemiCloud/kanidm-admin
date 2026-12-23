package app

import (
	"slices"

	"github.com/DemiCloud/DemiGlass/ui"
)

// themes is what Settings offers. The key is the config file's word.
var themes = []struct {
	key, label string
	theme      func() ui.Theme // nil follows the OS
}{
	{"", "System (default)", nil},
	{"dark", "Dark", ui.DarkTheme},
	{"light", "Light", ui.LightTheme},
	{"high-contrast", "High Contrast", ui.HighContrastTheme},
}

// automatic is the Settings item for an unset default cluster.
const automatic = "Automatic"

// applyTheme shows the configured theme. Any other word follows the OS.
func (r *Root) applyTheme() {
	for _, t := range themes {
		if t.key == r.cfg.GUI.Theme && t.theme != nil {
			r.app.SetTheme(t.theme())
			return
		}
	}
	if !r.app.Following() {
		r.app.FollowSystem(ui.DarkTheme(), ui.LightTheme())
	}
}

// settings changes what applies to the application, whatever the cluster.
func (r *Root) settings() {
	var labels []string
	current := themes[0].label
	for _, t := range themes {
		labels = append(labels, t.label)
		if t.key == r.cfg.GUI.Theme {
			current = t.label
		}
	}
	clusters := []string{automatic}
	for _, cl := range r.cfg.Clusters {
		clusters = append(clusters, cl.Name)
	}
	start := r.cfg.Default
	if start == "" {
		start = automatic
	}
	theme := pick("Theme", current, "", labels)
	connect := pick("Connect at start", start, "", clusters).help("The cluster to open when Kanidm Admin starts. Automatic opens the only one, if there is just one.")
	user := text("Sign in as", r.cfg.User, "optional")
	keep := toggle("Keep me signed in", r.cfg.Cache).help("From the next sign-in, store the session on this computer, so starting again asks for no password until it expires.")
	r.form("Settings", "Save", func() string {
		next := *r.cfg
		if i := slices.Index(labels, theme.val()); i >= 0 {
			next.GUI.Theme = themes[i].key
		}
		next.Default = connect.val()
		if next.Default == automatic {
			next.Default = ""
		}
		next.User, next.Cache = user.val(), keep.sw.On
		if err := r.saveConfig(next); err != nil {
			return err.Error()
		}
		r.applyTheme()
		return ""
	}, theme, connect, user, keep)
}
