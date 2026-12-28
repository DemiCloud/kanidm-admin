package app

import (
	"bytes"
	"context"
	"errors"
	"image"
	_ "image/gif" // the formats a preview can show
	_ "image/jpeg"
	_ "image/png"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/DemiCloud/DemiGlass/ui"
	"github.com/DemiCloud/kanidm-admin/internal/kanidm"
	_ "golang.org/x/image/webp"
)

// The tabs of a client dialog.
const (
	clientDetails = iota
	clientRedirects
	clientScopes
	clientSupScopes
	clientClaims
	clientKeys
	clientImage
)

const refreshAttr = "oauth2_refresh_token_expiry"

// positive is true of nothing and of a number above zero.
func positive(v string) bool {
	n, err := strconv.ParseUint(v, 10, 32)
	return v == "" || err == nil && n > 0
}

// clientDialog shows one OAuth2 client in tabs, and edits it.
type clientDialog struct {
	r       *Root
	cluster string
	entry   kanidm.Entry // as last loaded; the fields are compared with it
	d       *ui.Dialog
	tabs    ui.Tabs

	name, display, landing *input
	refresh                *input
	settings               []*input // in the order of clientSettings
	details                *formView
	attrs                  [][2]string

	src          *input // where an upload comes from
	image        *formView
	asked        string // the image hash last fetched
	failed       string // why that fetch gave nothing
	redirects    *manager
	scopes, sups *manager // each made when its tab is first shown
	claims       *manager
	keys         *manager
}

func (r *Root) openClient(cluster string, e kanidm.Entry) {
	d := &clientDialog{r: r, cluster: cluster, entry: e, attrs: attributeRows(e)}
	d.name = text("Name", e.Get("name"), "")
	d.display = text("Display name", e.Get("displayname"), "")
	d.landing = text("Landing page", e.Get("oauth2_rs_origin_landing"), "").help("Opened from Kanidm's application list.")
	d.refresh = text("Refresh token lifetime (seconds)", e.Get(refreshAttr), "Server default").help("Maximum time before the user must sign in again.")
	inputs := []*input{d.name, d.display, d.landing, d.refresh}
	for _, s := range clientSettings(e) {
		d.settings = append(d.settings, toggle(s.label, s.on(e)).help(s.tip))
	}
	d.details = &formView{inputs: append(inputs, d.settings...)}
	d.details.buttons = []button{{"Preview token", func() { r.previewToken(cluster, d.entry) }}}
	if !isPublic(e) {
		d.details.buttons = append(d.details.buttons,
			button{"Show secret", func() { r.showSecret(cluster, d.entry) }},
			button{"Reset secret", func() { r.resetSecret(cluster, d.entry) }})
	}
	d.imageForm()

	d.tabs = ui.Tabs{
		Titles:   []string{"Details", "Redirect URLs", "Scope maps", "Extra scopes", "Claim maps", "Keys", "Image", "All attributes"},
		Pages:    []ui.View{padded{d.details}, nil, nil, nil, nil, nil, padded{imageView{d}}, padded{r.attrTable(func() [][2]string { return d.attrs })}},
		OnChange: func(int) { d.show() },
	}
	d.d = &ui.Dialog{Title: "Client " + e.Get("name"), Body: d, BodySize: ui.Size{W: 820, H: 420}}
	d.show()
	d.d.Open(r.app)
}

// show sets up the tab that was chosen. A list is made, and so loaded, only
// once its tab is shown.
func (d *clientDialog) show() {
	d.details.focused, d.image.focused = false, false
	d.d.Right = []ui.DialogButton{{Label: "Close", Cancel: true}}
	list := func(m **manager, build func(string, kanidm.Entry) *manager) {
		if *m == nil {
			*m = build(d.cluster, d.entry)
		}
		d.tabs.Pages[d.tabs.Selected] = padded{*m}
	}
	switch d.tabs.Selected {
	case clientDetails:
		d.d.Right = append(d.d.Right, ui.DialogButton{Label: "Save", Default: true, Keep: true, Do: d.save})
	case clientRedirects:
		list(&d.redirects, d.r.redirects)
	case clientScopes:
		list(&d.scopes, func(cl string, e kanidm.Entry) *manager { return d.r.scopeMaps(cl, e, false) })
	case clientSupScopes:
		list(&d.sups, func(cl string, e kanidm.Entry) *manager { return d.r.scopeMaps(cl, e, true) })
	case clientClaims:
		list(&d.claims, d.r.claimMaps)
	case clientKeys:
		list(&d.keys, d.r.clientKeyList)
	case clientImage:
		d.d.Right = append(d.d.Right, ui.DialogButton{Label: "Upload", Default: true, Keep: true, Do: d.upload})
	}
}

