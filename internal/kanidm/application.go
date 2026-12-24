package kanidm

import (
	"context"
	"encoding/json"
	"net/http"
)

// An application is a service account that gives the members of its linked
// group passwords of their own for it, which LDAP binds take. Only idm_admin
// and the like see them, over the SCIM API.

// Application is the class of these service accounts.
const Application = "application"

// LinkedGroup is the group whose members may set a password for the
// application.
const LinkedGroup = "linked_group"

const scimApplication = "/scim/v1/Application"

// scimRef is a reference to another entry.
type scimRef struct {
	UUID  string `json:"uuid,omitempty"`
	Value string `json:"value"`
}

// scimRefs takes a reference or a list of them: 1.9 and before send a list.
type scimRefs []scimRef

func (r *scimRefs) UnmarshalJSON(b []byte) error {
	if len(b) > 0 && b[0] == '[' {
		return json.Unmarshal(b, (*[]scimRef)(r))
	}
	var one *scimRef
	if err := json.Unmarshal(b, &one); err != nil || one == nil {
		return err
	}
	*r = scimRefs{*one}
	return nil
}

// Applications lists the applications, LinkedGroup holding the group's SPN. A
// session without access gets none.
func (c *Client) Applications(ctx context.Context) ([]Entry, error) {
	var out struct {
		Resources []struct {
			ID          string   `json:"id"`
			Name        string   `json:"name"`
			DisplayName string   `json:"displayname"`
			SPN         string   `json:"spn"`
			Group       scimRefs `json:"linked_group"`
		} `json:"resources"`
	}
	if err := c.do(ctx, http.MethodGet, scimApplication, nil, &out); err != nil {
		return nil, err
	}
	entries := make([]Entry, 0, len(out.Resources))
	for _, a := range out.Resources {
		e := Entry{Attrs{"uuid": {a.ID}, "name": {a.Name}, "displayname": {a.DisplayName}, "spn": {a.SPN}}}
		for _, g := range a.Group {
			e.Attrs[LinkedGroup] = append(e.Attrs[LinkedGroup], g.Value)
		}
		entries = append(entries, e)
	}
	return entries, nil
}

// NewApplication adds an application for the members of a group.
func (c *Client) NewApplication(ctx context.Context, name, displayName, group string) error {
	return c.do(ctx, http.MethodPost, scimApplication, struct {
		Name        string  `json:"name"`
		DisplayName string  `json:"displayname"`
		Group       scimRef `json:"linked_group"`
	}{name, displayName, scimRef{Value: group}}, nil)
}
