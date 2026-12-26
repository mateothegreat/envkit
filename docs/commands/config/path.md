# `envkit config path`

Print the resolved packages file path and all locations searched for it, in precedence order.

[← Back to CLI Reference](./../../cli-reference.md)

## Usage

```sh
envkit config path [flags]
```

## Flags

| Flag      | Short | Type   | Default | Description         |
| --------- | ----- | ------ | ------- | ------------------- |
| `--quiet` | `-q`  | `bool` | `false` | Print only the path |

[Global flags](./../../globals.md) (`--config`, `--dry-run`, `--workers`) also apply.

## Behavior

- **Default output**: Prints the detected packages file path, followed by a list of all searched locations with their status (found or not found), in order of precedence.
- **Quiet mode** (`--quiet` or `-q`): Prints only the resolved packages file path.
- Useful for debugging configuration discovery when `--config` or `ENVKIT_PATH` are set, or when exploring default search locations.

## Examples

```sh
# Show detected path and all search locations
envkit config path
# Output:
# path: /Users/alice/.envkit/packages.yaml (found)
#
# search paths (highest priority first):
#    1. --config flag      (not set)
#    2. ENVKIT_PATH        (not set)
#    3. config directory   /current/dir/.envkit/packages.yaml  not found
#    4. config directory   /Users/alice/.envkit/packages.yaml  found  <- used
#    5. config directory   /Users/alice/.config/envkit/packages.yaml  not found
#    6. current directory  /current/dir/packages.yaml  not found

# Print only the path (useful in scripts)
envkit config path --quiet
# Output: /Users/alice/.envkit/packages.yaml

# Check what config is used with explicit --config
envkit --config ~/dotfiles/envkit config path --quiet
# Output: /Users/alice/dotfiles/envkit/packages.yaml
```

## See Also

- [Global Flags](./../../globals.md) — `ENVKIT_PATH`, `--config`, config discovery precedence
