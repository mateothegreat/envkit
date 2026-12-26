# `envkit packages import`

Discover locally installed tools missing from `packages.yaml` across `brew`, `uvx`, `asdf`, `npm`, `pnpm`, `helm`, `macports`, and `go` and import them.

[← Back to `envkit packages` Reference](index.md)

## Usage

```sh
envkit packages import [flags]
```

## Flags

| Flag         | Short | Type     | Default | Description                                                                                                  |
| ------------ | ----- | -------- | ------- | ------------------------------------------------------------------------------------------------------------ |
| `--provider` | —     | `string` | _(all)_ | Provider to scan: `brew`, `uvx`, `asdf`, `npm`, `pnpm`, `helm`, `macports`, or `go` (scans all when omitted) |
| `--all`      | `-a`  | `bool`   | `false` | Import all discovered packages without interactive prompt                                                    |

[Global flags](./../../globals.md) (`--config`, `--dry-run`, `--workers`) also apply.

## Supported Providers

| Provider   | Discovery Source                                        | Details                                                                                                                                                          |
| ---------- | ------------------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `brew`     | `brew leaves` and `brew list --cask -1`                 | Captures top-level formulae (with third-party tap names) and casks                                                                                               |
| `uvx`      | `uv tool list`                                          | Captures isolated CLI tools installed via `uv`                                                                                                                   |
| `asdf`     | `asdf plugin list --urls` (fallback `asdf plugin list`) | Captures installed plugins and their repository URLs                                                                                                             |
| `npm`      | `npm list -g --depth=0 --json`                          | Skips `npm`, `corepack`, and local `file:`/`link:` entries; reads `package.json` `bin` for executable names                                                      |
| `pnpm`     | `pnpm list -g --depth=0 --json`                         | Skips `pnpm`, `corepack`, and local `file:`/`link:` entries; reads `package.json` `bin` for executable names                                                     |
| `helm`     | `helm plugin list`                                      | Resolves GitHub repo URLs from local plugin `.git/config` under `HELM_PLUGINS`, falling back to GitHub repository search                                         |
| `macports` | `port echo requested`                                   | Captures explicitly requested ports and any `+variant` flags                                                                                                     |
| `go`       | `go version -m` on `$GOBIN` / `$GOPATH/bin`             | Reads embedded module import path (`path`) and filters to remote `go install` tools with an `h1:` module checksum (skipping local `(devel)` and `+dirty` builds) |

## Behavior

- Skips any package already declared in `packages.yaml` (matching label, executable, or base package name).
- When `--provider` is omitted, scans all 8 supported providers together and skips any whose CLI is not installed on `PATH`.
- Without `--all`, opens an interactive multi-select picker so you can choose which discovered tools to import.
- Before writing to `packages.yaml`, fetches `description` and `docs` metadata concurrently (using `--workers`) so imported entries arrive documented.
- With `--dry-run`, prints `[dry-run] would import <name> (<provider>)` without modifying `packages.yaml`.

## Examples

```sh
# Scan all supported providers together and pick packages interactively
envkit packages import

# Scan a single provider
envkit packages import --provider brew
envkit packages import --provider npm
envkit packages import --provider helm
envkit packages import --provider go

# Non-interactively import every discovered uvx tool
envkit packages import --provider uvx --all

# Preview what would be imported without changing packages.yaml
envkit --dry-run packages import --all
```
