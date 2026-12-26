# CLI Reference

`envkit` exposes all package management operations under `envkit packages <subcommand>`, sharing global flags for manifest location, dry-run mode, and worker concurrency.

## Quick Example

```sh
# List every package and its installation status
envkit packages list

# Dry-run installing a single package and its transitive dependencies
envkit -n packages install fzf-tab

# Add a curl installer script, run it via sh, and save it to packages.yaml
envkit packages add goku \
  --provider curl \
  --url https://raw.githubusercontent.com/jcaromiq/goku/v3.0.0/scripts/install.sh \
  --interpreter sh \
  --target /usr/local/bin \
  --install
```

## Configuration & Options Reference

### Global Persistent Flags (`envkit`)

| Flag        | Short | Type     | Default          | Description                                                                                                |
| ----------- | ----- | -------- | ---------------- | ---------------------------------------------------------------------------------------------------------- |
| `--config`  | `-c`  | `string` | _(auto-resolve)_ | Base config directory (or direct packages YAML file); overrides `ENVKIT_PATH` and default directory search |
| `--file`    | `-f`  | `string` | _(auto-resolve)_ | Explicit path to the packages YAML manifest (overrides `--config`, `ENVKIT_PATH`, and default search)      |
| `--dry-run` | `-n`  | `bool`   | `false`          | Log mutating commands without executing them; read-only status/version queries still run                   |
| `--workers` | `-w`  | `int`    | `10`             | Concurrency limit for status checks and non-serial provider installs (`<= 0` uses `10`)                    |

`envkit --version` (or `envkit -v`) prints the build version, for example `envkit v0.3.0`. Release builds set it with `-ldflags "-X main.version=<version>"` (`make install-cli` does this from `git describe`); other builds report the module version recorded by the Go toolchain, or `dev` under `go run`.

`envkit config path` prints the packages file envkit uses, followed by every location it considers in precedence order and whether a file exists there. The location in use is marked `<- used`. Pass `--quiet` (`-q`) to print only the path, for example `$EDITOR "$(envkit config path -q)"`.

#### Config File Discovery

When `--file` is not set, `envkit` resolves the base config directory and `packages.yaml` in this order:

1. `--config` / `-c` (directory `<dir>/packages.yaml` or direct YAML file path)
2. `ENVKIT_PATH` environment variable (base config directory `<dir>/packages.yaml` or direct YAML file path)
3. Recursive upward search for `.envkit/` starting from the current working directory (`./.envkit/`, `../.envkit/`, ...)
4. `~/.envkit/`
5. `~/.config/envkit/` (and `$XDG_CONFIG_HOME/envkit/` when set)
6. `./packages.yaml` in the current working directory (fallback)

### Subcommands (`envkit packages`)

| Subcommand  | Alias | Usage                                     | Purpose                                                                                                                          |
| ----------- | ----- | ----------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------- |
| `add`       | —     | `envkit packages add <name>`              | Validate and insert (or with `--force`, overwrite) a package in the manifest                                                     |
| `edit`      | —     | `envkit packages edit [name]`             | Interactively edit an existing package entry in `packages.yaml` via Bubbletea                                                    |
| `remove`    | `rm`  | `envkit packages remove <name>`           | Remove a package entry from the manifest without uninstalling the binary                                                         |
| `list`      | —     | `envkit packages list [package...]`       | Check installation status and print packages as a table, JSON, or YAML                                                           |
| `search`    | —     | `envkit packages search [query...]`       | Search packages, print every `packages.yaml` field, check `PATH`, and detect installed versions                                  |
| `status`    | —     | `envkit packages status [package...]`     | Print compact 3-column status (`name`, `provider`, `status`)                                                                     |
| `install`   | —     | `envkit packages install [package...]`    | Install missing packages (plus transitive dependencies)                                                                          |
| `upgrade`   | —     | `envkit packages upgrade [package...]`    | Upgrade selected packages (or filtered/all packages)                                                                             |
| `uninstall` | —     | `envkit packages uninstall [package...]`  | Uninstall packages (interactive multi-select picker when bare; `--all` or filters for batch)                                     |
| `doctor`    | —     | `envkit packages doctor`                  | Validate manifest, check provider CLIs, `install_path`, missing binaries, and untrusted taps                                     |
| `import`    | —     | `envkit packages import [--provider ...]` | Discover locally installed `brew`, `uvx`, and `asdf` tools missing from `packages.yaml` (all three when `--provider` is omitted) |
| `browse`    | —     | `envkit packages browse`                  | Full-screen interactive Bubbletea TUI dashboard with fuzzy filter and single-key actions                                         |

