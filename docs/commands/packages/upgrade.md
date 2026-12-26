# `envkit packages upgrade`

Upgrade selected, filtered, or all packages declared in `packages.yaml`.

[← Back to `envkit packages` Reference](index.md)

## Usage

```sh
envkit packages upgrade [package...] [flags]
```

## Flags

| Flag         | Short | Type       | Default | Description                                                 |
| ------------ | ----- | ---------- | ------- | ----------------------------------------------------------- |
| `--provider` | —     | `[]string` | `nil`   | Filter packages by provider(s) (e.g. `--provider brew,uvx`) |
| `--tags`     | —     | `[]string` | `nil`   | Filter packages by tag(s) (e.g. `--tags k8s,cli`)           |
| `--verbose`  | `-v`  | `bool`     | `false` | Print timestamped progress lines for each package           |

[Global flags](./../../globals.md) (`--config`, `--dry-run`, `--workers`) also apply.

## Behavior

- Running `envkit packages upgrade` with no positional arguments upgrades every package in `packages.yaml` (there is no `--all` flag).
- Groups work by provider and runs independent provider groups concurrently while serializing shared-lock package managers (`brew`, `macports`, `npm`, `pnpm`, `pip`).
- Reports before-and-after versions when upgraded and notes packages that are already at the latest version.
- **Single-package streaming vs. batch mode**: Targeting a single positional package streams live subprocess output and attaches `stdin`; batch runs display live Bubbletea progress on TTYs with `<name>:<provider>` status lines.
- **Ctrl+C cancellation**: Pressing `Ctrl+C` stops new upgrades from starting and cancels running upgrades; pressing it again terminates immediately.

## Examples

```sh
# Upgrade every package in packages.yaml
envkit packages upgrade

# Upgrade specific packages
envkit packages upgrade ripgrep fzf

# Upgrade only packages from specific providers or tags
envkit packages upgrade --provider brew
envkit packages upgrade --provider brew,uvx --tags cli

# Preview upgrade commands without executing them
envkit --dry-run packages upgrade
```