// sync takes over what was reloaded, leaving fields that were typed in alone.
func (d *clientDialog) sync() {
	p := d.r.clients
	if p.cluster != d.cluster || p.loading || p.gen != d.r.gen {
		return
	}
	i := slices.IndexFunc(p.all, func(e kanidm.Entry) bool { return e.Get("uuid") == d.entry.Get("uuid") })
	if i < 0 {
		return
	}
	now, old := p.all[i], d.entry
	if maps.EqualFunc(now.Attrs, old.Attrs, slices.Equal) {
		return
	}
	d.entry, d.attrs = now, attributeRows(now)
	d.d.Title = "Client " + now.Get("name")
	follow := func(in *input, attr string) {
		if in.val() == old.Get(attr) {
			in.set(now.Get(attr))
		}
	}
	follow(d.name, "name")
	follow(d.display, "displayname")
	follow(d.landing, "oauth2_rs_origin_landing")
	follow(d.refresh, refreshAttr)
	for i, s := range clientSettings(now) {
		if sw := d.settings[i].sw; sw.On == s.on(old) {
			sw.On = s.on(now)
		}
	}
	// The lists address the client by name.
	if now.Get("name") != old.Get("name") {
		d.redirects, d.scopes, d.sups, d.claims, d.keys = nil, nil, nil, nil, nil
		for i := clientRedirects; i <= clientKeys; i++ {
			d.tabs.Pages[i] = nil
		}
		if d.tabs.Pages[d.tabs.Selected] == nil {
			d.show()
		}
	}
}

// Draw implements ui.View.
func (d *clientDialog) Draw(c *ui.Canvas, r ui.Rect) {
	d.sync()
	d.tabs.Draw(c, r)
}

// Event implements ui.View.
func (d *clientDialog) Event(e ui.Event) bool { return d.tabs.Event(e) }

// save writes the details and settings that differ from the entry.
func (d *clientDialog) save() {
	r, e := d.r, d.entry
	name := e.Get("name")
	patch := changed(e, map[string]*input{"name": d.name, "displayname": d.display, "oauth2_rs_origin_landing": d.landing, refreshAttr: d.refresh})
	for i, s := range clientSettings(e) {
		if on := d.settings[i].sw.On; on != s.on(e) {
			patch[s.attr] = s.values(on)
		}
	}
	switch {
	case len(patch) == 0:
		r.app.Toast("Nothing to save")
	case d.name.val() == "":
		r.app.Alert("Save "+name, "Name cannot be empty.")
	case !positive(d.refresh.val()):
		r.app.Alert("Save "+name, "The refresh token lifetime is a number of seconds, or empty for the default.")
	default:
		names := slices.Sorted(maps.Keys(patch))
		k := entryCheck(d.cluster, kanidm.OAuth2, e, names, patch)
		k.stale = d.revert
		r.confirmChanges("Save "+name, k, func() {
			r.record(d.cluster, "Save "+name, attrsChange(kanidm.OAuth2, e.Get("uuid"), names, r.guard(k, func(ctx context.Context, c *kanidm.Client) error {
				return c.Patch(ctx, kanidm.OAuth2, name, patch)
			})), nil)
		})
	}
}

// revert puts the fields of attributes changed elsewhere back to what was loaded.
func (d *clientDialog) revert(names []string) {
	revert(names, d.entry, map[string]*input{"name": d.name, "displayname": d.display, "oauth2_rs_origin_landing": d.landing, refreshAttr: d.refresh})
	for i, s := range clientSettings(d.entry) {
		if slices.Contains(names, s.attr) {
			d.settings[i].sw.On = s.on(d.entry)
		}
	}
}

// imageForm takes an image from a file or a web address: typed, browsed for
// or dropped on the image. A terminal has no drop or, maybe, file dialog.
func (d *clientDialog) imageForm() {
	d.src, d.image = d.r.imageInput(func() string { return "Image of " + d.entry.Get("name") })
}

// imageInput is the source field of an image, and the form that holds it.
func (r *Root) imageInput(title func() string) (*input, *formView) {
	src := text("Image", "", "Path or URL, or drop one here")
	set := func(v string) {
		src.set(v)
		r.app.Invalidate()
	}
	src.browse = func() {
		r.app.OpenFile(ui.FileDialog{
			Title:   title(),
			Filters: []ui.FileFilter{{Name: "Images", Exts: []string{"png", "jpg", "jpeg", "gif", "webp", "svg"}}},
		}, func(path string, err error) {
			switch {
			case err != nil:
				r.app.Alert("Image", err.Error())
			case path != "":
				set(path)
			}
		})
	}
	return src, &formView{inputs: []*input{src}, zone: &ui.DropZone{
		Kinds: ui.DropFiles | ui.DropText,
		Hint:  "Drop the image",
		Drop: func(data ui.DragData) {
			if len(data.Files) > 0 {
				set(data.Files[0])
				return
			}
			first, _, _ := strings.Cut(strings.TrimSpace(data.Text), "\n")
			set(strings.TrimSpace(first))
		},
	}}
}

