# Changelog

Notable changes in each release.

## Unreleased

- Changed: saving the configuration no longer keeps a `.bak` copy of the previous file.

## v0.10.0 - 2027-01-01

Safer saves, an application log and passkey sign-in on a phone.

- New: sign in with a passkey on a phone.
- New: preview changes before saving, and list the undo history.
- New: keep an application log, with a diagnostic report and advice on errors. It is saved only encrypted.
- New: the cluster being changed is shown in the window title, status bar and sign-in prompts, with an optional label and colour per cluster.
- New: a copied secret is cleared from the clipboard after a minute.
- New: a warning for a Kanidm version that has not been tested.
- Fixed: a save no longer overwrites another admin's change.
- Fixed: a failed save reloads and says when it may have been applied.
- Fixed: a request refused for being too frequent (429) is sent again.
- Fixed: several gaps in undo.
- Fixed: secrets, undo records and "Managed by" names no longer carry over after sign out or a change of connection.
- Fixed: changing a cluster's URL forgets its saved sign-in.
- Fixed: exported files are replaced atomically and kept private.
- Fixed: the window icon shows on Wayland.

## v0.9.0 - 2026-12-27

Easier images and lockout reset.

- New: reset a person's lockout after failed sign-ins (Kanidm 1.9 or later).
- New: drag images straight from a web browser.
- New: images over the server's size limits are resized before upload. SVGs and animated GIFs are not resized, and the app says why.
- Fixed: images dragged from a browser on Windows are accepted.
- Changed: the image drop zone covers only the image and its field.
- Changed: the server panel on the overview is titled Cluster.

## v0.8.0 - 2026-12-27

Token preview, applications, domain settings and more administration.

- New: preview the claims an OAuth2 client receives for a chosen person.
- New: manage OAuth2 client keys, device sign-in and refresh token lifetime.
- New: list, add, change and delete applications.
- New: edit domain settings, keys and image.
- New: edit sync accounts and force a refresh from their source.
- New: manage client certificates of people.
- New: set and clear a group's attestation CA list.
- New: message queue, test messages and server features.
- New: raw entries, membership graph export and API description.
- Changed: the Sessions tab is gone for people; the server shows a person's sessions only to that person. Service accounts keep it.
- Changed: shorter help texts and notices.

## v0.7.1 - 2026-12-24

Saved sign-ins on macOS.

- New: on macOS, Keep me signed in now works, with the key in your login keychain.

The key is read through `/usr/bin/security`, so other programs run by your user can read it too. Passkeys and security keys do not work on macOS. The macOS apps are not signed or notarised, so macOS blocks them until you allow them in System Settings > Privacy & Security. They have not been tried on a Mac by hand.

## v0.7.0 - 2026-12-24

macOS builds, and credentials you can see and remove.

- New: macOS app bundles for Apple silicon and Intel (macOS 12 or later).
- New: see and remove credentials; a service account's password and API tokens share one Credentials tab.
- New: see the login sessions of service accounts.
- Changed: plainer wording for session and token access and expiry.
- Fixed: generating a password no longer claims to replace one unless one is known to be set.

## v0.6.1 - 2026-12-23

A fix for signing out, and better keyboard and clipboard handling.

- Fixed: sign out now ends earlier sessions when no sign-in is saved.
- Fixed: text fields under an open dialog no longer take focus or keys.
- New: dead keys and the Compose key type text on X11.
- New: middle-click pastes the primary selection into editable drop-downs.
- Docs: testing, security and compatibility with Kanidm 1.8 to 1.13-dev.

## v0.6.0 - 2026-12-23

A Settings menu with themes, and easier editing of clusters and claim and scope maps.

- New: Settings menu, with a settings dialog and dark, light and high contrast themes.
- New: clusters are managed in one dialog under Settings, with node chips.
- New: edit scope and claim maps in place, choosing the group from a filtered list.
- New: scopes and claim values are shown as removable chips.
- New: hover help for options, and a software bill of materials under Help.
- Changed: sign in from the File menu; write mode says why it asks for credentials again.
- Fixed: the app now says when a sign-in cannot be saved; every account tab name is visible.

## v0.5.0 - 2026-12-23

More OAuth2 client, account and policy management, and security fixes.

- New: OAuth2 client settings, claim maps and images, in a tabbed dialog.
- New: list and revoke a person's login sessions.
- New: password badlist editor and denied names view.
- New: search limits and password fallback in group account policy.
- New: RADIUS secrets and sync accounts.
- Security: redirects are no longer followed, a `--token-file` token is only sent to its own cluster, image URLs must be https, and writable sessions are not cached.
- Fixed: undo no longer writes to a different server or a renamed OAuth2 client; group renames ask for confirmation.

## v0.4.0 - 2026-12-23

Passkey sign-in and sign out.

- New: sign in with a passkey or security key on Windows. Linux does not offer it yet.
- New: File > Sign out ends the session on the server and forgets the saved sign-in.
- Fixed: cancelling the sign-in dialog did not cancel the sign-in.

## v0.3.1 - 2026-12-23

Sign-in fixes.

- Fixed: signing in with a backup code did not work.
- Fixed: after a normal sign-in the app reported write access the session did not have, and a refused change showed an error instead of offering write mode.

## v0.3.0 - 2026-12-23

New dialogs for accounts and groups.

- View and edit an account or a group in one tabbed dialog.
- Add an account to several groups at once.
- Manage POSIX settings in their own tab.
- Pick validity dates from a calendar; an invalid date is now refused.
- Clearer button labels.
- Fixed: cancelling "Remove POSIX" now leaves POSIX switched on.
- The [user guide](https://github.com/DemiCloud/kanidm-admin/wiki) has been rewritten.

## v0.2.0 - 2026-12-23

New features since 0.1.1, mostly around editing and sign-in.

**Upgrading:** the unencrypted `tokens.json` of 0.1.x is deleted, so you sign in once. Saved sessions are now encrypted with a key held by the operating system. Without a keyring (often WSL, SSH and headless machines, and macOS) a session lasts only until the app closes.

- Edit text, POSIX and login shell cells directly in the tables; POSIX can now be removed from people and groups.
- "Managed by", members and "Add to group" are picked from drop-downs that filter as you type.
- Edit > Undo reverses most changes made since the app started.
- Inherited access, privileged groups and accounts about to expire are shown.
- Password reset links are also shown as a QR code.
- The certificate check is shown, and an expired session says so.
- Each binary now has a CycloneDX SBOM.

## v0.1.1 - 2026-12-22

Fixes from review of 0.1.0.

**Breaking:** a config file with an `http://` (or scheme-less) cluster URL now fails to load. 0.1.0 would send passwords and tokens unencrypted to a hand-edited `http://` address.

- Cluster and node addresses must be `https://`.
- A save that only partly succeeds now says what was saved and what was not confirmed.
- Destructive confirmations name the cluster they act on.
- `--insecure` shows a warning bar.

This is still an early draft that is largely untested against a real server, so take care with anything that writes. Not yet verified on Windows: search, window position restore, title bar drag and resize, write actions, the terminal layout and the exe icon.

## v0.1.0 - 2026-12-22

First release. This is an early draft that is largely untested against a real server, so take care with anything that writes.

Not yet verified on Windows: search, window position restore, title bar drag and resize, write actions, the terminal layout and the exe icon.
