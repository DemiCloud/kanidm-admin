# Decisions

Settled questions and why, so they are not re-investigated.

## Own REST client instead of shelling out to `kanidm`

The CLI is Rust and not always installed; parsing its output is brittle and cannot do the interactive auth steps (TOTP, passkey) inside a widget. The REST API is documented (OpenAPI) and stable at `/v1`. Revisit only if the API drops a feature the CLI keeps.

## One binary for window and terminal

DemiGlass picks the backend at run time (`-tags tui` compiles the terminal one in). One widget tree means the TUI is never a second-class port. The cost is a few hundred KB of tcell.

## DemiGlass pinned, no toolkit workarounds

DemiGlass is pre-1.0 and changes without notice, so `go.mod` pins a tag or pushed commit; a local `replace ../DemiGlass` is never committed. Missing features go into DemiGlass, not around it here.

## TOML config via pelletier/go-toml/v2

`kanidm-admin.toml` (short keys) holds clusters, the default cluster, the auto-login user and a `cache` flag. A copy next to the executable makes the app portable; otherwise it lives in the user config dir. TOML, not JSON: hand-edited. go-toml/v2 is pure Go and what most sibling projects already use.

## Token handling

Tokens come from `--token-file` or the environment, never a flag (visible in `ps`). Interactive login (password, TOTP, passkey) happens in the app. Session tokens are held in memory unless the config sets `cache = true`: then read-only sessions are also kept in `state/sessions.bin`, encrypted (see "Secrets at rest"). Write-mode tokens are never written, and neither is a session that can already write at sign-in (server-generated passwords such as `idm_admin`'s).

A `--token-file` or environment token is bound to one cluster: the default one, else the first connected. Switching clusters must not hand it to another server.

Redirects are not followed by the API client: a token or password would travel with them. Image addresses must be `https://` and may only redirect to `https://`.

Server URLs must be `https://`, both when the config loads and in the cluster editor: passwords and tokens go to them.

## Secrets at rest: OS keyring

Saved sessions, and an undo history if it outlives the app, are encrypted with a key held by the OS (DPAPI on Windows, Secret Service on Linux). Where there is no keyring, keep them in memory only; never write a key file beside the data. A local key file adds nothing over a user-only file. This does not protect against malware running as the same user.

Sessions use `DemiBase/secret`. The plaintext `tokens.json` of 0.1.x is deleted at start, not migrated: signing in once is cheaper than a migration path. Two running instances that save at the same moment can lose one session, which costs a sign-in.

## State follows doszer

Config is what the user writes; state is what the app records. State goes in `state/` beside a portable config, else `$XDG_STATE_HOME/kanidm-admin` on Linux, `%LOCALAPPDATA%\kanidm-admin` on Windows and the user config directory elsewhere: `window.json` (size, maximized, last tab, view options, columns) and `sessions.bin`. Same layout and names as `doszer`.


## Preview before saving is opt-in

Settings > Preview changes (off by default, kept in `window.json`) lists what the multi-field save forms will write. Single cell edits and writes that already confirm are not previewed.

## A copied secret is cleared

`reveal`'s Copy uses `SetClipboardSecret` and empties the clipboard after a minute if it still holds the secret. The terminal answers a clipboard read late, so the timer asks first and looks half a second later.

## A 429 is retried

A request answered 429 was not processed, so writes are sent again too: at most twice, waiting what `Retry-After` asks, and not at all past ten seconds.

## Undo history is memory-only

Edit > Undo (Ctrl+Z) reverses writes made in this run; the list is not saved, so nothing about entries lands on disk. Undo reads the entry again first and refuses if the values are no longer what this app wrote. Enabling account policy on a group is undone with its class, unless the group has other policy attributes by then (checked against 1.12.4). Not recorded: passwords, secrets, tokens, reset links, POSIX settings, the password badlist, sync accounts, domain settings and reviving from the recycle bin. Editing a cluster's name or URL, or removing it, drops its history. A new URL or removal also drops what was saved to sign in at the old one. Sign out does not count as a cluster switch: a secret or an undo step still on its way is discarded, a write is still reported.

## Application log

The app logs its own writes, sign-ins, sign-outs and errors as JSON events (newest 1000) in `state/log.bin`, encrypted like saved sessions, memory only without a keyring, never in plain text except by Export. Successful reads are not logged. There is one log for all clusters; sign-out keeps it, and it has no age limit.

No free text from outside goes in. An error is a code from a fixed set (HTTP status, the server's error code only if it looks like one, a network or certificate class); messages are not copied, since they quote URLs, file paths, answers and typed values. Paths lose queries, SSH key tags and anything like a token. The username of a sign-in is recorded only once the server has accepted it, as it may be a password typed in the wrong field. The diagnostic report further replaces every name in a path and leaves out clusters, accounts and operation labels.

Requests are observed in `internal/kanidm` (`Client.Observe`), so new calls are logged without doing anything. Two running instances overwrite each other's log.

## Goal: parity with Kanidm administration

The app should do everything an administrator can do with the `kanidm` CLI or the API, except what is decided out:

- Setting credentials for people. An administrator sees and removes them, or sends a reset link.
- Things only a user can do for their own account, application passwords among them.
- Turning a service account into a person (deprecated upstream).
- A Sessions tab on people: by default only the person sees their own sessions, so it was empty for administrators. Service accounts keep theirs.

Not possible over the API, so not offered: showing a person's sessions to anyone else, custom access controls, writing `denied_name` from 1.10, reading back the WebAuthn attestation CA list, and browsing the schema.

The schema (`/v1/schema`, `/scim/v1/Class` and `Attribute`, raw search) comes back
empty for everyone from 1.11; up to 1.10 only `admin` sees it, and raw search
covers that. So there is no schema browser.

- Wayland app_id is `io.github.demicloud.kanidm-admin` (not the binary name); the window icon is sent over xdg-toplevel-icon-v1 (DemiGlass v0.45.0, KWin 6.3+). No desktop file is shipped.