### `packages add` Flags

| Flag            | Type       | Default                   | Description                                                                                                                      |
| --------------- | ---------- | ------------------------- | -------------------------------------------------------------------------------------------------------------------------------- |
| `--provider`    | `string`   | _(required)_              | Provider name: `asdf`, `brew`, `go`, `npm`, `pnpm`, `curl`, `github`, `git`, `helm`, `macports`, `pip`, `uvx`                    |
| `--version`     | `string`   | `latest`                  | Version/tag pin or `latest`                                                                                                      |
| `--bin`         | `string`   | `<name>`                  | Executable filename written to YAML `executable:` for `PATH` checks and binary placement                                         |
| `--url`         | `string`   | `""`                      | Provider-specific source URL, Go module path, or GitHub `owner/repo`                                                             |
| `--package`     | `string`   | `""` (`<name>` for `uvx`) | Provider package identifier override (e.g. `robscott/tap/kube-capacity` or `httpie`); always written to YAML for `provider: uvx` |
| `--tap`         | `string`   | `""`                      | Homebrew tap name in `owner/repo` format (e.g. `robscott/tap`)                                                                   |
| `--cask`        | `bool`     | `false`                   | Install Homebrew package as a cask (`--cask`, `brew` provider only)                                                              |
| `--target`      | `string`   | `""`                      | Install directory override for `curl`/`github` binaries or `git` checkouts                                                       |
| `--interpreter` | `string`   | `""`                      | Interpreter for `curl` installer scripts (e.g. `sh`, `bash -e`, `python3`)                                                       |
| `--save`        | `bool`     | `false`                   | Keep `git` repository checkout on disk instead of using a temporary directory                                                    |
| `--sudo`        | `bool`     | `false`                   | Execute post-install commands (and `curl` scripts/downloads) via `sudo`                                                          |
| `--docs`        | `string`   | `""`                      | Informational documentation URL (never executed)                                                                                 |
| `--description` | `string`   | `""`                      | Human-readable summary                                                                                                           |
| `--tags`        | `[]string` | `nil`                     | Comma-separated (or repeatable) tags to associate with the package (e.g. `--tags a,b,c`)                                         |
| `--dependency`  | `[]string` | `nil`                     | Repeatable (or comma-separated) package labels that must install first                                                           |
| `--command`     | `[]string` | `nil`                     | Repeatable post-install shell command (preserves commas and quotes)                                                              |
| `--install`     | `bool`     | `false`                   | Install the package (and missing dependencies) before writing it to the manifest                                                 |
| `--force`       | `bool`     | `false`                   | Overwrite an existing manifest entry, reinstall even if already installed, and run commands                                      |

Running `envkit packages add` with no positional arguments and no flags launches the interactive Bubbletea wizard (picks provider first, then asks provider-specific questions including tags). For `github` and `brew`, the wizard asynchronously auto-fetches description, docs URL, and Formula vs. Cask detection from the GitHub API and `brew info --json=v2`. Passing `--dry-run` skips writing to `packages.yaml`.

### `packages install` Flags

| Flag           | Type       | Default | Description                                                                                                |
| -------------- | ---------- | ------- | ---------------------------------------------------------------------------------------------------------- |
| `--all` / `-a` | `bool`     | `false` | Install all packages in the packages file non-interactively                                                |
| `--missing`    | `bool`     | `false` | Install only packages that are not currently installed                                                     |
| `--provider`   | `[]string` | `nil`   | Filter packages by provider(s) (e.g. `--provider brew,uvx`)                                                |
| `--tags`       | `[]string` | `nil`   | Filter by tag(s) when no package names given, or attach/save tags onto targeted package(s)                 |
| `--dependency` | `[]string` | `nil`   | Repeatable dependency name(s) to install first and save onto targeted package(s)                           |
| `--command`    | `[]string` | `nil`   | Repeatable post-install command(s) to run (even if already installed) and save onto targeted package(s)    |
| `--sudo`       | `bool`     | `false` | Run post-install commands (and `curl` installs) with `sudo` and save `sudo: true` onto targeted package(s) |

Running `envkit packages install` with no positional arguments installs every package in `packages.yaml` non-interactively; `--all` (`-a`) states that explicitly. Pass `--missing`, `--provider`, or `--tags` to filter batch installs. Multi-package TTY runs display live Bubbletea per-provider spinners and progress bars.

