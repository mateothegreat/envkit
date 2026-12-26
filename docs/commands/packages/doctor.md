# `envkit packages doctor`

Validate `packages.yaml`, check required provider CLIs on `PATH`, verify `install_path`, report missing package binaries, and flag untrusted Homebrew taps.

[← Back to `envkit packages` Reference](index.md)

## Usage

```sh
envkit packages doctor [flags]
```

## Flags

| Flag       | Short | Type     | Default | Description                               |
| ---------- | ----- | -------- | ------- | ----------------------------------------- |
| `--output` | `-o`  | `string` | `table` | Output format: `table`, `json`, or `yaml` |

[Global flags](./../../globals.md) (`--config`, `--dry-run`, `--workers`) also apply.

## What It Checks

- **Manifest validity**: Loads and validates `packages.yaml` (duplicate labels, provider names, URL rules, dependency references, and cycles).
- `install_path`: Verifies that the configured `install_path` exists on disk and appears on `PATH`.
- **Provider CLIs**: Checks `PATH` for the underlying CLI of every provider (`asdf`, `brew`, `curl`, `git`, `go`, `helm`, `port`, `npm`, `pip3`, `pnpm`, `uv`) and counts how many manifest entries use each.
- **Missing binaries**: Reports declared packages whose executables are not currently installed.
- **Untrusted Homebrew taps**: Inspects `brew tap` against `brew trust --json=v1` and flags any untrusted taps.

## Examples

### Human readable report

```sh
$ envkit packages doctor

✓ manifest: /Users/mateo/.envkit/packages.yaml (152 packages, valid)
✓ install_path: /Users/mateo/.local/bin (exists, on PATH)

provider CLIs:
  ✓ asdf      asdf   /opt/homebrew/bin/asdf (15 in manifest)
  ✓ brew      brew   /opt/homebrew/bin/brew (107 in manifest)
  ✓ curl      curl   /usr/bin/curl (2 in manifest)
  ✓ git       git    /opt/homebrew/bin/git (1 in manifest)
  ✓ github    curl   /usr/bin/curl (10 in manifest)
  ✓ go        go     /opt/homebrew/bin/go (9 in manifest)
  ✓ helm      helm   /opt/homebrew/bin/helm (0 in manifest)
  - macports  port   not installed (unused)
  ✓ npm       npm    /opt/homebrew/bin/npm (5 in manifest)
  ✓ pip       pip3   /opt/homebrew/bin/pip3 (1 in manifest)
  ✓ pnpm      pnpm   /Users/mateo/.local/share/pnpm/bin/pnpm (1 in manifest)
  ✓ uvx       uv     /opt/homebrew/bin/uv (1 in manifest)

missing packages (0):
  ✓ all declared packages are installed

untrusted Homebrew taps (2):
  ! azure/kubelogin (trust via: brew trust azure/kubelogin)
  ! vjeantet/tap (trust via: brew trust vjeantet/tap)

summary: 2 issue(s) found
```

### JSON report

```bash
$ envkit packages doctor -o json

{
  "config_file": "/Users/mateo/.envkit/packages.yaml",
  "config_valid": true,
  "package_count": 152,
  "install_path": "/Users/mateo/.local/bin",
  "install_path_exists": true,
  "install_path_on_path": true,
  "providers": [
    {
      "provider": "asdf",
      "cli": "asdf",
      "used": 15,
      "found": true,
      "path": "/opt/homebrew/bin/asdf"
    },
    {
      "provider": "brew",
      "cli": "brew",
      "used": 107,
      "found": true,
      "path": "/opt/homebrew/bin/brew"
    },
    {
      "provider": "curl",
      "cli": "curl",
      "used": 2,
      "found": true,
      "path": "/usr/bin/curl"
    },
...
```

### YAML report

```bash
$ envkit packages doctor --output yaml

config_file: /Users/mateo/.envkit/packages.yaml
config_valid: true
package_count: 152
install_path: /Users/mateo/.local/bin
install_path_exists: true
install_path_on_path: true
providers:
    - provider: asdf
      cli: asdf
      used: 15
      found: true
      path: /opt/homebrew/bin/asdf
    - provider: brew
      cli: brew
      used: 107
      found: true
      path: /opt/homebrew/bin/brew
    - provider: curl
      cli: curl
      used: 2
      found: true
      path: /usr/bin/curl
...
```
