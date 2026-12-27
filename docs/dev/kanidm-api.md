# KanIDM API facts

Verified against the KanIDM docs (`book/src`) and source (`proto`, `server/core/src/https`) at 1.13.0-dev. Re-check against the server version in use; the API is versioned `/v1` but still moves. `make compat` checks the calls against throwaway servers (1.8.6 to 1.12.4 and 1.13.0-dev pass, except that 1.8 has no `oauth2_consent_prompt_enable`; 1.9.4 also accepts changes to `denied_name`; `VERSIONS="..."` picks releases). Those releases send no `X-KANIDM-VERSION` on `/status`.

## Membership

A person or group entry lists every group it is in under `memberof`, inherited ones too; `directmemberof` has the direct ones. Privileged groups are members of `idm_high_privilege`.

## Transport

- HTTPS only. Default `127.0.0.1:8443`. The `domain` and `origin` server settings must match or WebAuthn and OAuth2 break.
- JSON bodies. Schema: `/docs/v1/openapi.json`, UI at `/docs/swagger-ui`.
- `GET /status` needs no auth and returns `true` when ready.
- Response headers: `X-KANIDM-OPID` (request id, log it), `X-KANIDM-VERSION`.

## Authentication

- `POST /v1/auth`, a state machine. Steps: `{"step":{"init":"<name>"}}` or `init2` (`username`, `issue`: `token`|`cookie`, `privileged`), then `{"step":{"begin":"<mech>"}}`, then `{"step":{"cred":{"password":"..."}}}` (also `totp`, `backupcode`, `securitykey`, `passkey`, `anonymous`).
- The first answer sets the `X-KANIDM-AUTH-SESSION-ID` header; send it on every later step.
- States: `choose` (mechanisms), `continue` (allowed challenges), `denied`, `success` (the bearer token). Mechanisms: `anonymous`, `password`, `passwordbackupcode`, `passwordmfa` (TOTP), `passwordsecuritykey`, `passkey`, `oauth2trust`.
- Use the token as `Authorization: Bearer <token>`. `GET /v1/auth/valid` checks it; `GET /v1/logout` ends it.
- A user token is a compact JWS. Its payload has `expiry` (unix seconds, omitted if none) and `purpose`: `"readonly"` or `{"readwrite":{"expiry":N}}`. Only a non-null `N` in the future means write access; `"expiry":null` is a session that may re-authenticate to write. The app reads it for display and to decide whether a 403 should offer write mode (`session.go`).
- With `passkey`, `continue` carries `{"passkey": RequestChallengeResponse}` and the answer is `{"cred":{"passkey": PublicKeyCredential}}`; the signed origin must be the server's configured `origin`. On 1.12.4 security keys enrol as passkeys (`passkeyinit`/`passkeyfinish`); there is no `securitykeyinit`.
- With `passwordbackupcode` the server asks for `backupcode` first; each code works once.
- Service accounts use an API token (`/v1/service_account/{id}/_api_token`): read-only unless generated with read-write.

## Privilege model

- Sessions are read-only by default (an account with a server-generated password, such as `idm_admin` after `recover-account`, gets write access on every sign-in). `POST /v1/reauth` (or `init2` with `privileged: true`) gives write access for `privilege-expiry` (at most 1 hour), then it drops back. A write without it is a 403.
- Roles: `admin` (config, schema, integrations; not people), `idm_admin` (people, groups), `idm_high_privilege` (taint that stops service desk resetting those accounts). Anonymous sees little and no PII.

## Endpoints the app will use

Ids in paths are name, SPN or uuid; prefer uuid. `/v1/service_account/{id}/_into_person` is deprecated upstream and will not be used.

