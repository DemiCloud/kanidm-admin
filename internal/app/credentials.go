package app

import (
	"context"
	"errors"
	"fmt"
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
			"\nTo set up a new credential, send " + name + " a reset link."
		r.app.ConfirmDanger("Remove credential", msg, "Remove", func() {
			r.run(cluster, "Remove "+what, true, do, nil)
		})
	}
	m.info = passwordNote(kanidm.Person, id)
	m.refresh()
	return m
}

// passwordHidden is said in place of a password the signed-in account may not see.
const passwordHidden = "Password not visible to this account"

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

// passwordNote has a list say when the password of an account is not to be seen.
func passwordNote(kind, id string) func(context.Context, *kanidm.Client) (string, error) {
	return func(ctx context.Context, c *kanidm.Client) (string, error) {
		_, err := c.Password(ctx, kind, id)
		if errors.Is(err, kanidm.ErrCredentialHidden) {
			return passwordHidden, nil
		}
		return "", err
	}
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
	m.info = passwordNote(kanidm.ServiceAccount, id)
	generate := func() { r.generatePassword(cluster, now()) }
	m.extra = []button{{"Generate Password", generate}}
	m.more = func(key string) []ui.MenuItem {
		if key != passwordKey {
			return nil
		}
		return []ui.MenuItem{{Label: "Generate New Password", Do: generate}}
	}
	m.remove = func(key string) {
		if key != passwordKey {
			destroy(key)
			return
		}
		r.app.ConfirmDanger("Remove password", "Remove the password of "+now().Get("name")+" on "+cluster+"? Whatever uses it stops working.", "Remove", func() {
			r.run(cluster, "Remove password", true, func(ctx context.Context, c *kanidm.Client) error {
				return c.RemovePassword(ctx, kanidm.ServiceAccount, id)
			}, nil)
		})
	}
	m.refresh()
	return m
}
