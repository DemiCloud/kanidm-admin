package app

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/DemiCloud/DemiGlass/ui"
	"github.com/DemiCloud/kanidm-admin/internal/kanidm"
)

const keyDataAttr = "key_internal_data"

// keyUses names the kinds of key, by what the server calls their algorithm.
var keyUses = map[string]string{
	"jws_es256": "Signing (ES256)", "jws_rs256": "Signing (RS256)", "jws_hs256": "Signing (HS256)",
	"jwe_a128gcm": "Encryption (A128GCM)", "jwe_a256gcm": "Encryption (A256GCM)",
}

// parseKey splits `id: status usage from` into the columns of a key list; from
// is in seconds, 0 for a key that was never rotated in.
func parseKey(v string) (item, bool) {
	id, rest, ok := strings.Cut(v, ":")
	p := strings.Fields(rest)
	if !ok || len(p) != 3 {
		return item{}, false
	}
	use := p[1]
	if n, ok := keyUses[use]; ok {
		use = n
	}
	from := ""
	if s, err := strconv.ParseInt(p[2], 10, 64); err == nil && s > 0 {
		from = unixTime(s)
	}
	return item{id, []string{id, use, p[0], from}}, true
}

func keyColumns() []ui.Column {
	return []ui.Column{{Title: "Key ID", Width: 130}, {Title: "Use", Width: 200}, {Title: "Status", Width: 80}, {Title: "Valid from", Width: 150}}
}

// keyItems are the rows for key values: keys in use first, the newest of them
// at the top.
func keyItems(values []string) []item {
	var out []item
	for _, v := range values {
		if it, ok := parseKey(v); ok {
			out = append(out, it)
		}
	}
	slices.SortStableFunc(out, func(a, b item) int {
		if av, bv := a.cols[2] == "valid", b.cols[2] == "valid"; av != bv {
			if av {
				return -1
			}
			return 1
		}
		return strings.Compare(b.cols[3], a.cols[3])
	})
	return out
}

// clientKeyList shows the keys a client's tokens are signed and encrypted with.
func (r *Root) clientKeyList(cluster string, e kanidm.Entry) *manager {
	name, uuid := e.Get("name"), e.Get("uuid")
	m := r.newManager(cluster, "Rotate Keys", keyColumns(),
		func(ctx context.Context, c *kanidm.Client) ([]item, error) {
			got, err := clientEntry(ctx, c, uuid)
			return keyItems(got.Attrs[keyDataAttr]), err
		},
		func() {
			r.app.ConfirmDanger("Rotate keys", "Make new keys for "+name+" on "+cluster+"? Tokens signed with the old ones stay valid. It cannot be undone.", "Rotate", func() {
				r.run(cluster, "Rotate keys", true, func(ctx context.Context, c *kanidm.Client) error {
					return c.RotateKeys(ctx, name, time.Now())
				}, nil)
			})
		},
		func(key string) {
			r.app.ConfirmDanger("Revoke key", "Revoke key "+key+" of "+name+" on "+cluster+"? Tokens made with it stop working at once. It cannot be undone.", "Revoke", func() {
				r.run(cluster, "Revoke key", true, func(ctx context.Context, c *kanidm.Client) error {
					return c.RevokeKey(ctx, name, key)
				}, nil)
			})
		})
	m.removeName = "Revoke"
	return m
}