### `packages upgrade`, `uninstall`, `list`, `status`, `search`, `doctor`, and `import` Flags

| Subcommand  | Flag         | Short | Type       | Default | Description                                                            |
| ----------- | ------------ | ----- | ---------- | ------- | ---------------------------------------------------------------------- |
| `upgrade`   | `--provider` | —     | `[]string` | `nil`   | Filter packages by provider(s) (e.g. `--provider brew,uvx`)            |
| `upgrade`   | `--tags`     | —     | `[]string` | `nil`   | Filter packages by tag(s) (e.g. `--tags k8s,cli`)                      |
| `uninstall` | `--all`      | `-a`  | `bool`     | `false` | Uninstall all packages in `packages.yaml`                              |
| `uninstall` | `--provider` | —     | `[]string` | `nil`   | Filter packages by provider(s)                                         |
| `uninstall` | `--tags`     | —     | `[]string` | `nil`   | Filter packages by tag(s)                                              |
| `uninstall` | `--remove`   | —     | `bool`     | `false` | Remove uninstalled package(s) from `packages.yaml` (requires target)   |
| `list`      | `--output`   | `-o`  | `string`   | `table` | Output format: `table`, `json`, or `yaml`                              |
| `list`      | `--provider` | —     | `[]string` | `nil`   | Filter packages by provider(s)                                         |
| `list`      | `--tags`     | —     | `[]string` | `nil`   | Filter packages matching any given tag (e.g. `--tags a,b,c`)           |
| `list`      | `--missing`  | —     | `bool`     | `false` | Show only packages that are not installed                              |
| `status`    | `--provider` | —     | `[]string` | `nil`   | Filter packages by provider(s)                                         |
| `status`    | `--tags`     | —     | `[]string` | `nil`   | Filter packages by tag(s)                                              |
| `status`    | `--missing`  | —     | `bool`     | `false` | Show only packages that are not installed                              |
| `search`    | `--output`   | `-o`  | `string`   | `table` | Output format: `table`, `json`, or `yaml`                              |
| `search`    | `--provider` | —     | `[]string` | `nil`   | Filter packages by provider(s)                                         |
| `search`    | `--tags`     | —     | `[]string` | `nil`   | Filter packages matching any given tag (e.g. `--tags a,b,c`)           |
| `search`    | `--verbose`  | `-v`  | `bool`     | `false` | Show all `packages.yaml` fields in the extended multi-line detail view |
| `doctor`    | `--output`   | `-o`  | `string`   | `table` | Output format: `table`, `json`, or `yaml`                              |
| `import`    | `--provider` | —     | `string`   | —       | Provider to scan: `brew`, `uvx`, or `asdf` (required)                  |
| `import`    | `--all`      | `-a`  | `bool`     | `false` | Import all discovered packages without interactive prompt              |

### Shell Completions

`envkit` includes Cobra shell completions with dynamic package name, `--tags`, and `--provider` completion:

```sh
# zsh (current shell)
eval "$(envkit completion zsh)"
# or persist in an fpath completion directory:
# envkit completion zsh > "${fpath[1]}/_envkit"

# bash
eval "$(envkit completion bash)"

# fish
envkit completion fish | source
```

## Variations & Common Patterns

### 1. Targeting One Package vs. Batch Runs (Streaming vs. Captured Output)

When a single package is explicitly targeted as a positional argument (and no extra dependencies expand the run to multiple packages), `envkit` streams subprocess `stdout`/`stderr` live and attaches `stdin` so interactive prompts such as `sudo` work directly:

```sh
# Streams live output and attaches stdin
envkit packages install ripgrep

# Multiple positional arguments run in batch mode
envkit packages install ripgrep fzf
```

When no packages are named or multiple packages run (including a single package whose dependencies must also be checked/installed), command output is captured quietly and `envkit` prints one timestamped progress line per package plus a summary:

```sh
envkit packages install
```

Example output:

```text
2026-12-25 10:46:33 [git-lfs:brew] 1/1 (1/2) already installed
2026-12-25 10:46:33 [fzf-tab:git] 1/1 (2/2) already installed

summary (2 total, 0s): 0 installed, 2 already installed, 0 failed
```

### 2. Inspecting Packages in Table, JSON, or YAML

```sh
# Colorized table when stdout is a TTY; tab-aligned plain text when piped
envkit packages list

# Machine-readable JSON for scripting with jq
envkit packages list --output json | jq '.[] | select(.status == "not installed") | .name'

# Filter to specific packages or tags
envkit packages list fzf git-lfs -o yaml
envkit packages list --tags k8s,cli

# Search across all manifest fields (including tags), check PATH, and probe versions
envkit packages search kube --tags k8s
envkit packages search ripgrep --verbose
envkit packages search ripgrep -o json
```

