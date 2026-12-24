package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"

	"github.com/DemiCloud/DemiGlass/ui"

	"github.com/DemiCloud/kanidm-admin/internal/kanidm"
)

// The attestation CA list of a group's account policy: which makers' security
// keys may be used. The server does not give it back, so it is set or cleared.

const (
	attestationAttr  = "webauthn_attestation_ca_list"
	attestationTitle = "Attestation CA list"
)

// checkCAList returns the list as the one line of JSON the server takes.
func checkCAList(data []byte) (string, error) {
	var list struct {
		CAs map[string]json.RawMessage `json:"cas"`
	}
	if err := json.Unmarshal(data, &list); err != nil || len(list.CAs) == 0 {
		return "", errors.New(`not an attestation CA list: expected JSON with "cas"`)
	}
	var v any
	if err := json.Unmarshal(data, &v); err != nil {
		return "", err
	}
	out, err := json.Marshal(v)
	return string(out), err
}

func (r *Root) chooseCAList(cluster string, e kanidm.Entry) {
	r.app.OpenFile(ui.FileDialog{Title: attestationTitle, Filters: []ui.FileFilter{{Name: "JSON", Exts: []string{"json"}}}},
		func(path string, err error) {
			if err == nil && path == "" {
				return
			}
			var list string
			if err == nil {
				var data []byte
				if data, err = os.ReadFile(path); err == nil {
					list, err = checkCAList(data)
				}
			}
			if err != nil {
				r.app.Alert(attestationTitle, err.Error())
				return
			}
			r.app.ConfirmDanger(attestationTitle, "Replace the list of "+e.Get("name")+" on "+cluster+
				"? The old one cannot be read back or restored.", "Replace", func() { r.setCAList(cluster, e, list) })
		})
}

func (r *Root) clearCAList(cluster string, e kanidm.Entry) {
	r.app.ConfirmDanger(attestationTitle, "Clear any list of "+e.Get("name")+" on "+cluster+
		"? It cannot be read back or restored.", "Clear", func() { r.setCAList(cluster, e) })
}

// setCAList sets the list, or clears it when none is given.
func (r *Root) setCAList(cluster string, e kanidm.Entry, list ...string) {
	id := e.Get("uuid")
	enable := len(list) > 0 && !slices.Contains(e.Attrs["class"], "account_policy")
	r.run(cluster, attestationTitle, true, func(ctx context.Context, c *kanidm.Client) error {
		if enable {
			if err := c.AddAttr(ctx, kanidm.Group, id, "class", "account_policy"); err != nil {
				return err
			}
		}
		return c.SetAttr(ctx, kanidm.Group, id, attestationAttr, list...)
	}, func() {
		if len(list) > 0 {
			r.app.Toast(attestationTitle + " set")
		} else {
			r.app.Toast(attestationTitle + " cleared")
		}
	})
}
