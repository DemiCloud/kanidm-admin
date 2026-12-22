package app

import (
	"context"
	"image"
	"strconv"
	"strings"
	"time"

	"github.com/DemiCloud/DemiGlass/ui"
	"github.com/DemiCloud/kanidm-admin/internal/config"
	"github.com/DemiCloud/kanidm-admin/internal/kanidm"
)

// overview is the front tab: the server, what is in it and who is signed in.
type overview struct {
	r      *Root
	client *kanidm.Client // signed-in client the facts were asked with
	gen    int            // r.gen when they were asked
	seq    int            // drops answers of a superseded load
	self   kanidm.Self
	counts map[string]count

	cluster string  // cluster and node URLs that were probed
	nodes   []*node // nil until that cluster has any
}

// count is how many entries a list holds, with and without built-in ones.
type count struct {
	all, own int
	failed   bool
}

type node struct {
	url, ver string
	st       state
}

// counted are the directory rows, their icons and how each is listed.
var counted = []struct {
	label string
	icon  image.Image
	list  func(*kanidm.Client, context.Context) ([]kanidm.Entry, error)
}{
	{"Users", glyphUser, (*kanidm.Client).Persons},
	{"Service accounts", glyphGear, (*kanidm.Client).ServiceAccounts},
	{"Groups", glyphGroup, (*kanidm.Client).Groups},
	{"OAuth2 clients", glyphKey, (*kanidm.Client).OAuth2Clients},
	{"Recycle bin", glyphTrash, (*kanidm.Client).RecycleBin},
}

// probe asks every node of the cluster whether it answers.
func (o *overview) probe() {
	active, _, _ := o.r.snapshot()
	cl, _ := o.r.cfg.Cluster(active)
	o.cluster = active + " " + strings.Join(cl.Nodes, " ")
	o.nodes = nil
	for _, url := range cl.Nodes {
		n := &node{url: url, st: connecting}
		o.nodes = append(o.nodes, n)
		go o.r.probe(config.Cluster{Name: cl.Name, URL: url, CA: cl.CA}, func(st state, ver string) {
			n.st, n.ver = st, ver
		})
	}
}

func (o *overview) sync() {
	active, _, _ := o.r.snapshot()
	cl, _ := o.r.cfg.Cluster(active)
	if o.cluster != active+" "+strings.Join(cl.Nodes, " ") {
		o.probe()
	}
	_, client := o.r.signedIn()
	if client != o.client || (client != nil && o.gen != o.r.gen) {
		o.client = client
		o.reload()
	}
}

// reload asks for each fact on its own, so one refused list does not hide the
// rest.
func (o *overview) reload() {
	o.seq++
	o.self, o.counts = kanidm.Self{}, map[string]count{}
	client, seq := o.client, o.seq
	if client == nil {
		return
	}
	o.gen = o.r.gen
	ask := func(fn func(context.Context) func()) {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			set := fn(ctx)
			o.r.app.Post(func() {
				if o.seq == seq {
					set()
				}
			})
		}()
	}
	ask(func(ctx context.Context) func() {
		self, err := client.Self(ctx)
		return func() {
			if err == nil {
				o.self = self
			}
		}
	})
	for _, c := range counted {
		ask(func(ctx context.Context) func() {
			l, err := c.list(client, ctx)
			return func() {
				n := count{all: len(l), failed: err != nil}
				for _, e := range l {
					if !builtin(e) {
						n.own++
					}
				}
				o.counts[c.label] = n
			}
		})
	}
}

type fact struct {
	label, value string
	colour       ui.RGBA // of the value, if A > 0
}

type section struct {
	title string
	icon  image.Image
	facts []fact
}

// shown is the tile value for a list, following View > Show built-in entries.
func (o *overview) shown(label string) string {
	n, ok := o.counts[label]
	switch {
	case !ok:
		return "..."
	case n.failed:
		return "unavailable"
	case o.r.prefs.BuiltIns:
		return strconv.Itoa(n.all)
	}
	return strconv.Itoa(n.own)
}

// sections is what the tab shows as of now.
func (o *overview) sections(now time.Time) []section {
	r := o.r
	active, st, msg := r.snapshot()
	r.mu.Lock()
	who, write, ver, client := r.who, r.write, r.ver, r.client
	r.mu.Unlock()

	server := section{"Server", glyphServer, []fact{{label: "Cluster", value: active}, {label: "Status", value: st.String(), colour: st.dot()}}}
	if msg != "" {
		server.facts = append(server.facts, fact{label: "Error", value: msg})
	}
	if ver != "" {
		server.facts = append(server.facts, fact{label: "Version", value: ver})
	}
	if cl, ok := r.cfg.Cluster(active); ok {
		server.facts = append(server.facts, fact{label: "URL", value: cl.URL})
	}
	if client != nil {
		via := client.Via()
		if via == "" {
			via = "global URL"
		}
		server.facts = append(server.facts, fact{label: "Answering", value: via})
	}
	for i, n := range o.nodes {
		label := ""
		if i == 0 {
			label = "Nodes"
		}
		host := strings.TrimPrefix(n.url, "https://")
		server.facts = append(server.facts, fact{label: label, value: nodeStatus(n.st, n.ver) + "  " + host, colour: n.st.dot()})
	}
	if o.client == nil {
		return []section{server}
	}

	me := section{"Signed in", glyphBadge, []fact{{label: "Account", value: who}}}
	if o.self.DisplayName != "" {
		me.facts = append(me.facts, fact{label: "Display name", value: o.self.DisplayName})
	}
	s, ok := kanidm.ParseSession(client.Token())
	for _, line := range sessionLines(s, ok, write, now) {
		label, value, _ := strings.Cut(line, ": ")
		me.facts = append(me.facts, fact{label: label, value: value})
	}
	for i, g := range o.self.Groups {
		label := ""
		if i == 0 {
			label = "Member of"
		}
		name, _, _ := strings.Cut(g, "@")
		if i == 8 && len(o.self.Groups) > 9 {
			me.facts = append(me.facts, fact{label: label, value: "and " + strconv.Itoa(len(o.self.Groups)-i) + " more"})
			break
		}
		me.facts = append(me.facts, fact{label: label, value: name})
	}
	return []section{server, me}
}

