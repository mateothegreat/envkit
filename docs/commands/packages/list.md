# `envkit packages list`

Check installation status and installed versions for packages in `packages.yaml` and print them as a table, JSON, or YAML.

[← Back to `envkit packages` Reference](index.md)

## Usage

```sh
envkit packages list [package...] [flags]
```

## Flags

| Flag         | Short | Type       | Default | Description                                                  |
| ------------ | ----- | ---------- | ------- | ------------------------------------------------------------ |
| `--output`   | `-o`  | `string`   | `table` | Output format: `table`, `json`, or `yaml`                    |
| `--provider` | —     | `[]string` | `nil`   | Filter packages by provider(s) (e.g. `--provider brew,uvx`)  |
| `--tags`     | —     | `[]string` | `nil`   | Filter packages matching any given tag (e.g. `--tags a,b,c`) |
| `--missing`  | —     | `bool`     | `false` | Show only packages that are not installed                    |

[Global flags](./../../globals.md) (`--config`, `--dry-run`, `--workers`) also apply.

## Behavior

- On an interactive TTY, displays a Bubbletea spinner with elapsed time while gathering installation status and versions, then renders a bordered, provider-colored table whose `DESCRIPTION` column truncates to fit the terminal width. The `TAGS` column appears after `DESCRIPTION` and lists a package's tags comma-separated.
- When stdout is piped or redirected (or `NO_COLOR` is set), writes tab-aligned plain text without borders or ANSI colors so output stays easy to parse with shell tools.
- The install `url` is omitted from table output to keep rows compact; it is always included in `-o json` and `-o yaml`.

## Examples

```sh
# Colorized bordered table on a TTY; plain aligned text when piped
envkit packages list

# Filter to specific packages, providers, tags, or missing tools
envkit packages list fzf git-lfs
envkit packages list --provider brew
envkit packages list --tags k8s,cli --missing

# Machine-readable JSON for scripting with jq
envkit packages list --output json | jq '.[] | select(.status == "not installed") | .name'

# YAML output for specific packages
envkit packages list fzf git-lfs -o yaml
```

### Example JSON Item

```json
{
  "name": "gat",
  "version": "latest",
  "provider": "go",
  "executable": "gat",
  "url": "github.com/koki-develop/gat",
  "dependencies": ["git-lfs"],
  "status": "installed"
}
```
