package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/DemiCloud/DemiBase/webauthn"
	"github.com/DemiCloud/DemiGlass/ui"
	"github.com/DemiCloud/kanidm-admin/internal/kanidm"
)

// asserter signs a WebAuthn request (the server's options) with a passkey or
// security key and returns the PublicKeyCredential. Nil where the platform
// offers none. prompts ask for a key's PIN and touch on Linux.
type asserter func(ctx context.Context, origin string, options []byte, prompts webauthn.Prompts) ([]byte, error)

// authenticate runs the auth state machine for user. code is the optional
// one-time code: all digits is a TOTP code, anything else a backup code.
// With assert, an account with a passkey signs in when the password is empty.
func authenticate(ctx context.Context, c *kanidm.Client, user, pass, code string, privileged bool, assert asserter, prompts webauthn.Prompts) (string, error) {
	a, st, err := c.StartAuth(ctx, user, privileged)
	if err != nil {
		return "", &startError{err}
	}
	has := func(list []string, s string) bool {
		for _, x := range list {
			if x == s {
				return true
			}
		}
		return false
	}
	code = strings.TrimSpace(code)
	n, notTOTP := strconv.Atoi(code)
	mech := ""
	switch {
	case assert != nil && pass == "" && has(st.Choose, "passkey"):
		mech = "passkey"
	case assert != nil && pass == "" && code == "":
		return "", safeError("this account has no passkey: enter the password")
	case code != "" && notTOTP != nil && has(st.Choose, "passwordbackupcode"):
		mech = "passwordbackupcode"
	case code != "" && has(st.Choose, "passwordmfa"):
		mech = "passwordmfa"
	case has(st.Choose, "password"):
		mech = "password"
	case assert != nil && has(st.Choose, "passkey"):
		mech = "passkey"
	case has(st.Choose, "passwordmfa"):
		return "", safeError("this account needs a one-time code")
	default:
		return "", fmt.Errorf("unsupported sign-in methods: %s", strings.Join(st.Choose, ", "))
	}
	st, err = a.Begin(ctx, mech)
	for i := 0; err == nil && i < 4; i++ {
		switch {
		case st.Finished:
			return st.Token, nil
		case st.Denied != "":
			return "", deniedError(st.Denied)
		case has(st.Allowed, "totp"):
			if notTOTP != nil {
				return "", safeError("enter the six-digit code")
			}
			st, err = a.Cred(ctx, "totp", n)
		case has(st.Allowed, "backupcode"):
			st, err = a.Cred(ctx, "backupcode", code)
		case has(st.Allowed, "password"):
			st, err = a.Cred(ctx, "password", pass)
		case assert != nil && has(st.Allowed, "passkey"):
			signed, e := assert(ctx, c.Origin(), st.Challenges["passkey"], prompts)
			if e != nil {
				return "", e
			}
			st, err = a.Cred(ctx, "passkey", json.RawMessage(signed))
		default:
			return "", fmt.Errorf("unsupported credential: %s", strings.Join(st.Allowed, ", "))
		}
	}
	if err != nil {
		return "", err
	}
	if st.Finished {
		return st.Token, nil
	}
	if st.Denied != "" {
		return "", deniedError(st.Denied)
	}
	return "", errors.New("sign-in did not finish")
}

// login opens the sign-in dialog. privileged asks for a write session.
// done runs on the UI goroutine after a successful sign-in.
func (r *Root) login(privileged bool, done func()) {
	title, note := "Sign in", r.onActive("Cluster: ")
	if privileged {
		title, note = "Enter write mode"+r.onActive(" on "), "Signed in. Enter credentials again to allow changes."
	}
	r.signIn(title, note, privileged, done)
}

// onActive names the active cluster after prefix, or is "" without one.
func (r *Root) onActive(prefix string) string {
	if name, _, _ := r.snapshot(); name != "" {
		return prefix + r.clusterLabel(name)
	}
	return ""
}

// expired is login for a session the server no longer accepts.
func (r *Root) expired(done func()) {
	note := "Sign in again to continue." + r.onActive("\nCluster: ")
	r.signIn("Session expired", note, false, done)
}

