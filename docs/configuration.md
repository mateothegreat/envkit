# Configuration (`packages.yaml`)

`packages.yaml` is the declarative manifest describing every tool `envkit` manages, where standalone binaries are installed, which tools depend on others, and what post-install shell commands run after installation.

## Config Path Discovery

`envkit` locates `packages.yaml` in this precedence order:

1. `--config` / `-c` (a base config directory containing `packages.yaml`, or a direct YAML file path)
2. `ENVKIT_PATH` environment variable (a base config directory containing `packages.yaml`, or a direct YAML file path)
3. Default search: walks up directories from the current working directory looking for `.envkit/packages.yaml` (`./.envkit/`, `../.envkit/`, ...), then `~/.envkit/packages.yaml`, then `~/.config/envkit/packages.yaml` (and `$XDG_CONFIG_HOME/envkit/packages.yaml`), falling back to `./packages.yaml`.

Run `envkit config path` at any time to see which manifest file `envkit` resolves.

## Quick Example

```yaml
---
install_path: ~/.local/bin
packages:
  - name: awscli
    executable: aws
    provider: asdf
    url: https://github.com/MetricMike/asdf-awscli.git
    version: latest
    tags:
      - cloud
      - aws
  - name: fzf
    executable: fzf
    provider: github
    url: junegunn/fzf
    version: latest
    target: /usr/local/bin
    docs: https://github.com/junegunn/fzf
    description: Command-line fuzzy finder
    tags:
      - shell
      - fuzzy
  - name: git-lfs
    executable: git-lfs
    provider: brew
    version: latest
    commands:
      - git lfs install
  - name: fzf-tab
    executable: fzf-tab
    provider: git
    url: https://github.com/Aloxaf/fzf-tab
    version: latest
    target: ~/.fzf-tab
    save: true
    dependencies:
      - name: fzf
```

## Schema Reference

### Top-Level Keys

| Key            | Type   | Default        | Description                                                                                                                                        |
| -------------- | ------ | -------------- | -------------------------------------------------------------------------------------------------------------------------------------------------- |
| `install_path` | string | `~/.local/bin` | Default destination directory for `curl`, `github`, and saved `git` packages when `target` is omitted. Leading `~` expands to your home directory. |
| `packages`     | list   | `[]`           | Ordered list of managed package entries.                                                                                                           |

### Package Entry Fields

| YAML Key       | Type            | Default / Fallback                                                   | Description                                                                                                                          |
| -------------- | --------------- | -------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------ |
| `name`         | string          | Falls back to `executable`                                           | Canonical identifier used across `envkit` commands, dependencies, and sorting.                                                       |
| `executable`   | string          | Defaults to `name`, or the last path segment of `url`                | Binary name checked on `PATH` and written for standalone `curl`, `github`, and `go` tools.                                           |
| `provider`     | string          | _(empty — entry skipped)_                                            | Package manager: `asdf`, `brew`, `go`, `npm`, `pnpm`, `curl`, `github`, `git`, `helm`, `macports`, `pip`, or `uvx`.                  |
| `url`          | string          | _(empty)_                                                            | Install source (Go module path, HTTP(S) URL, GitHub `owner/repo`, git repository URL, Helm plugin URL, or `uvx`/`pip` VCS source).   |
| `version`      | string          | `"latest"`                                                           | Version or tag pin (for example `"3.1.1"`, `"v1.1.2"`, or a Python version range like `">=0.3,<0.4"` for `uvx` and `pip`).           |
| `package`      | string          | Defaults to `name` (always saved for `uvx` by `envkit packages add`) | Provider package identifier override (such as a Homebrew tap formula, scoped npm package, MacPorts variants, or PyPI extras).        |
| `tap`          | string          | _(empty)_                                                            | Homebrew tap in `owner/repo` format tapped automatically before installing or upgrading (`brew` only).                               |
| `cask`         | boolean         | `false`                                                              | When `true` on a `brew` entry, manages the package as a Homebrew Cask (`--cask`).                                                    |
| `target`       | string          | `install_path`, then `~/.local/bin`                                  | Per-package install directory override (leading `~` expands to your home directory) for `curl`, `github`, and `git` entries.         |
| `interpreter`  | string          | _(empty)_                                                            | `curl`-only interpreter used to execute a downloaded installer script (for example `sh`, `bash -e`, or `python3`).                   |
| `args`         | list of strings | `[]`                                                                 | Extra arguments passed to a `curl` installer script (requires `interpreter`), for example `--yes` to skip interactive prompts.       |
| `save`         | boolean         | `false`                                                              | `git`-only flag; `true` keeps the cloned repository at `target`, while `false` clones to a temporary directory cleaned up afterward. |
| `sudo`         | boolean         | `false`                                                              | Runs post-install `commands` (and `curl` downloads/scripts) with elevated privileges (`sudo`).                                       |
| `docs`         | string          | _(empty)_                                                            | Informational homepage or documentation URL (never executed or downloaded; can be opened from `envkit packages browse`).             |
| `description`  | string          | _(empty)_                                                            | Short human-readable summary shown in `envkit packages search`, `browse`, and JSON/YAML `list` output.                               |
| `tags`         | list of strings | `[]`                                                                 | Labels for grouping and filtering packages with `--tags` across `list`, `status`, `search`, `install`, `upgrade`, and `uninstall`.   |
| `dependencies` | list of objects | `[]`                                                                 | Entries of the form `{ name: <package-name> }` that must be installed before this package.                                           |
| `commands`     | list of strings | `[]`                                                                 | Post-install shell commands executed sequentially after the package is installed.                                                    |

