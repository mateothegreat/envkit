# `envkit packages edit`

Interactively edit an existing package entry in `packages.yaml` via a Bubbletea form without hand-editing YAML.

[← Back to `envkit packages` Reference](index.md)

## Usage

```sh
envkit packages edit [name]
```

[Global flags](./../../globals.md) (`--config`, `--dry-run`, `--workers`) apply.

## Behavior

- When `[name]` is omitted, opens an interactive picker to choose a package from `packages.yaml`.
- Opens a field menu pre-filled from the existing entry so you can update provider, version, executable, URL, package identifier, tap, cask, target, interpreter, tags, description, docs URL, dependencies, commands, and sudo settings.
- Automatically fetches missing `description` and `docs` metadata in the background when either field is empty.
- Validates the updated manifest before saving.
- Preserves existing comments and formatting via AST-preserving YAML edits. When `--dry-run` is set, prints what would be updated without modifying `packages.yaml`.

## Examples

```sh
# Pick a package interactively to edit
envkit packages edit

# Edit a specific package directly
envkit packages edit ripgrep

# Preview an edit without modifying packages.yaml
envkit --dry-run packages edit ripgrep
```