Example JSON item from `packages list -o json`:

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

### 3. Adding Packages Across All Providers (Full Flag Examples)

Use `--bin` when the installed executable name differs from the package name, quote each `--command` string so spaces and pipes stay intact, and pass only the bare Python package spec (e.g. `'httptap[completion]'`) to `--package` for `uvx`:

```sh
# asdf — pinned version from a custom plugin repo
envkit packages add opentofu \
  --provider asdf \
  --bin tofu \
  --url https://github.com/virtualroot/asdf-opentofu.git \
  --version 1.11.6 \
  --docs https://opentofu.org/docs/ \
  --description "Open-source Terraform fork" \
  --tags iac,terraform,cloud \
  --install

# brew — third-party tap formula with dependency and post-install command
envkit packages add kube-capacity \
  --provider brew \
  --bin kube-capacity \
  --tap robscott/tap \
  --package robscott/tap/kube-capacity \
  --version latest \
  --docs https://github.com/robscott/kube-capacity \
  --description "Kubernetes cluster resource capacity overview" \
  --tags k8s,monitoring,resources \
  --dependency kubectl \
  --command 'kube-capacity --help > /dev/null' \
  --install

# go — module path (no scheme) with dependency
envkit packages add gat \
  --provider go \
  --bin gat \
  --url github.com/koki-develop/gat \
  --version latest \
  --docs https://github.com/koki-develop/gat \
  --description "cat alternative written in Go" \
  --tags files,pager,cat \
  --dependency git-lfs \
  --install

# npm — scoped global package with different executable name
envkit packages add "@opencode/cli" \
  --provider npm \
  --bin opencode \
  --package "@opencode/cli" \
  --version latest \
  --docs https://opencode.ai \
  --description "AI coding agent CLI" \
  --tags ai,agent,coding \
  --dependency node \
  --install

# pnpm — global Node CLI
envkit packages add markdown-cleaner-cli \
  --provider pnpm \
  --bin mdclean \
  --package markdown-cleaner-cli \
  --version latest \
  --docs https://ioncakephper.github.io/markdown-cleaner-cli \
  --description "Clean and normalize Markdown files" \
  --tags markdown,formatter \
  --dependency node \
  --install

# curl — installer script run via interpreter with target directory and sudo
envkit packages add goku \
  --provider curl \
  --bin goku \
  --url https://raw.githubusercontent.com/jcaromiq/goku/v3.0.0/scripts/install.sh \
  --interpreter sh \
  --target /usr/local/bin \
  --sudo \
  --docs https://goku.observabilityinsight.com \
  --description "Fast HTTP load testing tool" \
  --tags benchmark,load-testing,http \
  --install

# github — prebuilt release asset with custom target and post-install commands
envkit packages add diff-so-fancy \
  --provider github \
  --bin diff-so-fancy \
  --url so-fancy/diff-so-fancy \
  --version latest \
  --target /usr/local/bin \
  --docs https://github.com/so-fancy/diff-so-fancy \
  --description "Human-readable git diff pager" \
  --tags git,diff,pager \
  --command 'git config --global core.pager "diff-so-fancy | less --tabs=4 -RF"' \
  --command 'git config --global interactive.diffFilter "diff-so-fancy --patch"' \
  --install

# git (temporary checkout) — clone to temp dir, run sudo installer, clean up
envkit packages add goto \
  --provider git \
  --bin goto \
  --url https://github.com/iridakos/goto.git \
  --version latest \
  --target /usr/local/bin \
  --command './install' \
  --sudo \
  --docs https://iridakos.com/programming/2019/04/10/shell-navigation-with-autocomplete \
  --description "Shell directory bookmark navigation" \
  --tags shell,navigation \
  --install

# git (saved checkout) — keep repository on disk with --save and dependency
envkit packages add fzf-tab \
  --provider git \
  --bin fzf-tab \
  --url https://github.com/Aloxaf/fzf-tab \
  --version latest \
  --target ~/.fzf-tab \
  --save \
  --docs https://github.com/Aloxaf/fzf-tab \
  --description "Replace zsh tab completion menu with fzf" \
  --tags shell,zsh,completion,fuzzy \
  --dependency fzf \
  --install

# helm — pinned Helm CLI plugin depending on helm
envkit packages add diff \
  --provider helm \
  --bin helm-diff \
  --url https://github.com/databus23/helm-diff \
  --version 3.9.14 \
  --docs https://github.com/databus23/helm-diff \
  --description "Preview Helm upgrade changes as a diff" \
  --tags k8s,helm,diff \
  --dependency helm \
  --install

# pip — Python package installed via `pip3 install`
envkit packages add httpie \
  --provider pip \
  --bin http \
  --package httpie \
  --version latest \
  --docs https://httpie.io/docs/cli \
  --description "Human-friendly HTTP CLI client" \
  --tags http,api,testing \
  --dependency python \
  --install

# uvx — Python tool with extras installed via `uv tool install`
envkit packages add httptap \
  --provider uvx \
  --bin httptap \
  --package 'httptap[completion]' \
  --version latest \
  --docs https://docs.httptap.dev \
  --description "HTTP request timing and waterfall inspector" \
  --tags http,testing,network \
  --dependency uv \
  --install
```