### Dependency Item

| YAML Key | Type   | Required | Description                                                          |
| -------- | ------ | -------- | -------------------------------------------------------------------- |
| `name`   | string | Yes      | Must match another package's identifier in the same `packages.yaml`. |

## Common Patterns & Examples

### Package Name vs. Executable Name (`name` vs. `executable`)

When the installed command name differs from the package name, set both `name` and `executable`:

```yaml
- name: azure-cli
  executable: az
  provider: brew
  version: latest
```

### Homebrew Tap Formula and Cask (`tap`, `package`, `cask`)

```yaml
- name: kube-capacity
  executable: kube-capacity
  provider: brew
  tap: robscott/tap
  package: robscott/tap/kube-capacity
  version: latest
  dependencies:
    - name: kubectl

- name: ghostty
  executable: ghostty
  provider: brew
  cask: true
  version: latest
  tags:
    - terminal
```

### Minimal Go Tool Entry

```yaml
- name: goimports
  provider: go
  url: golang.org/x/tools/cmd/goimports
  version: latest
```

### Script Installer with Arguments and `sudo` (`curl`)

```yaml
- name: goku
  executable: goku
  provider: curl
  url: https://raw.githubusercontent.com/jcaromiq/goku/v3.0.0/scripts/install.sh
  interpreter: sh
  args:
    - --yes
  target: /usr/local/bin
  sudo: true
```

### Unmanaged / Documentation-Only Entry (Empty `provider`)

```yaml
- name: custom-internal-cli
  executable: custom-internal-cli
  docs: https://internal.example.com/cli
  description: Installed manually from internal portal
```

When `provider` is empty, `envkit` treats the entry as valid metadata: `install`, `upgrade`, and `uninstall` skip it without error (`skipped: no provider`), and `envkit packages list` reports its status as `no provider`.

## Validation & File Formatting

### Validation Rules

Every command that reads `packages.yaml` (including `envkit packages doctor`) validates the entire file before making changes:

1. Every entry must have a non-empty `name` or `executable`.
2. Duplicate package names are rejected.
3. Any non-empty `provider` must be one of the 12 supported providers (see [Providers](providers.md)).
4. Provider-specific URL and tap syntax rules are enforced (for example, `go` expects a module path without `https://`, and `brew` taps must use `owner/repo`).
5. `interpreter` is only allowed on `curl` packages, and `args` requires both `provider: curl` and `interpreter`.
6. `save: true` is only allowed on `git` packages.
7. Every dependency `name` must reference another package defined in the same `packages.yaml` file.
8. Circular dependencies are rejected.

### Formatting & Sorting Guarantees

When `envkit` updates `packages.yaml` (via `packages add`, `edit`, `remove`, `import`, `uninstall --remove`, or `install` with `--tags`, `--dependency`, `--command`, or `--sudo`):

- Top-level keys (`install_path`), comments, and existing formatting on untouched entries are preserved.
- Files starting with a `---` document marker retain it.
- Entries under `packages` are kept sorted alphabetically by name (case-insensitive).

## Edge Cases & Gotchas

- **`executable` vs. `commands` naming**: In `packages.yaml`, `executable` is the installed binary name (set with CLI flag `--bin`), while `commands` is the list of post-install shell commands (set with repeatable CLI flag `--command`).
- **Tilde (`~`) expansion**: Leading `~` is expanded to your home directory for `install_path` and `target`. It is not expanded inside `url`, while `~` inside `commands` is expanded by your shell when the command runs.
- **Required `packages` list**: Commands that edit `packages.yaml` expect a top-level YAML mapping containing a `packages` list; a missing or non-list `packages` key produces an error.
- **Single-file dependency scope**: Dependencies must be declared in the same `packages.yaml` file. Referencing a system binary not listed under `packages` fails validation.
