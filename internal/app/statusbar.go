package app

import (
	"time"

	"github.com/DemiCloud/DemiGlass/ui"
	"github.com/DemiCloud/kanidm-admin/internal/kanidm"
)

// colours are what a cluster can be marked with, by their name in the config.
var colours = []struct {
	name string
	rgba ui.RGBA
}{
	{"red", ui.RGBA{R: 200, G: 60, B: 60, A: 255}},
	{"orange", ui.RGBA{R: 220, G: 125, B: 30, A: 255}},
	{"yellow", ui.RGBA{R: 210, G: 180, B: 40, A: 255}},
	{"green", ui.RGBA{R: 60, G: 170, B: 80, A: 255}},
	{"blue", ui.RGBA{R: 50, G: 120, B: 210, A: 255}},
	{"purple", ui.RGBA{R: 140, G: 90, B: 190, A: 255}},
}

func colourNames() []string {
	var out []string
	for _, c := range colours {
		out = append(out, c.name)
	}
	return out
}

// colourOf is the named colour, or the zero RGBA.
func colourOf(name string) ui.RGBA {
	for _, c := range colours {
		if c.name == name {
			return c.rgba
		}
	}
	return ui.RGBA{}
}

// clusterLabel is a cluster's name with its environment, if it has one.
func (r *Root) clusterLabel(name string) string {
	if cl, ok := r.cfg.Cluster(name); ok && cl.Environment != "" {
		return name + " (" + cl.Environment + ")"
	}
	return name
}

// barTexts is what the status bar says: the cluster, the account and whether
// the session can write.
func (r *Root) barTexts(now time.Time) (cluster, account, mode string) {
	r.mu.Lock()
	active, st, who, write, client := r.active, r.st, r.who, r.write, r.client
	r.mu.Unlock()
	if active == "" {
		return "Not connected", "", ""
	}
	cluster = r.clusterLabel(active)
	if st != ready {
		cluster += ": " + st.String()
	}
	if who == "" || client == nil {
		return cluster, "Not signed in", ""
	}
	if s, ok := kanidm.ParseSession(client.Token()); ok {
		if s.CanWrite(now) {
			return cluster, who, "Write mode until " + s.WriteUntil.Local().Format("15:04")
		}
	} else if write {
		return cluster, who, "Write mode"
	}
	return cluster, who, "Read-only"
}

func (r *Root) updateBar() {
	cluster, account, mode := r.barTexts(time.Now())
	name, _, _ := r.snapshot()
	cl, _ := r.cfg.Cluster(name)
	r.bar.Sections = []ui.StatusSection{
		{Text: cluster, Live: true, Fill: colourOf(cl.Colour)},
		{Text: account},
		{Text: mode, Live: true},
	}
	if p := r.persistence(); p.barText() != "" {
		sec := ui.StatusSection{Text: p.barText(), Live: true}
		if p == persistEncrypted {
			sec.Fill = colourOf("green")
		}
		r.bar.Sections = append(r.bar.Sections, sec)
	}
	r.mu.Lock()
	ver := r.ver
	r.mu.Unlock()
	if untested(ver) {
		r.bar.Sections = append(r.bar.Sections, ui.StatusSection{Text: untestedText, Live: true,
			Tip: "Kanidm " + ver})
	}
}

// updateTitle names the active cluster in the window's title.
func (r *Root) updateTitle() {
	title := "Kanidm Admin"
	if name, _, _ := r.snapshot(); name != "" {
		title = r.clusterLabel(name) + " - " + title
	}
	if title != r.caption {
		r.caption, r.title.Text = title, title
		r.app.SetTitle(title)
	}
}