| Area | Routes |
|---|---|
| Self | `/v1/self`, `/v1/self/_applinks` |
| Persons | `/v1/person`, `/v1/person/{id}`, `.../_attr/{attr}`, `/v1/person/_search/{id}`, `.../_unix`, `.../_ssh_pubkeys`, `.../_credential/_status`, `.../_credential/_update_intent[/{ttl}]` (reset token), `.../_update_intent_send` (email) |
| Login sessions | `GET /v1/account/{id}/_user_auth_token`, `DELETE .../_user_auth_token/{session_id}` |
| Service accounts | `/v1/service_account`, `.../{id}`, `.../_api_token[/{token_id}]`, `.../_credential/_generate` |
| Groups | `/v1/group`, `/v1/group/{id}`, `.../_attr/member`, `.../_unix` (POSIX) |
| OAuth2 clients | `/v1/oauth2` (`/_basic`, `/_public` to create), `/v1/oauth2/{rs}`, `.../_basic_secret`, `.../_scopemap/{group}`, `.../_sup_scopemap/{group}`, `.../_claimmap/...`, `.../_image` |
| Recycle bin | `/v1/recycle_bin`, `.../{id}`, `.../{id}/_revive` (deleted entries kept up to a week); only `idm_recycle_bin_admins` sees any, for anyone else the list is empty, not a 403 (`admin` is in it, `idm_admin` is not) |
| System | `/v1/domain`, `/v1/domain/_attr/{attr}`, `/v1/domain/_image`, `GET /v1/system`, `/v1/system/_attr/{attr}` (denied names, password badlist), `/v1/schema` |
| Applications | `GET`/`POST /scim/v1/Application`, `GET`/`DELETE /scim/v1/Application/{id}`; changes go through `PATCH /v1/service_account/{id}` |
| Message queue | `GET /scim/v1/Message`, `.../{id}`, `POST .../{id}/_sent`, `.../{id}/_resend` (1.12), `GET /scim/v1/Person/{id}/_message/_send_test` (returns the message id on 1.12, `null` before). `idm_message_admins`, so `idm_admin` |
| Features | `GET /scim/v1/Feature`, `POST /scim/v1/Feature/{id}/_enable` with `true` or `false` (1.12; 404 "Route not found" before). `admin` only; others get an empty list; `enabled` is absent until first set |
| Client certificates | `GET`/`POST /v1/person/{id}/_certificate` (`{"attrs":{"certificate":[pem]}}`; `GET` lists entries with `uuid` and `certificate`, which is fingerprint, newline, PEM). No delete route: `POST /v1/raw/delete` with a filter on `class=client_certificate` and `uuid`. `idm_admins` hold the access (all releases tested) |
| RADIUS secret | `GET`/`POST`/`DELETE /v1/person/{id}/_radius` (no bodies; `GET` answers a string or `null`, `POST` generates and returns it) |
| Sync | `GET`/`POST /v1/sync_account`, `.../{id}` (`GET`, `PATCH`), `.../_attr/{attr}`, `.../_sync_token` (`POST` a label, `DELETE`), `GET .../_finalise`, `GET .../_terminate` (FreeIPA/LDAP import) |
| Raw | `POST /v1/raw/{search,create,modify,delete}` (generic entries, `{"filter":…}`, `{"entries":[{"attrs":…}]}`, `"modlist":{"mods":[{"present":[attr,value]}]}`). `idm_admin` can write groups; `admin` cannot. Typed routes are preferred for everything else |
| API description | `GET /docs/v1/openapi.json` (OpenAPI, about 130 KB, served to anyone; 1.8.6–1.12.4) |

## Other facts

- Built-in entries have UUIDs starting `00000000-0000-0000-0000-` (`server/lib/src/constants/uuids.rs`); user-created ones do not. Names are no guide: `admin`, `anonymous`, `system_admins` and `domain_admins` lack the `idm_` prefix.
- POSIX has no disable route (`_unix` has POST only, the CLI only `set`), but `POST /v1/raw/modify` removes it (tested on a 1.12.4 server, 2026-12-22): `{"filter":{"eq":["uuid",U]},"modlist":{"mods":[{"removed":["class","posixaccount"]},{"purged":"gidnumber"},{"purged":"loginshell"},{"purged":"unix_password"}]}}`; groups: `posixgroup` and `gidnumber` only. Leaving a POSIX attribute behind is a 400 schema violation. Needs `idm_admins` (`idm_unix_admins`, `idm_people_admins` or `idm_group_admins` are not enough). 403 for service accounts and high-privilege people. Re-enabling gives the default GID again; the password does not come back.
- LDAPS (`:636`) is read-only; StartTLS is unsupported. Not used by this app.
- Account policy lives on groups (auth expiry, credential type minimum, password length, privilege expiry, WebAuthn CA lists).
- The `kanidm` CLI keeps tokens in `~/.cache/kanidm_tokens` and config in `~/.config/kanidm`; this app does not read them (see decisions.md).

## Write formats

Checked by `make compat` (values read back) on 1.9.4 to 1.13.0-dev; 1.8.6 lacks `oauth2_consent_prompt_enable` (400 `invalidattributename`).

