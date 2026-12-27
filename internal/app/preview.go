package app

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/DemiCloud/DemiGlass/ui"
	"github.com/DemiCloud/kanidm-admin/internal/kanidm"
)

// scopesByGroup reads a scope map attribute as group to scopes.
func scopesByGroup(values []string) map[string][]string {
	out := map[string][]string{}
	for _, v := range values {
		group, scopes := parseScopeMap(v)
		out[group] = splitList(scopes)
	}
	return out
}

// clientScopeNames are the scopes the client's scope maps grant to anyone.
func clientScopeNames(client kanidm.Entry) []string {
	var out []string
	for _, s := range scopesByGroup(client.Attrs["oauth2_rs_scope_map"]) {
		out = append(out, s...)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// updatedAtNote stands in for updated_at, a number the server takes from the
// account's last change, which the API does not return.
const updatedAtNote = "(number, Kanidm 1.10 and later: when the account last changed)"

// previewClaims works out what Kanidm puts in the ID token and userinfo answer
// when person signs in to client asking for requested. It mirrors the server's
// s_claims_for_account and extra_claims_for_account, leaving out what differs
// with every sign-in. An error says why there would be no token.
func previewClaims(issuer string, client, person kanidm.Entry, groups []kanidm.Entry, requested []string, now time.Time) (map[string]any, error) {
	who, name := person.Get("name"), client.Get("name")
	if t, err := time.Parse(time.RFC3339, person.Get("account_expire")); err == nil && !now.Before(t) {
		return nil, errors.New(who + " cannot sign in: the account has expired.")
	}
	if t, err := time.Parse(time.RFC3339, person.Get("account_valid_from")); err == nil && now.Before(t) {
		return nil, errors.New(who + " cannot sign in: the account is not valid yet.")
	}
	if len(requested) == 0 {
		return nil, errors.New("Pick the scopes the application asks for.")
	}
	of := person.Attrs["memberof"]
	matched := func(attr string) []string {
		var out []string
		for group, scopes := range scopesByGroup(client.Attrs[attr]) {
			if slices.Contains(of, group) {
				out = append(out, scopes...)
			}
		}
		return out
	}
	available := matched("oauth2_rs_scope_map")
	var refused []string
	for _, s := range requested {
		if !slices.Contains(available, s) {
			refused = append(refused, s)
		}
	}
	if len(refused) > 0 {
		return nil, errors.New(who + " is refused: no scope map of " + name + " gives them " + strings.Join(refused, ", ") + ".")
	}
	scopes := append(matched("oauth2_rs_sup_scope_map"), requested...)
	slices.Sort(scopes)
	scopes = slices.Compact(scopes)
	if !slices.Contains(scopes, "openid") {
		return nil, errors.New("Without the openid scope there is no ID token and no userinfo.")
	}

	out := map[string]any{}
	type claim struct {
		join   string
		values []string
	}
	custom := map[string]*claim{}
	for _, v := range client.Attrs[claimMapAttr] {
		m, ok := parseClaimMap(v)
		if !ok || !slices.Contains(of, m.group) {
			continue
		}
		if custom[m.claim] == nil {
			custom[m.claim] = &claim{join: m.join}
		}
		custom[m.claim].values = append(custom[m.claim].values, m.values...)
	}
	for k, c := range custom {
		slices.Sort(c.values)
		c.values = slices.Compact(c.values)
		switch c.join {
		case "csv":
			out[k] = strings.Join(c.values, ",")
		case "ssv":
			out[k] = strings.Join(c.values, " ")
		default:
			out[k] = c.values
		}
	}

	// The standard claims come after the custom ones, so that no claim map
	// can replace them.
	out["iss"] = issuer
	out["sub"] = person.Get("uuid")
	out["aud"], out["azp"] = name, name
	out["name"] = person.Get("displayname")
	out["scopes"] = scopes
	if slices.Contains(scopes, "profile") {
		out["updated_at"] = updatedAtNote
	}
	out["preferred_username"] = person.Get("spn")
	if client.Get("oauth2_prefer_short_username") == "true" {
		out["preferred_username"] = who
	}
	if mail := person.Get("mail"); mail != "" && slices.Contains(scopes, "email") {
		out["email"], out["email_verified"] = mail, true
	}
	if slices.Contains(scopes, "ssh_publickeys") {
		keys := []string{}
		for _, v := range person.Attrs["ssh_publickey"] {
			_, key, _ := strings.Cut(v, ": ")
			keys = append(keys, key)
		}
		out["ssh_publickeys"] = keys
	}

	all := slices.Contains(scopes, "groups")
	byUUID := all || slices.Contains(scopes, "groups_uuid")
	bySPN := all || slices.Contains(scopes, "groups_spn")
	byName := slices.Contains(scopes, "groups_name")
	if byUUID || bySPN || byName {
		list := []string{}
		for _, g := range groups {
			if !slices.Contains(of, g.Get("spn")) {
				continue
			}
			if byUUID {
				list = append(list, g.Get("uuid"))
			}
			if bySPN {
				list = append(list, g.Get("spn"))
			}
			if byName {
				list = append(list, g.Get("name"))
			}
		}
		out["groups"] = list
	}
	return out, nil
}

// previewView shows a client's claims as a chosen person would get them.
type previewView struct {
	client         kanidm.Entry
	issuer         string
	people, groups []kanidm.Entry
	who, scopes    *input
	form           formView
	formH          int32
	text           string
	ok             bool // text is claims, not a reason
	out            *ui.CodeBlock
}

func (r *Root) previewToken(cluster string, client kanidm.Entry) {
	name := client.Get("name")
	v := &previewView{client: client}
	r.run(cluster, "Preview token", false, func(ctx context.Context, c *kanidm.Client) (err error) {
		if v.issuer, err = c.Issuer(ctx, name); err != nil {
			return err
		}
		if v.people, err = c.Persons(ctx); err != nil {
			return err
		}
		v.groups, err = c.Groups(ctx)
		return err
	}, func() { r.openPreview(v) })
}

func (r *Root) openPreview(v *previewView) {
	configured := clientScopeNames(v.client)
	// Start as whoever is signed in; a service account is not in the list.
	people := namesOf(v.people, "spn")
	r.mu.Lock()
	self := r.who
	r.mu.Unlock()
	if !slices.Contains(people, self) {
		self = ""
	}
	v.who = pick("View as", self, "type to filter", people)
	v.scopes = tags("Scopes", "pick or type", knownScopes).help("What the application asks for when someone signs in. It starts as everything the scope maps give.")
	v.scopes.multi.SetValues(configured)
	v.form = formView{inputs: []*input{v.who, v.scopes}}
	v.form.grow = func(h int32) {
		if h != v.formH {
			v.formH = h
			r.app.Invalidate()
		}
	}
	v.update()
	d := &ui.Dialog{Title: "Token preview for " + v.client.Get("name"), Body: v, BodySize: ui.Size{W: 700, H: 480}}
	d.Right = []ui.DialogButton{
		{Label: "Close", Cancel: true},
		{Label: "Copy JSON", Keep: true, Do: func() {
			if !v.ok {
				r.app.Toast("Nothing to copy")
				return
			}
			r.app.SetClipboard(v.text)
			r.app.Toast("Copied")
		}},
	}
	d.Open(r.app)
}

// update rebuilds the text when the choices give another.
func (v *previewView) update() {
	text, ok := "Pick who to view the token as.", false
	i := slices.IndexFunc(v.people, func(e kanidm.Entry) bool { return e.Get("spn") == v.who.val() })
	if i >= 0 {
		claims, err := previewClaims(v.issuer, v.client, v.people[i], v.groups, v.scopes.multi.Values(), time.Now())
		if err != nil {
			text = err.Error()
		} else if b, err := json.MarshalIndent(claims, "", "  "); err == nil {
			text, ok = string(b), true
		}
	}
	if v.out != nil && text == v.text {
		return
	}
	v.text, v.ok = text, ok
	lang := ""
	if ok {
		lang = "json"
	}
	v.out = ui.NewCodeBlock(text, lang)
	v.out.NoLineNumbers = true
}

// Draw implements ui.View.
func (v *previewView) Draw(c *ui.Canvas, r ui.Rect) {
	v.update()
	v.form.Draw(c, r)
	top := r.Y + c.Px(float64(v.formH))
	note := "ID token and userinfo, worked out from the settings. Each sign-in adds times and ids."
	for _, line := range c.Wrap(note, r.W, 12) {
		c.Text(line, r.X, top, 12, false, c.Theme().Muted)
		top += lineHeight(c)
	}
	c.Label("Claims")
	v.out.Draw(c, ui.Rect{X: r.X, Y: top, W: r.W, H: r.Y + r.H - top})
}

// Event implements ui.View.
func (v *previewView) Event(e ui.Event) bool { return v.form.Event(e) }
