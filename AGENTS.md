# AGENTS.md

Guidance for AI coding agents working in this repository.

## Project

`kanidm-admin` is an admin client for [KanIDM](https://github.com/kanidm/kanidm)
written in Go with DemiGlass (`../DemiGlass`, our GUI toolkit). One widget
tree runs in a native window and, with `DEMIGLASS_BACKEND=tui` or `--tui`, in
a terminal. It talks to the server's REST API (`/v1/...`) only.

## Ground rules

- **Pure Go, no cgo**, one static binary per platform. Standard library plus
  DemiGlass and `pflag`; add a dependency only when it is the simplest good
  solution.
- **GUI and TUI share one widget tree** (`internal/app`). Never fork a page per
  backend; if the TUI cannot do something, fix or extend DemiGlass.
- **Layers**: `internal/kanidm` (REST client, no UI imports) <- `internal/app`
  (views, state) <- `cmd/kanidm-admin` (flags, wiring). Network I/O never runs
  in `Draw`/`Event`; use a goroutine and `App.Post` the result.
- **Tokens are secrets**: never log them, print them or put them in flags
  (`--token-file` or the environment only). Never commit tokens, server
  hostnames or real names; docs use `idm.example.com`, `alice`, `bob`.
- **Writes need a privileged session** (KanIDM sessions are read-only until
  re-auth); surface a 403 as "needs write mode", not as a generic failure.
- **Key entries by `uuid`**, never by name or display name (users can edit them).
- DemiGlass is pre-1.0 and unstable; `go.mod` pins a pushed commit or tag. To
  work against `../DemiGlass`, add a `replace` locally and never commit it.
- Help output is man-page brief: description, usage, one-line flags.
- Tests are table-driven; fake servers use `httptest`. Never test against a real
  deployment; `make compat` runs opt-in tests on a throwaway loopback server.

## Commands

`make help` lists all. `make build`, `make run`, `make tui`, `make vet`,
`make test`, `make windows`, `make release`. Code must pass `gofmt`,
`make vet`, `make test`. Never compile into the repo root; output goes to
`build/` or `dist/`.

## Layout

```
cmd/kanidm-admin/    flags and wiring
internal/kanidm/   REST client for /v1/... (no UI imports)
internal/app/      DemiGlass views shared by the window and the terminal
docs/dev/          committed developer notes (API facts, decisions)
.wiki/             GitHub wiki clone (gitignored, own repo)
.scratch/          status, roadmap, handoff (gitignored, never committed)
```

## Git workflow

Commit locally after each finished change with `make vet` and `make test`
passing; conventional commits (`feat:`, `fix:`, `docs:`, `build:`, `chore:`).
Never push unless asked. Keep the wiki in `.wiki/` current when behaviour
changes.

## Read when relevant

| When | Read |
|---|---|
| Adding or changing an API call, auth, privileges | `docs/dev/kanidm-api.md` |
| Proposing an approach (it may be ruled out) | `docs/dev/decisions.md` |
| Status, roadmap, next steps (local) | `.scratch/` |
