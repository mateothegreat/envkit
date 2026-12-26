# envkit Documentation

Reference documentation for the `envkit` CLI and Go packages (`github.com/mateo/envkit/envkit` and `github.com/mateo/envkit/envkit/providers`).

## Guides

| Document                                                | Description                                                                                                                               |
| ------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------- |
| [CLI Reference](cli-reference.md)                       | Overview and index of all per-command docs in [`docs/commands/`](commands/) and [`docs/commands/packages/`](commands/packages/)   |
| [Global Flags](globals.md)                              | Global persistent flags (`--config`, `--dry-run`, `--workers`, `--version`), environment variables, and config path discovery     |
| [Configuration](configuration.md)                       | `packages.yaml` schema, field precedence (`Label`, `PkgName`, `BinName`, `VersionOrLatest`), validation rules, and AST-preserving updates |
| [Providers](providers.md)                               | Detailed behavior for `asdf`, `brew`, `go`, `npm`, `pnpm`, `curl`, `github`, `git`, and `helm`                                            |
| [Dependencies & Commands](dependencies-and-commands.md) | Cross-provider dependency graphs, cycle detection, post-install shell commands, `--sudo`, and `--force`                                   |
| [Go Library API](go-library.md)                         | Programmatic usage of `Config`, `Manager`, `Provider` interfaces, and deterministic testing with custom `Runner` implementations          |
