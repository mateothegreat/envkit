# `envkit packages uninstall`

Uninstall packages from the system, with an interactive multi-select picker by default and optional manifest entry removal (`--remove`).

[← Back to `envkit packages` Reference](index.md)

## Usage

```sh
envkit packages uninstall [package...] [flags]
```

## Flags

| Flag         | Short | Type       | Default | Description                                                 |
| ------------ | ----- | ---------- | ------- | ----------------------------------------------------------- |
| `--all`      | `-a`  | `bool`     | `false` | Uninstall all packages in `packages.yaml`                   |
| `--provider` | —     | `[]string` | `nil`   | Filter packages by provider(s) (e.g. `--provider brew,uvx`) |
| `--tags`     | —     | `[]string` | `nil`   | Filter packages by tag(s) (e.g. `--tags k8s,cli`)           |
| `--remove`   | —     | `bool`     | `false` | Also remove uninstalled package(s) from `packages.yaml`     |
| `--verbose`  | `-v`  | `bool`     | `false` | Print timestamped progress lines for each package           |

[Global flags](./../../globals.md) (`--config`, `--dry-run`, `--workers`) also apply.

## Behavior

- **Safe bare invocation**: Running `envkit packages uninstall` with no positional arguments and no local flags opens an interactive Bubbletea multi-select picker (with a toggle for `--remove` and a confirmation step) instead of uninstalling everything blindly.
- Pass `--all` (`-a`), `--provider`, or `--tags` for non-interactive batch uninstallation.
- **No automatic dependency uninstall**: Uninstalling `<name>` removes only `<name>`, never its dependencies, to avoid breaking other packages that share them.
- **Required target for `--remove`**: Passing `--remove` without at least one positional package name, `--provider`, or `--tags` filter fails immediately so `packages.yaml` cannot be wiped accidentally.

## Examples

```sh
# Open the interactive multi-select uninstall picker
envkit packages uninstall

# Uninstall a binary while keeping its entry in packages.yaml
envkit packages uninstall maclaunch

# Uninstall a binary and delete its entry from packages.yaml
envkit packages uninstall maclaunch --remove

# Batch uninstall filtered by provider or tags
envkit packages uninstall --provider uvx
envkit packages uninstall --tags experimental --remove

# Preview uninstall commands without executing them
envkit --dry-run packages uninstall --all
```
