# `envkit packages doctor`

Validate `packages.yaml`, check required provider CLIs on `PATH`, verify `install_path`, report missing package binaries, and flag untrusted Homebrew taps.

[← Back to CLI Reference](../../cli-reference.md)

## Usage

```sh
envkit packages doctor [flags]
```

## Flags

| Flag       | Short | Type     | Default | Description                               |
| ---------- | ----- | -------- | ------- | ----------------------------------------- |
| `--output` | `-o`  | `string` | `table` | Output format: `table`, `json`, or `yaml` |

[Global flags](../../globals.md) (`--config`, `--dry-run`, `--workers`) also apply.

## What It Checks

- **Manifest validity**: Loads and validates `packages.yaml` (duplicate labels, provider names, URL rules, dependency references, and cycles).
- **`install_path`**: Verifies that the configured `install_path` exists on disk and appears on `PATH`.
- **Provider CLIs**: Checks `PATH` for the underlying CLI of every provider (`asdf`, `brew`, `curl`, `git`, `go`, `helm`, `port`, `npm`, `pip3`, `pnpm`, `uv`) and counts how many manifest entries use each.
- **Missing binaries**: Reports declared packages whose executables are not currently installed.
- **Untrusted Homebrew taps**: Inspects `brew tap` against `brew trust --json=v1` and flags any untrusted taps.

## Examples

```sh
# Human-readable diagnostic report
envkit packages doctor

# Machine-readable JSON report
envkit packages doctor -o json

# YAML report
envkit packages doctor --output yaml
```
