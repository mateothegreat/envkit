# envkit Documentation

Reference documentation for the `envkit` CLI and Go packages (`github.com/mateo/envkit/envkit` and `github.com/mateo/envkit/envkit/providers`).

## Guides

| Document | Description |
| -------- | ----------- |
| [CLI Reference](cli-reference.md) | Global flags (`--file`, `--dry-run`, `--workers`) and all `envkit packages` subcommands (`add`, `remove`, `list`, `status`, `install`, `upgrade`, `uninstall`) |
| [Configuration](configuration.md) | `packages.yaml` schema, field precedence (`Label`, `PkgName`, `BinName`, `VersionOrLatest`), validation rules, and AST-preserving updates |
| [Providers](providers.md) | Detailed behavior for `asdf`, `brew`, `go`, `npm`, `pnpm`, `curl`, `github`, `git`, and `helm` |
| [Dependencies & Commands](dependencies-and-commands.md) | Cross-provider dependency graphs, cycle detection, post-install shell commands, `--sudo`, and `--force` |
| [Go Library API](go-library.md) | Programmatic usage of `Config`, `Manager`, `Provider` interfaces, and deterministic testing with custom `Runner` implementations |
