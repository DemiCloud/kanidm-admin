package app

import (
	"context"
	"fmt"
	"io"
	"maps"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/DemiCloud/DemiGlass/ui"
	"github.com/DemiCloud/kanidm-admin/internal/kanidm"
)

// clientSetting is a yes/no attribute of an OAuth2 client, as a switch.
type clientSetting struct {
	label, attr string
	def         bool // the server's answer when the attribute is absent
	inverted    bool // the attribute says the opposite of the label
}

func (s clientSetting) on(e kanidm.Entry) bool {
	v := e.Get(s.attr)
	if v == "" {
		return s.def
	}
	return (v == "true") != s.inverted
}

// values is what to store for the switch: nothing for the default.
func (s clientSetting) values(on bool) []string {
	switch {
	case on == s.def:
		return []string{}
	case on != s.inverted:
		return []string{"true"}
	}
	return []string{"false"}
}

// clientSettings is the settings that apply to e's type of client.
func clientSettings(e kanidm.Entry) []clientSetting {
	var out []clientSetting
	if isPublic(e) {
		out = []clientSetting{{label: "Allow localhost redirects", attr: "oauth2_allow_localhost_redirect"}}
	} else {
		out = []clientSetting{
			{label: "Require PKCE", attr: "oauth2_allow_insecure_client_disable_pkce", def: true, inverted: true},
			{label: "Ask users for consent", attr: "oauth2_consent_prompt_enable", def: true},
		}
	}
	return append(out,
		clientSetting{label: "Short usernames", attr: "oauth2_prefer_short_username"},
		clientSetting{label: "Sign tokens with RS256", attr: "oauth2_jwt_legacy_crypto_enable"})
}

func (r *Root) editClientSettings(cluster string, e kanidm.Entry) {
	name, uuid := e.Get("name"), e.Get("uuid")
	settings := clientSettings(e)
	var inputs []*input
	for _, s := range settings {
		inputs = append(inputs, toggle(s.label, s.on(e)))
	}
	r.form("Settings of "+name, "Save", func() string {
		patch := kanidm.Attrs{}
		for i, s := range settings {
			if on := inputs[i].sw.On; on != s.on(e) {
				patch[s.attr] = s.values(on)
			}
		}
		if len(patch) == 0 {
			return ""
		}
		r.record(cluster, "Change settings of "+name, attrsChange(kanidm.OAuth2, uuid, slices.Sorted(maps.Keys(patch)), func(ctx context.Context, c *kanidm.Client) error {
			return c.Patch(ctx, kanidm.OAuth2, name, patch)
		}), nil)
		return ""
	}, inputs...)
}

const claimMapAttr = "oauth2_rs_claim_map"

// claimJoins names the ways of joining claim values, by the character the
// server reports.
var claimJoins = map[string]string{",": "csv", " ": "ssv", ";": "array"}

type claimMap struct {
	claim, group, join string
	values             []string
}

// parseClaimMap splits `claim:group@domain:;:"a,b"`.
func parseClaimMap(v string) (claimMap, bool) {
	p := strings.SplitN(v, ":", 4)
	if len(p) != 4 {
		return claimMap{}, false
	}
	return claimMap{p[0], p[1], claimJoins[p[2]], strings.Split(strings.Trim(p[3], `"`), ",")}, true
}

// claimMapChange is for one group's values of one claim, with the claim's
// join, which undo puts back as "join value...".
func claimMapChange(uuid, rs, claim, group string, write call) reversible {
	return valueChange(func(ctx context.Context, c *kanidm.Client) (string, error) {
		e, err := clientEntry(ctx, c, uuid)
		for _, v := range e.Attrs[claimMapAttr] {
			m, ok := parseClaimMap(v)
			if short, _, _ := strings.Cut(m.group, "@"); ok && m.claim == claim && (m.group == group || short == group) {
				slices.Sort(m.values)
				return m.join + " " + strings.Join(m.values, " "), nil
			}
		}
		return "", err
	}, func(ctx context.Context, c *kanidm.Client, was string) error {
		if was == "" {
			return c.DeleteClaimMap(ctx, rs, claim, group)
		}
		f := strings.Fields(was)
		if err := c.SetClaimMap(ctx, rs, claim, group, f[1:]); err != nil {
			return err
		}
		return c.SetClaimJoin(ctx, rs, claim, f[0])
	}, write)
}