func (r *Root) signIn(title, note string, privileged bool, done func()) {
	user0 := r.cfg.User
	if user0 == "" {
		r.mu.Lock()
		user0 = r.who
		r.mu.Unlock()
	}
	name, secret := text("Username", user0, "username"), secretText("Password")
	otp := text("One-time code", "", "only if enabled")
	user, pass, code := &name.field, &secret.field, &otp.field
	assert := r.assert
	epoch := r.connection()
	form := &formView{inputs: []*input{name, secret, otp}, note: note}
	if user.Text != "" {
		form.first = 1
	}
	var d *ui.Dialog
	busy := false
	cancelled := false // the dialog was dismissed; UI goroutine only
	stop := context.CancelFunc(func() {})
	// attempt signs in; assert answers a passkey, on a phone if phone.
	attempt := func(assert asserter, phone bool) {
		if busy {
			return
		}
		r.mu.Lock()
		client, now := r.client, r.epoch
		r.mu.Unlock()
		if now != epoch {
			d.Close()
			r.app.Alert(title, clusterChanged)
			return
		}
		if client == nil {
			d.Close()
			return
		}
		busy, form.note = true, "Signing in..."
		u, p, c := strings.TrimSpace(user.Text), pass.Text, code.Text
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute) // time to touch a key
		stop = cancel
		prompts := r.keyPrompts(func(line string) {
			if busy {
				form.note = line
			}
		})
		closePhone := func() {}
		if phone {
			prompts.Hybrid, closePhone = r.phonePrompts(cancel)
		}
		on, _, _ := r.snapshot()
		go func() {
			defer cancel()
			start := time.Now()
			tok, err := authenticate(ctx, client, u, p, c, privileged, assert, prompts)
			took, account := time.Since(start), u
			if err == nil {
				// Logged as the server names the account, like every other event.
				if self, selfErr := client.WithToken(tok).Self(ctx); selfErr == nil {
					account = self.SPN
				}
			}
			r.logSignIn(on, epoch, account, privileged, took, err)
			r.app.Post(func() {
				closePhone()
				if cancelled {
					return
				}
				if r.connection() != epoch { // the token is for the cluster left
					d.Close()
					return
				}
				busy = false
				if err != nil {
					form.note = withAdvice(err.Error(), err)
					if phone && errors.Is(err, context.Canceled) {
						form.note = ""
					}
					pass.Text = ""
					return
				}
				d.Close()
				r.setToken(tok, privileged)
				if done != nil {
					done()
				}
			})
		}()
	}
	submit := func() { attempt(assert, false) }
	pass.OnEnter, code.OnEnter, user.OnEnter = submit, submit, submit
	passkey := func(label string, assert asserter, phone bool) button {
		return button{label, func() {
			if strings.TrimSpace(user.Text) == "" {
				form.note = "Enter your username first."
				return
			}
			pass.Text, code.Text = "", ""
			attempt(assert, phone)
		}}
	}
	rows := 3
	if assert != nil {
		rows++
		form.buttons = []button{passkey("Sign in with passkey", assert, false)}
	}
	d = &ui.Dialog{Title: title, Body: form, BodySize: ui.Size{W: 440, H: formHeight(rows) + 40}} // room for progress or an error
	d.Right = []ui.DialogButton{
		{Label: "Cancel", Cancel: true, Do: func() { cancelled = true; stop() }},
		{Label: "OK", Default: true, Keep: true, Do: submit},
	}
	d.Open(r.app)
	// Looking for Bluetooth can block, so the phone button arrives later.
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if r.phoneReady(ctx) != nil {
			return
		}
		r.app.Post(func() {
			if len(form.buttons) == 0 {
				d.BodySize.H += formHeight(1)
			}
			form.buttons = append(form.buttons, passkey("Sign in with phone", r.phone, true))
			r.app.Invalidate()
		})
	}()
	r.mu.Lock()
	cache := r.cache
	r.mu.Unlock()
	if cache != nil && !privileged { // a write session is never kept
		go func() {
			if cache.persists() {
				return
			}
			r.app.Post(func() {
				form.warning = noKeyring
				d.BodySize.H += 40
			})
		}()
	}
}

