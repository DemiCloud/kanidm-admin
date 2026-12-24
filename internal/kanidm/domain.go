package kanidm

import (
	"context"
	"net/http"
)

// The settings of the domain. Only admin may see or change them.
const (
	DomainDisplayName = "domain_display_name"
	DomainLDAPBaseDN  = "domain_ldap_basedn"
	DomainRecovery    = "domain_allow_account_recovery"
	DomainEasterEggs  = "domain_allow_easter_eggs"
	LDAPUnixBind      = "ldap_allow_unix_pw_bind"
	LDAPMaxAttrs      = "ldap_max_queryable_attrs"
)

// Domain returns the domain's entry. visible is false when the account may not
// see it. Settings that were never set are absent.
func (c *Client) Domain(ctx context.Context) (domain Entry, visible bool, err error) {
	var out []Entry
	if err := c.do(ctx, http.MethodGet, apiPath("domain"), nil, &out); err != nil || len(out) == 0 {
		return Entry{}, false, err
	}
	return out[0], true, nil
}

// SetDomainAttr replaces a setting; with no values it returns to its default.
func (c *Client) SetDomainAttr(ctx context.Context, attr string, values ...string) error {
	if len(values) == 0 {
		return c.send(ctx, http.MethodDelete, none, "domain", "_attr", attr)
	}
	return c.send(ctx, http.MethodPut, values, "domain", "_attr", attr)
}

// RevokeDomainKey stops everything signed or encrypted with a domain key from
// working, sign-in sessions included.
func (c *Client) RevokeDomainKey(ctx context.Context, id string) error {
	return c.send(ctx, http.MethodPut, []string{id}, "domain", "_attr", "key_action_revoke")
}

// SetDomainImage uploads the image shown on the sign-in page.
func (c *Client) SetDomainImage(ctx context.Context, filename string, data []byte) error {
	return c.upload(ctx, apiPath("domain", "_image"), filename, data)
}

// DeleteDomainImage removes it.
func (c *Client) DeleteDomainImage(ctx context.Context) error {
	return c.send(ctx, http.MethodDelete, none, "domain", "_image")
}
