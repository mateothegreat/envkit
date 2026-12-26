# `envkit packages status`

Print a compact 3-column installation status table (`NAME`, `PROVIDER`, `STATUS`) for packages in `packages.yaml`.

[← Back to `envkit packages` Reference](index.md)

## Usage

```sh
envkit packages status [package...] [flags]
```

## Flags

| Flag         | Short | Type       | Default | Description                                                                         |
| ------------ | ----- | ---------- | ------- | ----------------------------------------------------------------------------------- |
| `--provider` | —     | `[]string` | `nil`   | Filter packages by provider(s) (e.g. `--provider brew,uvx`)                         |
| `--tags`     | —     | `[]string` | `nil`   | Filter packages by tag(s) (e.g. `--tags k8s,cli`)                                   |
| `--missing`  | —     | `bool`     | `false` | Show only packages that are not installed                                           |
| `--drift`    | —     | `bool`     | `false` | Report manifest entries not installed and installed tools missing from the manifest |

[Global flags](./../../globals.md) (`--config`, `--dry-run`, `--workers`) also apply.

## Behavior

- Checks installation status concurrently (bounded by `--workers`) without probing full version strings, making it faster than `packages list` when you only need installed/missing state.
- Renders a bordered, provider-colored table on a TTY and plain tab-aligned columns when piped or redirected.

## Drift

`--drift` compares `packages.yaml` with the host:

- **In manifest, not installed**: entries whose status check fails.
- **Installed, not in manifest**: tools found by the same scan as `envkit packages import` that the manifest does not declare.

The report is read-only. Providers that cannot be scanned (for example `port` missing) print a warning and are skipped. `--provider` and `--tags` do not apply to `--drift`.

```sh
envkit packages status --drift
```

## Examples

```sh
# Compact status for every package
envkit packages status

# Check specific packages
envkit packages status ripgrep fzf

# Show only missing Homebrew packages
envkit packages status --missing --provider brew

# Filter by tags
envkit packages status --tags k8s,cli
```
