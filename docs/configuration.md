# Configuration (`packages.yaml`)

`packages.yaml` is the single declarative manifest describing every tool `envkit` manages, where standalone binaries are installed, which tools depend on others, and what post-install shell commands run after installation.

## Config Path Discovery

`envkit` resolves `packages.yaml` in this precedence order:

1. `--file` / `-f` (explicit file path)
2. `--config` / `-c` (base config directory containing `packages.yaml`, or a direct YAML file path)
3. `ENVKIT_PATH` environment variable (base config directory containing `packages.yaml`)
4. Default search: recursively walks up directories from `cwd` looking for `.envkit/packages.yaml` (`./.envkit/`, `../.envkit/`, ...), then `~/.envkit/packages.yaml`, then `~/.config/envkit/packages.yaml` (and `$XDG_CONFIG_HOME/envkit/packages.yaml`), falling back to `./packages.yaml`.

## Quick Example

```yaml
---
install_path: ~/.local/bin
plugins:
  - name: awscli
    executable: aws
    provider: asdf
    url: https://github.com/MetricMike/asdf-awscli.git
    version: latest
  - name: fzf
    executable: fzf
    provider: github
    url: junegunn/fzf
    version: latest
    target: /usr/local/bin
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
    target: /Users/mateo/.fzf-tab
    save: true
    dependencies:
      - name: git-lfs
```

## Configuration & Options Reference

### Top-Level Keys (`envkit.Config`)

| Key            | Type        | Default        | Description                                                                                                                                       |
| -------------- | ----------- | -------------- | ------------------------------------------------------------------------------------------------------------------------------------------------- |
| `install_path` | `string`    | `~/.local/bin` | Default destination directory for `curl`, `github`, and saved `git` packages when `target` is omitted. Leading `~` expands to `os.UserHomeDir()`. |
| `plugins`      | `[]Package` | `[]`           | Ordered list of managed packages.                                                                                                                 |

### Package Entry Fields (`envkit.Package`)

| YAML Key       | Go Field       | Type           | Default / Fallback                                                                  | Description                                                                                                                          |
| -------------- | -------------- | -------------- | ----------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------ |
| `name`         | `Name`         | `string`       | Falls back to `executable` in `Label()`                                             | Canonical CLI identifier used on subcommands, dependencies, and sorting                                                              |
| `executable`   | `Executable`   | `string`       | Derived from last path segment of `url` in `BinName()`                              | Executable filename checked on `PATH` and written by `curl`/`github`/`go`                                                            |
| `provider`     | `Provider`     | `string`       | `""` (entry skipped)                                                                | One of `asdf`, `brew`, `go`, `npm`, `pnpm`, `curl`, `github`, `git`, `helm`, `macports`, `pip`, `uvx`                                |
| `url`          | `URL`          | `string`       | `""`                                                                                | Provider install source (module path, HTTP(S) URL, GitHub `owner/repo`, git repo URL, Helm plugin URL, or `uvx` `git+` source)       |
| `version`      | `Version`      | `string`       | `"latest"` via `VersionOrLatest()`                                                  | Version or tag pin (for example `"3.1.1"`, `"v1.1.2"`, or PEP 440 range `">=0.3,<0.4"` for `uvx`)                                    |
| `package`      | `Package`      | `string`       | Falls back to `Label()` in `PkgName()` (auto-populated for `uvx` by `packages add`) | Provider package identifier (Homebrew tap formula, scoped npm package, or PyPI package/extras for `uvx`)                             |
| `tap`          | `Tap`          | `string`       | `""`                                                                                | Homebrew tap (`owner/repo`) tapped via `brew tap <tap>` before installing or upgrading (`brew` only)                                 |
| `cask`         | `Cask`         | `bool`         | `false`                                                                             | When `true` on `brew`, passes `--cask` to install, upgrade, uninstall, and status checks                                             |
| `target`       | `Target`       | `string`       | `install_path`, then `~/.local/bin`                                                 | Per-package destination directory override (`~` expanded) for `curl`, `github`, and `git`                                            |
| `interpreter`  | `Interpreter`  | `string`       | `""`                                                                                | `curl`-only interpreter used to run the downloaded URL as `<interpreter> <script>` (supports args like `bash -e`)                    |
| `args`         | `Args`         | `[]string`     | `nil`                                                                               | Arguments passed to a `curl` installer script as `<interpreter> <script> <args...>`, for example `--yes` to skip prompts             |
| `save`         | `Save`         | `bool`         | `false`                                                                             | `git`-only flag; `true` keeps the cloned repo at `target`, `false` clones to a temp directory and deletes it after `commands` finish |
| `sudo`         | `Sudo`         | `bool`         | `false`                                                                             | Runs `commands` through `sudo sh -c` and `curl` downloads/scripts through `sudo`                                                     |
| `docs`         | `Docs`         | `string`       | `""`                                                                                | Informational homepage or documentation link (never executed or downloaded)                                                          |
| `description`  | `Description`  | `string`       | `""`                                                                                | Short human-readable summary shown in JSON/YAML `packages list` output                                                               |
| `tags`         | `Tags`         | `[]string`     | `nil`                                                                               | Optional labels for grouping and filtering packages via `--tags a,b,c` in `packages add`, `list`, and `search`                       |
| `dependencies` | `Dependencies` | `[]Dependency` | `nil`                                                                               | List of `{ name: <package-label> }` entries that must be installed before this package                                               |
| `commands`     | `Commands`     | `[]string`     | `nil`                                                                               | Post-install shell commands executed sequentially via `sh -c`                                                                        |

