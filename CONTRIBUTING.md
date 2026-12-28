# Contributing

Open an issue before a large change. [docs/dev/decisions.md](docs/dev/decisions.md)
lists what has been decided, including what is left out.

## Building

Go, with no cgo. `make help` lists the targets.

```sh
make build
make vet
make test
make compat   # throwaway Kanidm servers on loopback; Linux
```

## Rules

- Code passes `gofmt`, `make vet` and `make test`.
- Tests use fake or throwaway servers, never a real deployment.
- The window and the terminal share one widget tree. Missing toolkit features
  belong in [DemiGlass](https://github.com/DemiCloud/DemiGlass).
- `internal/kanidm` has no UI imports.
- Add a dependency only when it is the simplest good solution.
- Never log, print or commit tokens, server host names or real names. Examples
  use `idm.example.com`, `alice` and `bob`.
- Commit messages follow Conventional Commits (`feat:`, `fix:`, `docs:`).

Contributions are licensed under the [MIT licence](LICENSE).
