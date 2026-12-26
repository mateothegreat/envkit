# `envkit config`

Inspect how `envkit` locates its configuration file.

[← Back to CLI Reference](../cli-reference.md)

## Subcommands

### `envkit config path`

Print the resolved `packages.yaml` path, followed by every candidate location `envkit` considers in precedence order and whether a file exists there. The location currently in use is marked `<- used`.

#### Usage

```sh
envkit config path [flags]
```

#### Flags

| Flag      | Short | Type   | Default | Description                  |
| --------- | ----- | ------ | ------- | ---------------------------- |
| `--quiet` | `-q`  | `bool` | `false` | Print only the detected path |

[Global flags](../globals.md) (`--config`, `--dry-run`, `--workers`) also apply.

#### Discovery Precedence

`envkit` resolves `packages.yaml` in this order:

1. `--config` / `-c` (base config directory `<dir>/packages.yaml`, or direct YAML file path)
2. `ENVKIT_PATH` environment variable (base config directory `<dir>/packages.yaml`, or direct YAML file path)
3. Recursive upward search for `.envkit/packages.yaml` starting from the current working directory (`./.envkit/`, `../.envkit/`, ...)
4. `~/.envkit/packages.yaml`
5. `$XDG_CONFIG_HOME/envkit/packages.yaml` (when set) and `~/.config/envkit/packages.yaml`
6. `./packages.yaml` in the current working directory (fallback)

#### Examples

```sh
# Print resolved path and all search locations
envkit config path

# Print only the resolved path (handy for scripting or opening in an editor)
$EDITOR "$(envkit config path -q)"

# Check resolution with an explicit config path
envkit config path -c ~/dotfiles/envkit
```
