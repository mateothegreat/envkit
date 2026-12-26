# `envkit packages remove`

Remove a package entry from `packages.yaml` without uninstalling the binary from the system.

[← Back to `envkit packages` Reference](index.md)

## Usage

```sh
envkit packages remove <name>
envkit packages rm <name>
```

**Alias:** `rm`

[Global flags](./../../globals.md) (`--config`, `--dry-run`, `--workers`) apply.

## Behavior

- Deletes the matching entry from `packages.yaml` via AST-preserving YAML editing so comments and formatting stay intact.
- Leaves the installed binary and provider state untouched. To uninstall the binary as well, see [`envkit packages uninstall --remove`](uninstall.md).
- With `--dry-run`, prints `[dry-run] would remove <name> from <file>` without modifying `packages.yaml`.

## Examples

```sh
# Remove only the YAML entry; leave the installed binary untouched
envkit packages remove telnet
envkit packages rm telnet

# Preview removal without modifying packages.yaml
envkit --dry-run packages remove telnet
```
