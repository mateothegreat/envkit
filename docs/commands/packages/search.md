# `envkit packages search`

Search packages in `packages.yaml` across all fields (name, executable, provider, description, tags, URL, package), check `PATH`, and detect installed versions.

[← Back to `envkit packages` Reference](index.md)

## Usage

```sh
envkit packages search [query...] [flags]
```

## Flags

| Flag         | Short | Type       | Default | Description                                                            |
| ------------ | ----- | ---------- | ------- | ---------------------------------------------------------------------- |
| `--output`   | `-o`  | `string`   | `table` | Output format: `table`, `json`, or `yaml`                              |
| `--provider` | —     | `[]string` | `nil`   | Filter packages by provider(s) (e.g. `--provider brew,uvx`)            |
| `--tags`     | —     | `[]string` | `nil`   | Filter packages matching any given tag (e.g. `--tags a,b,c`)           |
| `--missing`  | —     | `bool`     | `false` | Show only packages whose executable is not found on `PATH`             |
| `--verbose`  | `-v`  | `bool`     | `false` | Show all `packages.yaml` fields in the extended multi-line detail view |

[Global flags](./../../globals.md) (`--config`, `--dry-run`, `--workers`) also apply.

## Behavior

- Matches each positional `[query...]` term case-insensitively against every field of each manifest entry (omitting queries returns all packages after applying `--provider`, `--tags`, and `--missing`).
- Default table output shows package name, provider, detected version, status, and truncated `DESCRIPTION`.
- Passing `--verbose` (`-v`) switches table mode to a multi-line detail view showing every `packages.yaml` field, resolved binary path, and detected version.

## Examples

```sh
# Search across all manifest fields
envkit packages search kube

# Combine query with tag or provider filters
envkit packages search kube --tags k8s
envkit packages search --provider uvx --missing

# Extended multi-line view showing all packages.yaml fields
envkit packages search ripgrep --verbose

# Machine-readable JSON output
envkit packages search ripgrep -o json
```
