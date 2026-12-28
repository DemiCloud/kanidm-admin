package app

import (
	"context"
	"image"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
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
	// accounts are the listed persons and service accounts, by list.
	accounts map[string][]kanidm.Entry

	cluster string  // cluster and URLs that were probed
	global  probed  // the cluster's own URL, for its certificate
	nodes   []*node // nil until that cluster has any

	link   ui.Link // the cluster URL
	linked bool    // link was drawn in the last frame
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

// probeKey changes when other URLs need probing.
func probeKey(active string, cl config.Cluster) string {
	return active + " " + cl.URL + " " + cl.CA + " " + strings.Join(cl.Nodes, " ")
}

// probe asks the cluster's URL for its certificate and every node whether it
// answers.
func (o *overview) probe() {
	active, _, _ := o.r.snapshot()
	cl, _ := o.r.cfg.Cluster(active)
	key := probeKey(active, cl)
	o.cluster, o.nodes, o.global = key, nil, probed{st: connecting}
	if cl.URL != "" {
		go o.r.probe(config.Cluster{Name: cl.Name, URL: cl.URL, CA: cl.CA}, func(p probed) {
			if o.cluster == key {
				o.global = p
			}
		})
	}
	for _, url := range cl.Nodes {
		n := &node{url: url, st: connecting}
		o.nodes = append(o.nodes, n)
		go o.r.probe(config.Cluster{Name: cl.Name, URL: url, CA: cl.CA}, func(p probed) {
			n.st, n.ver = p.st, p.ver
		})
	}
}

func (o *overview) sync() {
	active, _, _ := o.r.snapshot()
	cl, _ := o.r.cfg.Cluster(active)
	if o.cluster != probeKey(active, cl) {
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
	o.accounts = map[string][]kanidm.Entry{}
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
				if c.label == "Users" || c.label == "Service accounts" {
					o.accounts[c.label] = l
				}
			}
		})
	}
}

type fact struct {
	label, value string
	colour       ui.RGBA // of the value, if A > 0
	rest         string  // follows the value in the text colour
	heading      bool    // label titles the rows that follow
	link         bool    // value is a URL that opens in the browser
}

// Replaced by tests, which must not start a browser.
var openURL, canOpen = ui.Open, sync.OnceValue(ui.CanOpen)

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
		return ""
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

	server := section{"Cluster", glyphServer, []fact{{label: "Name", value: active}, {label: "Status", value: st.String(), colour: st.dot()}}}
	if msg != "" {
		server.facts = append(server.facts, fact{label: "Error", value: msg})
	}
	cl, known := r.cfg.Cluster(active)
	if ver != "" {
		server.facts = append(server.facts, fact{label: "Version", value: ver})
	}
	if known {
		web := strings.HasPrefix(cl.URL, "https://") || strings.HasPrefix(cl.URL, "http://")
		server.facts = append(server.facts, fact{label: "URL", value: cl.URL, link: web && canOpen()})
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
		server.facts = append(server.facts, fact{label: label, value: nodeStatus(n.st, n.ver), colour: n.st.dot(), rest: host})
	}
	if known {
		server.facts = append(server.facts, o.certificate(cl, now)...)
	}
	data, known := r.persistence().card()
	if o.client == nil {
		if !known {
			return []section{server}
		}
		return []section{server, data}
	}

	me := section{"Session", glyphBadge, []fact{{label: "Account", value: who}}}
	if o.self.DisplayName != "" {
		me.facts = append(me.facts, fact{label: "Display name", value: o.self.DisplayName})
	}
	s, ok := kanidm.ParseSession(client.Token())
	for _, line := range sessionLines(s, ok, write, now) {
		label, value, _ := strings.Cut(line, ": ")
		if label == "Session" { // the card's title already says so
			label, value = "Expires", strings.TrimPrefix(value, "expires ")
			if value == "no expiry" {
				value = "never"
			}
		}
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
	out := []section{server, me}
	if known {
		out = append(out, data)
	}
	if s, ok := o.expiry(now); ok {
		out = append([]section{s}, out...)
	}
	return out
}

// expiryRows is the most accounts the expiry card names.
const expiryRows = 5

// expiry is the card naming accounts at or near their end, if there are any.
func (o *overview) expiry(now time.Time) (section, bool) {
	list := expiringAccounts(slices.Concat(o.accounts["Users"], o.accounts["Service accounts"]), now)
	s := section{title: expiryTitle, icon: glyphUser}
	for i, a := range list {
		if i == expiryRows && len(list) > expiryRows+1 {
			s.facts = append(s.facts, fact{value: "and " + strconv.Itoa(len(list)-i) + " more"})
			break
		}
		f := fact{label: a.name, value: a.at.Local().Format("2006-01-02"), colour: failed.dot(), rest: "expired"}
		if left := a.at.Sub(now); left > 0 {
			f.rest = "in " + strconv.Itoa(int(left.Hours()/24)) + " days"
			if left >= expirySoon {
				f.colour = ui.RGBA{}
			}
		}
		s.facts = append(s.facts, f)
	}
	return s, len(list) > 0
}

const expiryTitle = "Account expiry"

// expirySoon is how near its end a certificate is shown as a problem.
const expirySoon = 14 * 24 * time.Hour

