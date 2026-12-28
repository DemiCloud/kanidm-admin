package app

import "time"

// clipboardTTL is how long a copied secret stays on the clipboard.
var clipboardTTL = time.Minute

const clipboardReply = 500 * time.Millisecond

// copySecret copies a secret and later clears it, unless something else has
// been copied since.
func (r *Root) copySecret(v string) {
	r.clearSecret()
	r.app.SetClipboardSecret(v)
	r.secret = v
	r.stopClear = r.app.Every(clipboardTTL, func() {
		r.stopClear()
		// A terminal answers a clipboard read late: ask, then look.
		r.app.Clipboard()
		r.stopClear = r.app.Every(clipboardReply, r.clearSecret)
	})
}

// clearSecret empties the clipboard if it still holds a copied secret.
func (r *Root) clearSecret() {
	if r.stopClear != nil {
		r.stopClear()
		r.stopClear = nil
	}
	if r.secret != "" && r.app.Clipboard() == r.secret {
		r.app.SetClipboard("")
	}
	r.secret = ""
}
