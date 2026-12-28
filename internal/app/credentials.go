package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/DemiCloud/DemiGlass/ui"

	"github.com/DemiCloud/kanidm-admin/internal/kanidm"
)

// passkeyAttrs are the attributes holding a person's passkeys, and the name of
// each kind.
var passkeyAttrs = []struct{ attr, name string }{
	{"passkeys", "Passkey"},
	{"attested_passkeys", "Attested passkey"},
}

// credentials lists what a person signs in with. Entries can be removed; the
// app never sets one.
func (r *Root) credentials(cluster string, e kanidm.Entry) *manager {
	id, name := e.Get("uuid"), e.Get("name")
	m := r.newManager(cluster, "", []ui.Column{{Title: "Type", Width: 160}, {Title: "Details", Width: 420}},
		func(ctx context.Context, c *kanidm.Client) ([]item, error) {
			p, err := c.Password(ctx, kanidm.Person, id)
			if err != nil && !errors.Is(err, kanidm.ErrCredentialHidden) {
				return nil, err
			}
			out := passwordItems(p)
			if err != nil {
				out = []item{{hiddenKey, []string{"Password", passwordHidden}}}
			}
			for _, k := range passkeyAttrs {
				labels, err := c.Attr(ctx, kanidm.Person, id, k.attr)
				if err != nil {
					return nil, err
				}
				for _, l := range labels {
					out = append(out, item{k.attr + ":" + l, []string{k.name, l}})
				}
			}
			return out, nil
		}, nil, nil)
	m.remove = func(key string) {
		if key == hiddenKey {
			return
		}
		kind, label, _ := strings.Cut(key, ":")
		var what, warning string
		var do call
		switch kind {
		case "password":
			what, warning = "password", " Its TOTP, security keys and backup codes go with it."
			do = func(ctx context.Context, c *kanidm.Client) error { return c.RemovePassword(ctx, kanidm.Person, id) }
		case "totp":
			what = "TOTP \"" + label + "\""
			do = func(ctx context.Context, c *kanidm.Client) error { return c.RemoveTOTP(ctx, id, label) }
		case "backup":
			what = "backup codes"
			do = func(ctx context.Context, c *kanidm.Client) error { return c.RemoveBackupCodes(ctx, id) }
		default:
			what = "passkey \"" + label + "\""
			do = func(ctx context.Context, c *kanidm.Client) error { return c.RemovePasskey(ctx, id, kind, label) }
		}
		msg := "Remove the " + what + " of " + name + " on " + cluster + "?" + warning +
			"\nTo set up a new credential, send " + name + " a reset link. It cannot be undone."
		r.app.ConfirmDanger("Remove credential", msg, "Remove", func() {
			r.run(cluster, "Remove "+what, true, do, nil)
		})
	}
	m.refresh()
	return m
}

// The server does not tell an account that may not see a password whether one
// is set, so its row says only that, and offers nothing.
const (
	passwordHidden = "Not visible to this account"
	hiddenKey      = "password-hidden"
)

// passwordItems lists a password and, apart, what can be removed from it alone.
func passwordItems(p *kanidm.Password) []item {
	if p == nil {
		return nil
	}
	detail := "No second factor"
	switch {
	case p.Kind == "GeneratedPassword":
		detail = "Generated"
	case p.Kind == "PasswordMfa" && len(p.SecurityKeys) > 0:
		detail = "Security keys: " + strings.Join(p.SecurityKeys, ", ")
	case p.Kind == "PasswordMfa":
		detail = "With a second factor"
	case p.Kind != "Password":
		detail = p.Kind
	}
	out := []item{{"password", []string{"Password", detail}}}
	for _, l := range p.TOTP {
		out = append(out, item{"totp:" + l, []string{"TOTP", l}})
	}
	if p.BackupCodes > 0 {
		out = append(out, item{"backup", []string{"Backup codes", fmt.Sprintf("%d unused", p.BackupCodes)}})
	}
	return out
}

// passwordKey is the row of a password; token rows are keyed by token ID.
const passwordKey = "password"

// serviceCredentials lists the password and the API tokens of the service
// account that now returns, as last loaded.
func (r *Root) serviceCredentials(cluster string, now func() kanidm.Entry) *manager {
	id := now().Get("uuid")
	m := r.apiTokens(cluster, now)
	tokens, destroy := m.load, m.remove
	m.load = func(ctx context.Context, c *kanidm.Client) ([]item, error) {
		p, err := c.Password(ctx, kanidm.ServiceAccount, id)
		if err != nil && !errors.Is(err, kanidm.ErrCredentialHidden) {
			return nil, err
		}
		var out []item
		if err != nil {
			out = []item{{hiddenKey, []string{"Password", passwordHidden, "", "", ""}}}
		}
		if p != nil {
			detail := ""
			if p.Kind == "GeneratedPassword" {
				detail = "Generated"
			}
			out = append(out, item{passwordKey, []string{"Password", detail, "", "", ""}})
		}
		list, err := tokens(ctx, c)
		return append(out, list...), err
	}
	generate := func() {
		has := func(key string) bool {
			return slices.ContainsFunc(m.items, func(i item) bool { return i.key == key })
		}
		of := now().Get("name") + " on " + cluster
		// Unknown until loaded, and to an account that may not see it.
		question := "Generate a password for " + of + "? If it already has one, that one stops working."
		switch {
		case has(passwordKey):
			question = "Replace the password of " + of + "? The old one stops working."
		case m.loaded && !has(hiddenKey):
			question = "Generate a password for " + of + "?"
		}
		r.generatePassword(cluster, now(), question)
	}
	m.extra = []button{{"Generate Password", generate}}
	m.more = func(key string) []ui.MenuItem {
		if key != passwordKey {
			return nil
		}
		return []ui.MenuItem{{Label: "Generate New Password", Do: generate}}
	}
	m.remove = func(key string) {
		if key == hiddenKey {
			return
		}
		if key != passwordKey {
			destroy(key)
			return
		}
		r.app.ConfirmDanger("Remove password", "Remove the password of "+now().Get("name")+" on "+cluster+"? Whatever uses it stops working. It cannot be undone.", "Remove", func() {
			r.run(cluster, "Remove password", true, func(ctx context.Context, c *kanidm.Client) error {
				return c.RemovePassword(ctx, kanidm.ServiceAccount, id)
			}, nil)
		})
	}
	m.refresh()
	return m
}