// certificate is what checking the cluster URL's certificate found.
func (o *overview) certificate(cl config.Cluster, now time.Time) []fact {
	head := []fact{{label: "Certificate", heading: true}}
	p := o.global
	red, green := failed.dot(), ready.dot()
	switch {
	case p.refused != "":
		return append(head, fact{label: "Check", value: "Refused", colour: red},
			fact{label: "Reason", value: p.refused})
	case p.st == connecting:
		return append(head, fact{label: "Check", value: "checking..."})
	case p.cert == nil:
		return append(head, fact{label: "Check", value: "Not checked: no answer"})
	}
	check := fact{label: "Check", value: "Verified", colour: green, rest: "against system roots"}
	if cl.CA != "" {
		check.rest = "against CA file " + filepath.Base(cl.CA)
	}
	if !p.cert.Verified {
		check = fact{label: "Check", value: "Not verified", colour: red, rest: "(--insecure)"}
	}
	expires := fact{label: "Expires", value: p.cert.Expires.Local().Format("2006-01-02")}
	if left := p.cert.Expires.Sub(now); left <= 0 {
		expires.colour, expires.rest = red, "expired"
	} else {
		expires.rest = "in " + strconv.Itoa(int(left.Hours()/24)) + " days"
		if left < expirySoon {
			expires.colour = red
		}
	}
	return append(head, check,
		fact{label: "Issued to", value: strings.Join(p.cert.Names, ", ")},
		fact{label: "Issued by", value: p.cert.Issuer},
		expires)
}

// tiles are the directory counts; clicking one opens the tab that lists them.
func (o *overview) tiles() []ui.StatTile {
	r := o.r
	tab := map[string]int{"Users": 1, "Service accounts": 1, "Groups": 2, "OAuth2 clients": 3, "Recycle bin": len(r.tabs.Titles) - 1}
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
	o.linked = false
	r := o.r
	th := c.Theme()
	gapX, gapY := c.Cols(12, 1), c.Rows(12, 0)
	x, y, w := rect.X+gapX, rect.Y+c.Rows(12, 0), rect.W-2*gapX
	active, _, _ := r.snapshot()
	switch {
	case active == "" && len(r.cfg.Clusters) == 0:
		c.Text("No clusters configured. They are saved to "+r.cfg.Path, x, y, 14, false, th.Text)
		c.Button("Add cluster", x, y+c.RowHeight()+c.Rows(8, 0), 0, func() { r.editCluster("") })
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

	sections := o.sections(time.Now())
	height := func(s section) int32 {
		h := int32(len(s.facts)) * lineHeight(c)
		for _, f := range s.facts {
			if f.heading {
				h += c.Rows(12, 1)
			}
		}
		k := ui.Card{Title: s.title, Image: s.icon}
		return k.Height(c, h)
	}
	// Wide enough: two columns ending level, the first card on the left and the
	// rest on the right; otherwise stacked. The expiry card, if any, is above
	// them and takes the whole width.
	first := 0
	if sections[0].title == expiryTitle {
		first = 1
	}
	two := len(sections)-first >= 2 && rect.W >= c.Cols(760, 76)
	half, tallest := (w-gapX)/2, int32(0)
	if two {
		right := -gapY
		for _, s := range sections[first+1:] {
			right += height(s) + gapY
		}
		tallest = max(height(sections[first]), right)
	}
	var top, next int32 // of the columns, and the next card on the right
	for i, s := range sections {
		cx, cy, cw, ch := x, y, w, height(s)
		switch {
		case !two || i < first:
			y += ch + gapY
		case i == first:
			top, next = y, y
			cw, ch = half, tallest
		default:
			cx, cy, cw = x+half+gapX, next, half
			if i == len(sections)-1 {
				ch = top + tallest - next
			}
			next += ch + gapY
		}
		k := ui.Card{Title: s.title, Image: s.icon}
		in := k.Draw(c, ui.Rect{X: cx, Y: cy, W: cw, H: max(min(ch, rect.Y+rect.H-cy), 0)})
		labels := c.Cols(130, 15)
		cy = in.Y
		for _, f := range s.facts {
			if f.heading {
				cy += c.Rows(12, 1)
			}
			if cy+lineHeight(c) > in.Y+in.H {
				break
			}
			if f.heading {
				ui.Separator{}.Draw(c, in.X, cy-c.Rows(7, 1), in.W)
				c.Text(f.label, in.X, cy, 14, true, th.Text)
				cy += lineHeight(c)
				continue
			}
			c.Text(c.Ellipsize(f.label, max(labels-c.Cols(8, 1), 0), 14, false), in.X, cy, 14, false, th.Muted)
			colour := th.Text
			if f.colour.A > 0 {
				colour = f.colour
			}
			vx, room := in.X+labels, max(in.W-labels, 0)
			value := c.Ellipsize(f.value, room, 14, false)
			if f.link {
				url := f.value
				o.link.Text, o.linked = value, true
				o.link.OnClick = func() {
					if err := openURL(url); err != nil {
						r.report(active, "Open URL", false, err)
					}
				}
				o.link.Draw(c, vx, cy+(c.LineHeight(14, false)-c.RowHeight())/2)
			} else {
				c.Text(value, vx, cy, 14, false, colour)
			}
			if f.rest != "" {
				used := c.TextWidth(value, 14, false) + c.Cols(10, 2)
				c.Text(c.Ellipsize(f.rest, max(room-used, 0), 14, false), vx+used, cy, 14, false, th.Text)
			}
			cy += lineHeight(c)
		}
	}
}

// Event implements ui.View.
func (o *overview) Event(e ui.Event) bool { return o.linked && o.link.Event(e) }
