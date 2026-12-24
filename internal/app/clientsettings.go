package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
	tip         string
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
		out = []clientSetting{{label: "Allow localhost redirects", attr: "oauth2_allow_localhost_redirect",
			tip: "Let sign-in return to an application on the user's own computer (http://localhost), as desktop and command line tools do."}}
	} else {
		out = []clientSetting{
			{label: "Require PKCE", attr: "oauth2_allow_insecure_client_disable_pkce", def: true, inverted: true,
				tip: "The application must prove it started the sign-in it is finishing, so a stolen code is useless. Turn off only for applications that cannot do PKCE."},
			{label: "Ask users for consent", attr: "oauth2_consent_prompt_enable", def: true,
				tip: "Show users what the application will receive and let them approve it, at first sign-in and when the scopes change."},
		}
	}
	return append(out,
		clientSetting{label: "Device sign-in", attr: "oauth2_device_flow_enable",
			tip: "Let devices without a browser, such as a TV or a remote shell, sign a user in with a code entered on another device."},
		clientSetting{label: "Short usernames", attr: "oauth2_prefer_short_username",
			tip: "Give the application the username as alice rather than alice@idm.example.com."},
		clientSetting{label: "Sign tokens with RS256", attr: "oauth2_jwt_legacy_crypto_enable",
			tip: "Sign tokens with the older RSA method instead of ES256. Turn on only for applications that cannot check ES256 signatures."})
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
// join. The client is read by uuid, and undo writes to the name it has by then.
func claimMapChange(uuid, claim, group string, write call) reversible {
	type saved struct { // as JSON: a value may hold spaces
		Join   string
		Values []string
	}
	return valueChange(func(ctx context.Context, c *kanidm.Client) (string, error) {
		e, err := clientEntry(ctx, c, uuid)
		for _, v := range e.Attrs[claimMapAttr] {
			m, ok := parseClaimMap(v)
			if short, _, _ := strings.Cut(m.group, "@"); ok && m.claim == claim && (m.group == group || short == group) {
				slices.Sort(m.values)
				b, err := json.Marshal(saved{m.join, m.values})
				return string(b), err
			}
		}
		return "", err
	}, func(ctx context.Context, c *kanidm.Client, was string) error {
		_, rs, err := attrsOf(ctx, c, kanidm.OAuth2, uuid, nil) // it may have been renamed
		if err != nil {
			return err
		}
		if was == "" {
			return c.DeleteClaimMap(ctx, rs, claim, group)
		}
		var s saved
		if err := json.Unmarshal([]byte(was), &s); err != nil {
			return err
		}
		if len(s.Values) == 0 {
			return c.DeleteClaimMap(ctx, rs, claim, group)
		}
		if err := c.SetClaimMap(ctx, rs, claim, group, s.Values); err != nil || s.Join == "" {
			return err
		}
		return c.SetClaimJoin(ctx, rs, claim, s.Join)
	}, write)
}

func (r *Root) claimMaps(cluster string, e kanidm.Entry) *manager {
	name, uuid := e.Get("name"), e.Get("uuid")
	columns := []ui.Column{{Title: "Claim", Width: 150}, {Title: "Group", Width: 220}, {Title: "Values", Width: 190}, {Title: "Join", Width: 60}}
	joinInput := func(value string) *input {
		return choice("Join values as", value, []string{"array", "csv", "ssv"}).help("How several values are sent: a JSON array, or one string separated by commas (csv) or spaces (ssv). It applies to the whole claim.")
	}
	// Setting a group's values replaces them, so an edit needs no removal first.
	save := func(claim, group string, values []string, join string) {
		r.record(cluster, "Set claim map", claimMapChange(uuid, claim, group, func(ctx context.Context, c *kanidm.Client) error {
			if err := c.SetClaimMap(ctx, name, claim, group, values); err != nil || join == "" {
				return err
			}
			return c.SetClaimJoin(ctx, name, claim, join)
		}), nil)
	}
	m := r.newManager(cluster, "Add Claim Map", columns,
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
			r.withGroups(cluster, func(groups []string) {
				claim := text("Claim", "", "role").help("The name of an extra field put in the application's tokens.")
				group := groupPick(groups).help("Members of this group get the claim.")
				values := text("Values", "", "reader writer").help("What the claim holds for members of the group, separated by spaces or commas.")
				join := joinInput("")
				r.form("Set a claim map", "Save", func() string {
					cl, g, v := claim.val(), group.val(), values.list()
					if cl == "" || g == "" || len(v) == 0 {
						return "Claim, group and values are required."
					}
					save(cl, g, v, join.val())
					return ""
				}, claim, group, values, join)
			})
		},
		func(key string) {
			claim, group, _ := strings.Cut(key, " ")
			r.app.ConfirmDanger("Remove claim map", "Remove "+claim+" for "+group+" from "+name+" on "+cluster+"?", "Remove", func() {
				r.record(cluster, "Remove claim map", claimMapChange(uuid, claim, group, func(ctx context.Context, c *kanidm.Client) error {
					return c.DeleteClaimMap(ctx, name, claim, group)
				}), nil)
			})
		})
	m.onEdit(func(key string) {
		claim, group, _ := strings.Cut(key, " ")
		// Chips, so that a value holding spaces stays one value.
		values := tags("Values", "type a value", nil).help("What the claim holds for members of the group.")
		join := joinInput("")
		for _, it := range m.items {
			if it.key == key {
				values.multi.SetValues(strings.Split(it.cols[2], ", "))
				join = joinInput(it.cols[3])
			}
		}
		r.form("Claim "+claim+" for "+group, "Save", func() string {
			v := values.multi.Values()
			if len(v) == 0 {
				return "Values are required."
			}
			save(claim, group, v, join.val())
			return ""
		}, values, join)
	})
	// Split on what joined the cell: a value may hold spaces.
	m.table.Chips = func(row, col int) []string {
		if col != 2 {
			return nil
		}
		return strings.Split(m.items[row].cols[col], ", ")
	}
	return m
}

// imageExts gives a file name to an image whose address has none.
var imageExts = map[string]string{"image/png": ".png", "image/jpeg": ".jpg", "image/gif": ".gif", "image/webp": ".webp", "image/svg+xml": ".svg"}

// imageClient fetches images from the web. Not the API client: the token must
// not go to another host.
var imageClient = &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error {
	switch {
	case req.URL.Scheme != "https":
		return errors.New("redirected to an address that is not https")
	case len(via) >= 10:
		return errors.New("too many redirects")
	}
	return nil
}}

// loadImage reads the image at a path or an https URL, up to a byte more than
// the server takes, and names it by its type.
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
	if u.Scheme != "https" {
		return "", nil, errors.New("the image address must be https")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, from, nil)
	if err != nil {
		return "", nil, err
	}
	res, err := imageClient.Do(req)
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
