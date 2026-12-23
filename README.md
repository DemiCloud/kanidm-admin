# kanidm-admin

Admin client for [KanIDM](https://github.com/kanidm/kanidm) in a native window or a terminal. Go, no cgo, built on [DemiGlass](https://github.com/DemiCloud/DemiGlass).

> **Rough draft.** The management pages are written but largely untested against a real server.

![Overview: entry counts, accounts about to expire, the server and the session](docs/screenshots/overview.png)

![Users: people and service accounts in one searchable table](docs/screenshots/users.png)

![Groups: choosing a manager from a drop-down that filters as you type](docs/screenshots/managed-by.png)

The pictures show made-up data from a dummy server; `make screenshots` redraws them.

## Build

    make build        # -> build/kanidm-admin
    make windows      # -> build/kanidm-admin.exe
    make test

The binary includes both backends. It opens a window; `--tui` (or `DEMIGLASS_BACKEND=tui`, or no display) runs it in the terminal.

## Run

    build/kanidm-admin [-c FILE] [--tui]

Add clusters with File > Add cluster, or see the wiki for the config file. `--token-file FILE` (or `KANIDM_TOKEN_FILE`) uses an API token instead of signing in; `--insecure` skips certificate verification (development only).

Requires Go 1.26+. Prebuilt Linux and Windows binaries, each with a CycloneDX SBOM, are on the [releases page](https://github.com/DemiCloud/kanidm-admin/releases).

## License

[MIT](LICENSE)

## Links

- Wiki: https://github.com/DemiCloud/kanidm-admin/wiki
- Developer notes: [docs/dev](docs/dev)