### Dependency Item (`envkit.Dependency`)

| YAML Key | Go Field | Type     | Required | Description                                                             |
| -------- | -------- | -------- | -------- | ----------------------------------------------------------------------- |
| `name`   | `Name`   | `string` | Yes      | Must match another package's `Label()` in the same `packages.yaml` file |

## Variations & Common Patterns

### 1. Package Name vs. Executable Name (`name` vs. `executable`)

When the CLI binary differs from the package manager name, set both `name` and `executable`:

```yaml
- name: azure-cli
  executable: az
  provider: brew
  version: latest
```

- `Label()` returns `"azure-cli"` (used on CLI: `envkit packages install azure-cli`).
- `PkgName()` returns `"azure-cli"` (passed to `brew install azure-cli`).
- `BinName()` returns `"az"` (checked via `exec.LookPath("az")`).

### 2. Scoped npm Package or Homebrew Tap Formula (`package` and `tap`)

```yaml
- name: kube-capacity
  executable: kube-capacity
  provider: brew
  tap: robscott/tap
  package: robscott/tap/kube-capacity
  version: latest
```

- `Label()` returns `"kube-capacity"`.
- `PkgName()` returns `"robscott/tap/kube-capacity"`.
- `BrewProvider.Install` runs `brew tap robscott/tap` followed by `brew install robscott/tap/kube-capacity`.

### 3. Minimal Go Entry Deriving `BinName()` From `url`

```yaml
- name: goimports
  provider: go
  url: golang.org/x/tools/cmd/goimports
  version: latest
```

Because `executable` is omitted, `BinName()` strips any `@version` suffix from `url` and takes `path.Base(...)`, yielding `"goimports"`.

### 4. Unmanaged / Document-Only Entry (Empty `provider`)

```yaml
- name: custom-internal-cli
  executable: custom-internal-cli
  docs: https://internal.example.com/cli
  description: Installed manually from internal portal
```

When `provider` is empty, `Config.Validate` accepts the entry, `Manager.Install`/`Upgrade`/`Uninstall` reports `skipped: no provider` without failing the run, and `packages list` displays status `no provider`.

## How It Works / Order of Operations

### Validation Rules (`Config.Validate`)

Every CLI command that reads `packages.yaml` validates the entire file before acting:

1. Every entry must have a non-empty `Label()` (`name` or `executable`).
2. Duplicate `Label()` values are rejected.
3. Non-empty `provider` values must exist in the registered provider map (`providers.All()`).
4. Providers implementing `URLChecker` enforce their `url` syntax rules (see [Providers](providers.md)).
5. `interpreter` is rejected unless `provider == "curl"`; `args` is rejected unless the package is a `curl` package with `interpreter`.
6. `save: true` is rejected unless `provider == "git"`.
7. Every dependency must have a non-empty `name` matching another entry's `Label()` in the same file.
8. `topoSort` verifies the dependency graph contains no cycles.

### AST-Preserving Writes

`AddPackage`, `UpsertPackage`, `RemovePackage`, `AddDependencies`, `AddCommands`, and `SetSudo` parse and modify the raw `yaml.v3` AST (`*yaml.Node`) instead of re-encoding `Config`:

- Top-level keys (`install_path`), comments, and existing field order on untouched entries are preserved.
- Files starting with `---\n` retain their leading document marker.
- `AddPackage` and `UpsertPackage` re-sort `plugins` ascending by `strings.ToLower(label)` with case-sensitive tie-breaking (`cmp.Compare(la, lb)`).

## Edge Cases & Gotchas

- **`executable` vs. `commands` naming**: In YAML, `executable:` is the installed binary filename (set by CLI flag `--bin`), while `commands:` is the list of post-install shell commands (set by repeatable CLI flag `--command`).
- **Tilde expansion**: `~` expansion applies to `install_path` and `target` via `os.UserHomeDir()`. It is not expanded inside `url` or `commands` (though `sh -c` expands `~` inside shell commands at runtime).
- **Empty `plugins` key**: AST mutators (`AddPackage`, `RemovePackage`, etc.) require a top-level mapping with a sequence-valued `plugins` key; missing or non-list `plugins` returns an error.
- **Strict dependency scope**: Dependencies must be declared in the same `packages.yaml` file. Referencing a system binary not listed under `plugins` fails validation.