### 4. Reinstalling and Overwriting an Existing Package With `--force`

```sh
envkit packages add goku \
  --provider curl \
  --url https://raw.githubusercontent.com/jcaromiq/goku/v3.0.0/scripts/install.sh \
  --interpreter sh \
  --target /usr/local/bin \
  --force
```

With `--force`, `packages add` overwrites any existing `goku` entry in `packages.yaml`, runs installation even if `goku` is already on `PATH`, executes all configured `--command` entries, and prints `updated goku (curl, latest) in packages.yaml`.

### 5. Attaching Dependencies, Commands, or `--sudo` During `packages install`

```sh
# Install git-lfs before gat and persist the dependency
envkit packages install gat --dependency git-lfs

# Run a post-install command on an already-installed package and save it
envkit packages install git-split-diffs \
  --command 'git config --global core.pager "git-split-diffs --color | less -RFX"'

# Run a git package's ./install script under sudo and save sudo: true
envkit packages install goto --sudo
```

### 6. Removing an Entry From `packages.yaml` Without Uninstalling

```sh
# Removes only the YAML entry; leaves the installed binary untouched
envkit packages remove telnet
envkit packages rm telnet

# Uninstalls the binary from the system; leaves packages.yaml untouched
envkit packages uninstall maclaunch

# Uninstalls the binary and removes the entry from packages.yaml
envkit packages uninstall maclaunch --remove
```

## How It Works / Order of Operations

1. **Flag parsing**: Cobra binds global flags (`-f`, `-n`, `-w`) onto a shared `Options` struct before dispatching to the subcommand.
2. **Load and validate**: `envkit.Load` reads `opts.File` and `Config.Validate` checks duplicate labels, known providers, provider-specific `URLChecker` rules, provider-only flags (`interpreter`, `save`), dependency existence, and cycles.
3. **Selection**: `install` calls `Config.SelectWithDeps` (expanding transitive dependencies in topological order); `upgrade`, `uninstall`, `status`, and `list` call `Config.Select` (affecting only the named entries).
4. **Execution and reporting**: `Manager` runs the action, prints per-package progress lines, and on failure prints all leaf errors under an `errors:` heading before returning `<N> package(s) failed` with exit code `1`.
5. **Manifest persistence**: `packages add` writes via `AddPackage` (or `UpsertPackage` with `--force`) only after validation and any requested install succeed. `packages install` writes `--dependency`, `--command`, and `--sudo` changes only after install succeeds and `--dry-run` is `false`.

## Edge Cases & Gotchas

- **Duplicate entry hint on** `packages add`: Without `--force`, adding an existing package returns `package "<name>" already exists in <file>` followed by `Install it now with envkit packages install <name>`.
- **Failed** `packages add --install`: When validation or installation fails, `packages.yaml` is left unmodified and stderr prints `<name> was not added to <file>`.
- **No** `-f` **shorthand for** `--force`: `-f` is bound globally to `--file`, so force requires the long flag `--force`.
- **TTY color detection**: ANSI colors are enabled only when stdout/stderr is a character device (`os.ModeCharDevice`) and `NO_COLOR` is unset or empty.
- **No automatic dependency uninstall**: `packages uninstall <name>` removes only `<name>`, never its dependencies, to avoid breaking other packages that share them.
- **Required target for mutating** `packages install` **/** `uninstall` **flags**: Passing `--dependency`, `--command`, or `--sudo` to `packages install` — or `--remove` to `packages uninstall` — without at least one positional package argument fails immediately rather than mutating every package in `packages.yaml`.