func (r *Root) claimMaps(cluster string, e kanidm.Entry) {
	name, uuid := e.Get("name"), e.Get("uuid")
	columns := []ui.Column{{Title: "Claim", Width: 150}, {Title: "Group", Width: 220}, {Title: "Values", Width: 190}, {Title: "Join", Width: 60}}
	r.manage("Claim maps of "+name, "Add Claim Map", columns,
		func(ctx context.Context, c *kanidm.Client) ([]item, error) {
			got, err := clientEntry(ctx, c, uuid)
			var out []item
			for _, v := range got.Attrs[claimMapAttr] {
				if m, ok := parseClaimMap(v); ok {
					out = append(out, item{m.claim + " " + m.group, []string{m.claim, m.group, strings.Join(m.values, ", "), m.join}})
				}
			}
			return out, err
		},
		func() {
			claim := text("Claim", "", "role")
			group := text("Group", "", "developers")
			values := text("Values", "", "reader writer")
			join := choice("Join values as", "", []string{"array", "csv", "ssv"})
			r.form("Set a claim map", "Save", func() string {
				cl, g, v := claim.val(), group.val(), values.list()
				if cl == "" || g == "" || len(v) == 0 {
					return "Claim, group and values are required."
				}
				j := join.val()
				r.record(cluster, "Set claim map", claimMapChange(uuid, name, cl, g, func(ctx context.Context, c *kanidm.Client) error {
					if err := c.SetClaimMap(ctx, name, cl, g, v); err != nil || j == "" {
						return err
					}
					return c.SetClaimJoin(ctx, name, cl, j)
				}), nil)
				return ""
			}, claim, group, values, join)
		},
		func(key string) {
			claim, group, _ := strings.Cut(key, " ")
			r.app.ConfirmDanger("Remove claim map", "Remove "+claim+" for "+group+" from "+name+" on "+cluster+"?", "Remove", func() {
				r.record(cluster, "Remove claim map", claimMapChange(uuid, name, claim, group, func(ctx context.Context, c *kanidm.Client) error {
					return c.DeleteClaimMap(ctx, name, claim, group)
				}), nil)
			})
		})
}

// setImage takes an image from a file or a web address: typed, browsed for
// or dropped on the window. A terminal has no drop or, maybe, file dialog.
func (r *Root) setImage(cluster string, e kanidm.Entry) {
	name := e.Get("name")
	src := text("Image", "", "Path or URL, or drop one here")
	set := func(v string) {
		src.set(v)
		r.app.Invalidate()
	}
	src.browse = func() {
		r.app.OpenFile(ui.FileDialog{
			Title:   "Image of " + name,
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
	f := &formView{inputs: []*input{src}, zone: &ui.DropZone{
		Kinds: ui.DropFiles | ui.DropText,
		Hint:  "Drop the image",
		Drop: func(d ui.DragData) {
			if len(d.Files) > 0 {
				set(d.Files[0])
				return
			}
			first, _, _ := strings.Cut(strings.TrimSpace(d.Text), "\n")
			set(strings.TrimSpace(first))
		},
	}}
	r.openForm("Image of "+name, "Upload", func() string {
		from := src.val()
		if from == "" {
			return "Choose a file or give a URL."
		}
		r.run(cluster, "Upload image", true, func(ctx context.Context, c *kanidm.Client) error {
			file, data, err := loadImage(ctx, from)
			if err != nil {
				return err
			}
			return c.SetImage(ctx, name, file, data)
		}, func() { r.app.Toast("Image uploaded") })
		return ""
	}, f)
}

// imageExts gives a file name to an image whose address has none.
var imageExts = map[string]string{"image/png": ".png", "image/jpeg": ".jpg", "image/gif": ".gif", "image/webp": ".webp", "image/svg+xml": ".svg"}

// loadImage reads the image at a path or an http(s) URL, up to a byte more
// than the server takes, and names it by its type.
func loadImage(ctx context.Context, from string) (name string, data []byte, err error) {
	u, err := url.Parse(from)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		if err == nil && u.Scheme == "file" {
			from = u.Path
		} else if rest, ok := strings.CutPrefix(from, "~/"); ok {
			home, err := os.UserHomeDir()
			if err != nil {
				return "", nil, err
			}
			from = filepath.Join(home, rest)
		}
		f, err := os.Open(from)
		if err != nil {
			return "", nil, err
		}
		defer f.Close()
		data, err = io.ReadAll(io.LimitReader(f, kanidm.MaxImage+1))
		return from, data, err
	}
	// Not the API client: the token must not go to another host.
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, from, nil)
	if err != nil {
		return "", nil, err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return "", nil, fmt.Errorf("fetching the image: %s", res.Status)
	}
	kind, _, _ := mime.ParseMediaType(res.Header.Get("Content-Type"))
	ext, ok := imageExts[kind]
	if !ok {
		return "", nil, fmt.Errorf("%s is not an image the server takes (%s)", u.Host, kind)
	}
	data, err = io.ReadAll(io.LimitReader(res.Body, kanidm.MaxImage+1))
	return "image" + ext, data, err
}

func (r *Root) removeImage(cluster string, e kanidm.Entry) {
	name := e.Get("name")
	r.app.ConfirmDanger("Remove image", "Remove the image of "+name+" on "+cluster+"? It cannot be undone.", "Remove", func() {
		r.run(cluster, "Remove image", true, func(ctx context.Context, c *kanidm.Client) error {
			return c.DeleteImage(ctx, name)
		}, func() { r.app.Toast("Image removed") })
	})
}