// signOut ends the session: unlike Disconnect, it also has the server drop it
// and forgets the saved token, so the next connection asks who you are.
func (r *Root) signOut() {
	r.mu.Lock()
	client, active, key, cache := r.client, r.active, r.cacheKey(), r.cache
	who, ver := r.who, r.ver
	if client == nil {
		r.mu.Unlock()
		return
	}
	r.client, r.who, r.write = client.WithToken(""), "", false
	earlier := r.earlier[key]
	delete(r.earlier, key)
	r.mu.Unlock()
	// Nothing of this session is left for the next one to see or undo.
	if r.outs == nil {
		r.outs = map[string]int{}
	}
	r.outs[key]++
	r.managers = nil
	r.clearSecret()
	r.history = slices.DeleteFunc(r.history, func(c *change) bool { return c.cluster == active })
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		tokens := append([]string{client.Token()}, earlier...)
		var errs []error
		if cache != nil {
			// It may be from an earlier run of the app.
			if saved := cache.Get(key); saved != "" && !slices.Contains(tokens, saved) {
				tokens = append(tokens, saved)
			}
			if err := cache.Put(key, ""); err != nil {
				errs = append(errs, fmt.Errorf("the saved sign-in was not removed: %w", err))
			}
		}
		for _, t := range tokens {
			// A session the server already rejects needs no ending.
			if err := client.WithToken(t).Logout(ctx); err != nil && !kanidm.Rejected(err) {
				errs = append(errs, fmt.Errorf("the server did not end the session: %w", err))
			}
		}
		r.logSignOut(active, who, ver, errs)
		if err := errors.Join(errs...); err != nil {
			r.app.Post(func() { r.app.Alert("Sign out", err.Error()) })
		}
	}()
}

// noKeyring warns that "Keep me signed in" cannot be honoured.
const noKeyring = "No keyring: the session ends when the app closes."

// notSaved says why "Keep me signed in" did not keep this session.
const notSaved = "Sessions with immediate write access are not saved."

// setToken switches the active client to token. Only a read-only token is
// cached; one asked for write mode, or able to write now, stays in memory.
func (r *Root) setToken(token string, write bool) {
	r.mu.Lock()
	key := r.cacheKey()
	// Only user sessions: an API token from --token-file is not one to end.
	if old := r.client.Token(); old != token {
		if _, ok := kanidm.ParseSession(old); ok {
			if r.earlier == nil {
				r.earlier = map[string][]string{}
			}
			r.earlier[key] = append(r.earlier[key], old)
		}
	}
	r.client = r.client.WithToken(token)
	r.write = write
	client, cache := r.client, r.cache
	r.mu.Unlock()
	s, ok := kanidm.ParseSession(token)
	switch {
	case cache == nil || write:
	case ok && s.CanWrite(time.Now()):
		r.app.Alert("Sign-in not saved", notSaved)
	default:
		_ = cache.Put(key, token)
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		self, err := client.Self(ctx)
		r.app.Post(func() {
			r.mu.Lock()
			defer r.mu.Unlock()
			if r.client == client && err == nil {
				r.who = self.SPN
			}
		})
	}()
}

// Reauth asks for write mode when err says the session is read-only, then
// runs retry. It reports whether err was a write-mode problem; if not, the
// caller handles err itself.
func (r *Root) Reauth(err error, retry func()) bool {
	if !kanidm.NeedsWrite(err) {
		return false
	}
	r.login(true, retry)
	return true
}

// resume runs once the server answers: use a token already held (flag or
// cache) if it still works, else ask the user to sign in.
func (r *Root) resume(client *kanidm.Client, epoch int) {
	tok := client.Token()
	r.mu.Lock()
	now, key, cache := r.epoch, r.cacheKey(), r.cache
	r.mu.Unlock()
	if now != epoch {
		return
	}
	if tok == "" && cache != nil {
		tok = cache.Get(key)
		client = client.WithToken(tok)
	}
	if tok == "" {
		r.app.Post(func() {
			if r.connection() == epoch {
				r.login(false, nil)
			}
		})
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	self, err := client.Self(ctx)
	r.app.Post(func() {
		r.mu.Lock()
		if r.epoch != epoch {
			r.mu.Unlock()
			return
		}
		if err == nil {
			r.client, r.who = client, self.SPN
			r.mu.Unlock()
			return
		}
		r.mu.Unlock()
		// The saved token stays until a sign-in replaces it, so that the next
		// start still says the session expired.
		if kanidm.Rejected(err) {
			r.expired(nil)
			return
		}
		r.signIn("Sign in", "Could not check the saved session: "+err.Error(), false, nil)
	})
}

// cacheKey identifies the active cluster in the token cache by its URL, so
// renaming a cluster in the config keeps its session. Caller holds r.mu.
func (r *Root) cacheKey() string { return r.keyOf(r.active) }

// keyOf is cacheKey for the named cluster.
func (r *Root) keyOf(cluster string) string {
	if cl, ok := r.cfg.Cluster(cluster); ok {
		return cl.URL
	}
	return cluster
}
