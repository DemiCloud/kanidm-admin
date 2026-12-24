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
	m := r.newManager(cluster, "", []ui.Column{{Title: "Credential", Width: 160}, {Title: "Details", Width: 420}},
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
	m.info = func(ctx context.Context, c *kanidm.Client) (string, []button, error) {
		_, err := c.Password(ctx, kanidm.Person, id)
		if errors.Is(err, kanidm.ErrCredentialHidden) {
			return passwordHidden, nil, nil
		}
		return "", nil, err
	}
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

// passwordInfo has the token list of a service account also say whether it has
// a password, and offer to replace or remove it.
func (r *Root) passwordInfo(m *manager, cluster string, e kanidm.Entry) {
	id, name := e.Get("uuid"), e.Get("name")
	generate := button{"Generate Password", func() { r.generatePassword(cluster, e) }}
	remove := func() {
		r.app.ConfirmDanger("Remove password", "Remove the password of "+name+" on "+cluster+"? Whatever uses it stops working.", "Remove", func() {
			r.run(cluster, "Remove password", true, func(ctx context.Context, c *kanidm.Client) error {
				return c.RemovePassword(ctx, kanidm.ServiceAccount, id)
			}, nil)
		})
	}
	m.extra = []button{generate, {"Remove Password", nil}}
	m.info = func(ctx context.Context, c *kanidm.Client) (string, []button, error) {
		p, err := c.Password(ctx, kanidm.ServiceAccount, id)
		switch {
		case errors.Is(err, kanidm.ErrCredentialHidden):
			return passwordHidden, []button{generate, {"Remove Password", nil}}, nil
		case p == nil:
			return "No password", []button{generate, {"Remove Password", nil}}, err
		}
		return "Password set", []button{generate, {"Remove Password", remove}}, err
	}
	m.refresh()
}
