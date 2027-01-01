# kanidm-admin

[![CI](https://github.com/DemiCloud/kanidm-admin/actions/workflows/ci.yml/badge.svg)](https://github.com/DemiCloud/kanidm-admin/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/DemiCloud/kanidm-admin)](https://github.com/DemiCloud/kanidm-admin/releases/latest)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue)](LICENSE)

A desktop and terminal administration client for
[Kanidm](https://github.com/kanidm/kanidm), written in Go. It manages users,
groups and OAuth2 clients on one or more servers through the Kanidm REST API.

One program provides both interfaces: a native window, and the same layout in a
terminal for work over SSH.

![The overview of a server: its state, what it holds and accounts about to expire.](docs/screenshots/overview.png)

![The user list.](docs/screenshots/users.png)

![A group's "Managed by" drop-down, filtering groups and accounts as you type.](docs/screenshots/managed-by.png)

![An OAuth2 client's settings.](docs/screenshots/oauth2-client.png)

![The scope maps of an OAuth2 client.](docs/screenshots/oauth2-scopes.png)

![The claim maps of an OAuth2 client.](docs/screenshots/oauth2-claims.png)

![A preview of the token claims an OAuth2 client would receive for a person.](docs/screenshots/oauth2-preview.png)

![The application log, listing sign-ins, changes and refused requests.](docs/screenshots/log.png)

In a terminal:

![The overview in a terminal.](docs/screenshots/tui-overview.png)

![The user list in a terminal.](docs/screenshots/tui-users.png)

![The group list in a terminal.](docs/screenshots/tui-groups.png)

![An OAuth2 client's settings in a terminal.](docs/screenshots/tui-oauth2-client.png)

The screenshots show sample data.

## Features

- **Overview** of each server: node reachability, TLS certificate, object
  counts, and accounts that have expired or expire within 30 days.
- **Users and service accounts**: profile, validity period, group membership,
  POSIX settings, SSH keys, client certificates, API tokens, RADIUS secrets,
  service account login sessions, credential reset links with a QR code, and
  lockout reset.
- **Groups**: list or tree view, members, POSIX settings and account policy, including
  the attestation CA list for security keys.
- **OAuth2 clients**: confidential and public clients, redirect URLs, scope and
  claim maps, images, client secrets and keys, and a preview of the token claims a
  person would receive.
- **Applications** that use passwords of their own, such as for LDAP.
- **Sync accounts**, domain settings, the password badlist and the denied names
  list.
- **Server**: the message queue, a test message to a person, and feature
  switches (KanIDM 1.12).
- **Raw entries**: search, create, modify and delete any entry as JSON.
- **Export** of the membership graph (Mermaid or Graphviz) and of the server's
  API description.
- **Recycle bin**: restore deleted entries.
- **Editing in place**, with search filters, selectable columns and undo.
- **Several servers** in one configuration, switched from **File > Connect**.
- **Themes**: follows the desktop, or dark, light or high contrast.
- **Read-only by default**: write access is requested only when a change needs it.

## Install

Download a binary for Linux or Windows (amd64), or an app for macOS, from the
[releases page](https://github.com/DemiCloud/kanidm-admin/releases). Each release
includes SHA-256 checksums and a CycloneDX SBOM for every binary.

```sh
sha256sum --check --ignore-missing checksums.txt
chmod +x kanidm-admin_linux_amd64
```

On macOS, unzip `kanidm-admin_darwin_arm64.zip` (Apple silicon) or
`kanidm-admin_darwin_amd64.zip` (Intel). The app is not signed or notarised, so
macOS blocks it until you allow it in **System Settings > Privacy & Security**.
Passkeys and security keys do not work on macOS, and the app has not been tried
on a Mac by hand.

To build from source, with Go 1.26 or later:

```sh
make build      # build/kanidm-admin
make windows    # build/kanidm-admin.exe
```

## Quick start

1. Run `kanidm-admin`, or `kanidm-admin --tui` for the terminal interface.
2. Choose **Settings > Edit clusters… > Add Cluster** and enter a name and the server URL, such as
   `https://idm.example.com`.
3. Sign in with your username, password and, if enabled, one-time code.

You can also sign in with a passkey or security key: enter your username and
choose **Sign in with passkey**. On Windows, follow the Windows prompt. On Linux
this needs a FIDO2 USB security key and the FIDO udev rules (systemd 252 or
later, or `libfido2`); password-manager passkeys on the computer do not work
there.

For a passkey on a phone, choose **Sign in with phone** and scan the QR code.
It needs Bluetooth on the computer and on the phone, and is shown only where
Bluetooth is available (Windows and Linux; not yet tested on Linux).

**File > Sign out** ends the session on the server and forgets the saved sign-in.
**File > Disconnect** keeps it, so reconnecting does not ask again.

## Testing

kanidm-admin is used to manage a live, multi-node, highly available Kanidm
cluster. Changes are also covered by automated tests:

- `make test` runs the unit tests against fake servers.
- `make compat` downloads published Kanidm server images, runs throwaway
  replicating pairs on the loopback interface and exercises sign-in, reads,
  writes, undo and replication against them. The automated tests never touch a
  real deployment.

The [compatibility matrix](https://github.com/DemiCloud/kanidm-admin/wiki/Compatibility)
lists the Kanidm releases tested.

## Security

- TLS certificates are verified; only the `--insecure` flag, meant for
  troubleshooting, turns this off.
- Passwords and one-time codes are never saved.
- Sessions stay in memory unless **Keep me signed in** is on. They are then
  encrypted, under a key held by DPAPI (Windows), the Secret Service keyring
  (Linux) or the login keychain (macOS).
- Write-mode sessions are never saved.
- Disconnecting or closing the application does not revoke a session; **Sign
  out** does.
- The application keeps a log of changes, sign-ins and errors (the **Application Log** tab),
  without passwords, tokens or request and answer bodies. It is saved only
  encrypted, and not at all without a keyring. No plain-text log file or crash
  report is written. An exported log is plain text.

[Security](https://github.com/DemiCloud/kanidm-admin/wiki/Security) has the
details and the limits.

## Documentation

- [User guide](https://github.com/DemiCloud/kanidm-admin/wiki)
- [Changelog](CHANGELOG.md)
- [Developer notes](docs/dev)
- [Contributing](CONTRIBUTING.md), [support](SUPPORT.md) and [security policy](SECURITY.md)

## License

MIT. See [LICENSE](LICENSE).