- `GET .../{id}/_credential/_status` (person or service account) answers `{"creds":[{"uuid":..,"type_":T}]}` for the password credential only, never passkeys; T is `"Password"`, `"GeneratedPassword"` or `{"PasswordMfa":[[totp labels],[security key labels],backup_code_count]}`. Passkey labels are the entry's `passkeys` and `attested_passkeys` attributes.
- Seeing that status takes more than listing tokens or sessions: as `admin` (1.12.4) it is a 404 `nomatchingentries`, and for a service account in a high-privilege group (such as `idm_radius_servers`) a 500 `{"missingattribute":"displayname"}`, while `_api_token` and `_user_auth_token` succeed. Such an account cannot tell whether a password exists: the answer is the same with and without one, and `_attr/primary_credential` and a `pres` search on it are empty either way (probed on 1.12.4, 2026-12-23).
- Removing credentials (`idm_admin`, 1.12.4): `DELETE .../_attr/primary_credential` (person or service account; passkeys stay) and `DELETE .../_attr/passkeys` (all of them). One TOTP, the backup codes or one passkey needs a credential update session: `GET /v1/person/{id}/_credential/_update` answers `[token, status]`; `POST /v1/credential/_update` takes `[request, token]`, where request is `{"totpremove":label}`, `"backupcoderemove"` or `{"passkeyremove":uuid}` (`{"attestedpasskeyremove":uuid}` not tested); then `_commit` or `_cancel` with the token. Committing when `can_commit` is false (the policy would be broken, or nothing is left) is a 500 `cu0004sessioninconsistent`, so check it first.
- Lockout: failed sign-ins soft-lock a credential in the server's memory, on each node. `PUT /v1/person/{id}/_attr/account_softlock_expire` with `[RFC 3339 time]` ends a lock that lasts past that time, at the next sign-in; purging the attribute does nothing. The lock state cannot be read. Written by `idm_admin` (people admins, service desk, onboarding), not for high-privilege accounts. 400 `invalidattributename` on 1.8.6. With a TOTP the lock ends with the 30 second code window; a password alone is delayed 1 to 10 seconds a try, and locked until midnight UTC from the hundredth failure.
- Login sessions list as `{account_id, session_id, state, issued_at, purpose}`: `issued_at` is unix seconds, `state` is `{"expiresat":N}`, `"neverexpires"` or `"revoked"`, `purpose` is `readonly`, `readwrite` or `privilegecapable`. The token payload carries the same `session_id`. Revoking is a write. Default access controls give a person's sessions to that person only: for anyone else, `idm_admin` included, the list is empty and a revoke is a 404 (service accounts' sessions can be listed and revoked by their admins). No custom access control can change that: as `admin`, `raw/create` of one and `raw/modify` of the built-in ones are 403 (1.12.4). A new session is listed shortly after sign-in, not at once. Revoked sessions stay listed as `revoked`.
- RADIUS secrets (default access controls, 1.12.4): `idm_admin` can read, generate and delete. `admin` reads `null` even when one is set, and gets a 404 on a write.
- Applications are service accounts with a `linked_group`, for `idm_admin`; `admin` gets an empty list and a 403 on create. SCIM has no `PATCH`: name, display name and `linked_group` change through `/v1/service_account`. The list gives `linked_group` as `{uuid,value}`, or an array of them on 1.9 and before. Members set their own application passwords (`/scim/v1/Person/{id}/Application/...`); the access controls grant that attribute to self only.
- Sync accounts are for `admin` only. `idm_admin` gets an empty list (not a 403), a 403 on create, a 404 on writes, and a 500 with `"notauthorised"` on `_finalise`/`_terminate` (mapped to a 403 in the client). `_finalise` (Kanidm takes over the imported entries) and `_terminate` (deletes them) are `GET`s that change data, remove the sync account and cannot be undone.
- `_attr/sync_yield_authority`: `PUT` replaces (`[]` clears); `POST` is a 405.
- Sync token: `sync_token_session` on the entry shows one exists (metadata, never the token). On 1.11.2 a second `POST` is a 400 schema violation; on 1.12.4 it adds another token and the first still works. The client therefore sends `DELETE` before every `POST`.
- Writes answer 200. A plain `DELETE` sends `[]`.
- `_attr`: `PUT` replaces, `POST` appends, a plain `DELETE` purges, `DELETE` with values removes those (group, OAuth2 and system; accounts purge the attribute).
- System lists `badlist_password` and `denied_name`: `GET /v1/system` answers `[{"attrs":{...}}]`, or `[]` for an account that cannot see the entry (`admin`); the per-attribute `GET` answers `null` for that and for an empty list alike. `idm_admins` (through `idm_account_policy_admins`) can read both and change the badlist; `admin` gets a 404 on a write. `DELETE` with values removes only those, matched against the stored (lowercased) form; `DELETE` with `[]` purges the list. Nobody can write `denied_name` from 1.10 on (1.9.4 accepts it): the access control grants it, but the server's protected-entry rule (`server/lib/src/server/access/modify.rs`) allows only `badlist_password` on the system configuration, so it is a 403 (1.11.2, 1.12.4; same rule in master's source).
- OAuth2 clients are changed with `PATCH` and addressed by name; there is no per-attribute `GET`.
- OAuth2 yes/no attributes, when absent: PKCE required (`oauth2_allow_insecure_client_disable_pkce` false) and consent prompt on, both confidential clients only; `oauth2_allow_localhost_redirect` (public only), `oauth2_prefer_short_username` and `oauth2_jwt_legacy_crypto_enable` off. `oauth2_strict_redirect_uri` is ignored by redirect validation (always exact), so it is not offered.
- `oauth2_device_flow_enable` and `oauth2_refresh_token_expiry` (seconds) are patched by `idm_admin` on both client types; an empty list clears. The lifetime is 400 `invalidattributename` before 1.10. `admin` cannot manage OAuth2 clients (404).
- Client keys read as `key_internal_data` values `id: status usage valid-from`. `POST _attr/key_action_rotate` takes `[RFC 3339 time]`, `_attr/key_action_revoke` takes `[id]`; revoking makes replacement keys.
- Domain settings are read and written by `admin` only (`idm_admin` gets an empty list or 404): `PUT /v1/domain/_attr/{domain_display_name, domain_ldap_basedn, domain_allow_account_recovery, domain_allow_easter_eggs, ldap_allow_unix_pw_bind, ldap_max_queryable_attrs}`; `GET /v1/domain` shows only those that are set (1.12.4). Revoke a domain key with `PUT _attr/key_action_revoke` (`POST` is a 405). Unset: LDAP password sign-in is on, account recovery and easter eggs are off. 1.9 and older lack account recovery; on 1.8 `admin` cannot set easter eggs (403).
- Claim maps: `POST`/`DELETE` `_claimmap/{claim}/{group}` sets or removes a group's values; `POST` `_claimmap/{claim}` with `csv`, `ssv` or `array` sets the join, which is per claim. Read back as `claim:group@domain:<join char>:"v1,v2"` (`,`, space or `;`).
- Token claims: there is no preview endpoint, so `internal/app/preview.go` rebuilds them and `compat_preview_test.go` checks them against a real sign-in (1.8.6 to 1.13.0-dev). Requested scopes must all come from scope maps of the account's groups; supplementary maps add more. Claim maps merge and sort values over groups and never replace a standard claim. A sign-in adds `iat`, `nbf`, `exp` (15 minutes on), `jti`, `nonce`, `auth_time` (1.11 and later) and, with `profile`, `updated_at` (1.10 and later; the REST API does not return it): the preview shows fixed stand-ins of the same types. It always shows the last two, since releases send no version header and the domain level that would tell them apart is readable by `admin` only.
- Client image: multipart `POST` `_image` (field `image`), `DELETE` to remove; PNG, JPEG, GIF, WebP or SVG up to 256 KiB and 1024x1024. The attribute reads back as a hash. Read the image itself with `GET /ui/images/oauth2/{name}` (a web UI route that takes the same bearer token).
- SSH key values read back as `tag: key`; scope maps as `group@domain: {"openid"}`; members as SPNs.
- Validity: `account_expire`, `account_valid_from`, RFC 3339 (any offset; the instant is kept). `PATCH` with an empty list clears.
- Account policy needs class `account_policy` on the group. `credential_type_minimum` takes `any`, `mfa`, `passkey`, `attested_passkey`.
- `limit_search_max_results` and `limit_search_max_filter_test` are uint32 (out of range is a 400); `allow_primary_cred_fallback` takes exactly `true` or `false`. Across groups the server uses the largest limit, and allows fallback only if every group that sets it does.
- `webauthn_attestation_ca_list` is write-only over REST, so the app only sets it from a file or clears it (`DELETE` on the attribute). `PUT` takes one string of JSON, `{"cas":{"<base64url SHA-256 of DER>":{"ca":"<base64url DER>","aaguids":{"<uuid>":{"en":"name","localised":{}}},"blanket_allow":false}}}` (no padding; `{}` is a 400), but reading returns only the device descriptions, and nothing for a list without AAGUIDs (1.11.2, 1.12.4). It cannot be prefilled, undone, or even reliably shown as set.