func (d *clientDialog) upload() {
	from, name := d.src.val(), d.entry.Get("name")
	if from == "" {
		d.image.note = "Choose a file or give a URL."
		return
	}
	d.image.note = ""
	k := entryCheck(d.cluster, kanidm.OAuth2, d.entry, []string{"image"}, nil)
	var size string // set if the image was resized
	d.r.run(d.cluster, "Upload image", true, func(ctx context.Context, c *kanidm.Client) error {
		file, data, err := loadImage(ctx, from)
		if err != nil {
			return err
		}
		file, data, size, err = fitImage(file, data)
		if err != nil {
			return err
		}
		return d.r.guard(k, func(ctx context.Context, c *kanidm.Client) error {
			return c.SetImage(ctx, name, file, data)
		})(ctx, c)
	}, func() {
		d.src.set("")
		d.r.app.Toast(uploaded(size))
	})
}

// clientPreview is a fetched image as far as it can be shown: the picture, or
// why there is none.
type clientPreview struct {
	img  image.Image
	note string
}

// maxImageSide is the widest and tallest image the server takes.
const maxImageSide = 1024

// tooLarge reads only the header, so that a small file claiming a huge picture
// is never decoded. What has no header here (SVG) is left to the server.
func tooLarge(data []byte) bool {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	return err == nil && (cfg.Width > maxImageSide || cfg.Height > maxImageSide)
}

func decodePreview(data []byte) clientPreview {
	if tooLarge(data) {
		return clientPreview{note: "Image too large to preview"}
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	switch {
	case err == nil:
		return clientPreview{img: img}
	case bytes.Contains(data, []byte("<svg")):
		return clientPreview{note: "No preview for SVG"}
	}
	return clientPreview{note: "No preview for this image"}
}

// fetch reads the image the entry names by hash. The decoded picture is kept:
// the toolkit caches a texture for each image value it draws.
func (d *clientDialog) fetch(hash string) {
	d.asked, d.failed = hash, ""
	name := d.entry.Get("name")
	var got clientPreview
	var failed string
	d.r.run(d.cluster, "Load image", false, func(ctx context.Context, c *kanidm.Client) error {
		data, err := c.Image(ctx, name)
		var e *kanidm.Error
		switch {
		case errors.As(err, &e) && e.Status == http.StatusUnauthorized:
			return err // asks for a new sign-in
		case err != nil:
			failed = err.Error()
		default:
			got, failed = decodePreview(data), ""
		}
		return nil
	}, func() {
		if failed != "" {
			d.failed = "Could not load the image: " + failed
			return
		}
		if d.r.images == nil {
			d.r.images = map[string]clientPreview{}
		}
		d.r.images[hash] = got
	})
}

// imageView is the current image above the form that replaces it.
type imageView struct{ d *clientDialog }

// Draw implements ui.View.
func (v imageView) Draw(c *ui.Canvas, r ui.Rect) {
	d := v.d
	hash := d.entry.Get("image")
	// The form takes what the preview leaves: a field, buttons and a note.
	h := c.RowHeight()
	if !c.Cells() {
		h = max(r.H-3*c.RowHeight()-c.Rows(30, 0), 0)
	}
	var note string
	p, ok := d.r.images[hash]
	switch {
	case hash == "":
		note = "No image"
	case c.Cells():
		note = "An image is set"
	case ok && p.img != nil:
		size := min(h, r.W)
		c.Image(p.img, r.X+(r.W-size)/2, r.Y, size, ui.RGBA{})
	case ok:
		note = p.note
	default:
		if d.asked != hash {
			d.fetch(hash)
		}
		note = d.failed
		if note == "" {
			note = "Loading..."
		}
	}
	if note != "" {
		note = c.Ellipsize(note, r.W, 14, false)
		c.Text(note, r.X+(r.W-c.TextWidth(note, 14, false))/2, r.Y+(h-c.LineHeight(14, false))/2, 14, false, c.Theme().Muted)
	}

	var remove func()
	if hash != "" {
		remove = func() { d.r.removeImage(d.cluster, d.entry) }
	}
	d.image.buttons = []button{{"Remove", remove}}
	top := h + c.Rows(10, 0)
	d.image.above = top
	d.image.Draw(c, ui.Rect{X: r.X, Y: r.Y + top, W: r.W, H: r.H - top})
}

// Event implements ui.View.
func (v imageView) Event(e ui.Event) bool { return v.d.image.Event(e) }