// tiles are the directory counts; clicking one opens the tab that lists them.
func (o *overview) tiles() []ui.StatTile {
	r := o.r
	tab := map[string]int{"Users": 1, "Service accounts": 1, "Groups": 2, "OAuth2 clients": 3, "Recycle bin": 4}
	out := make([]ui.StatTile, len(counted))
	for i, c := range counted {
		label := c.label
		out[i] = ui.StatTile{Image: c.icon, Label: label, Value: o.shown(label), OnClick: func() {
			if label == "Service accounts" {
				r.prefs.ServiceAccounts = true
				r.users.apply()
			}
			r.tabs.Select(tab[label])
		}}
	}
	return out
}

// Draw implements ui.View.
func (o *overview) Draw(c *ui.Canvas, rect ui.Rect) {
	o.sync()
	r := o.r
	th := c.Theme()
	gapX, gapY := c.Cols(12, 1), c.Rows(12, 0)
	x, y, w := rect.X+gapX, rect.Y+c.Rows(12, 0), rect.W-2*gapX
	active, st, _ := r.snapshot()
	switch {
	case active == "" && len(r.cfg.Clusters) == 0:
		c.Text("No clusters configured. They are saved to "+r.cfg.Path, x, y, 14, false, th.Text)
		c.Button("Add cluster...", x, y+c.RowHeight()+c.Rows(8, 0), 0, func() { r.editCluster("") })
		return
	case active == "":
		c.Text("Not connected. Use File > Connect.", x, y, 14, false, th.Text)
		return
	}
	if o.client != nil {
		tiles := o.tiles()
		cols := int32(2)
		switch {
		case rect.W >= c.Cols(700, 90):
			cols = int32(len(tiles))
		case rect.W >= c.Cols(420, 50):
			cols = 3
		}
		tw := (w - (cols-1)*gapX) / cols
		th := tiles[0].Height(c)
		for i := range tiles {
			n := int32(i)
			tiles[i].Draw(c, ui.Rect{X: x + n%cols*(tw+gapX), Y: y + n/cols*(th+gapY), W: tw, H: th})
		}
		y += (int32(len(tiles)) + cols - 1) / cols * (th + gapY)
	}

	// The button under each card's facts, if it has one.
	button := func(title string) (string, func()) {
		switch {
		case title == "Server" && o.client == nil && st == ready:
			return "Sign in...", func() { r.login(false, nil) }
		}
		return "", nil
	}
	sections := o.sections(time.Now())
	height := func(s section) int32 {
		h := int32(len(s.facts)) * lineHeight(c)
		if label, _ := button(s.title); label != "" {
			h += c.Rows(8, 0) + c.RowHeight()
		}
		k := ui.Card{Title: s.title, Image: s.icon}
		return k.Height(c, h)
	}
	// Wide enough: the cards side by side and equally tall, otherwise stacked.
	two := len(sections) == 2 && rect.W >= c.Cols(760, 76)
	cw, tallest := w, int32(0)
	if two {
		cw = (w - gapX) / 2
		tallest = max(height(sections[0]), height(sections[1]))
	}
	for i, s := range sections {
		cx, ch := x, height(s)
		if two {
			cx, ch = x+int32(i)*(cw+gapX), tallest
		}
		k := ui.Card{Title: s.title, Image: s.icon}
		in := k.Draw(c, ui.Rect{X: cx, Y: y, W: cw, H: max(min(ch, rect.Y+rect.H-y), 0)})
		labels := c.Cols(130, 15)
		cy := in.Y
		for _, f := range s.facts {
			if cy+lineHeight(c) > in.Y+in.H {
				break
			}
			c.Text(f.label, in.X, cy, 14, false, th.Muted)
			colour := th.Text
			if f.colour.A > 0 {
				colour = f.colour
			}
			c.Text(c.Ellipsize(f.value, max(in.W-labels, 0), 14, false), in.X+labels, cy, 14, false, colour)
			cy += lineHeight(c)
		}
		if label, do := button(s.title); label != "" && cy+c.Rows(8, 0)+c.RowHeight() <= in.Y+in.H {
			c.Button(label, in.X, cy+c.Rows(8, 0), 0, do)
		}
		if !two {
			y += ch + gapY
		}
	}
}

// Event implements ui.View.
func (o *overview) Event(ui.Event) bool { return false }
