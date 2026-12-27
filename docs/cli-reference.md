# CLI Reference

`envkit` exposes package management operations under `envkit packages <subcommand>`, plus configuration inspection under `envkit config` and shell completions under `envkit completion`. All commands share [global persistent flags](globals.md) for manifest location, dry-run mode, and worker concurrency.

## Quick Examples

List every package and its installation status:

```properties
envkit packages list

NAME                         VERSION     PROVIDER  EXECUTABLE                  DESCRIPTION                                                                                                                                                                                   STATUS
@opencode/cli                2.6.7       npm       opencode                    The open source coding agent.                                                                                                                                                                 installed
aicommit                     1.0.0       brew      aicommit                    AI-assisted Git commit messages                                                                                                                                                               installed
air                          0.13.0      brew      air                         Fast and opinionated formatter for R code                                                                                                                                                     installed

...[snipped]...

yamllint                     1.38.0      asdf      yamllint                    Linter for YAML files                                                                                                                                                                         installed
yq                           4.55.1      asdf      yq                          Command-line YAML, JSON, and XML processor                                                                                                                                                    installed
zedis                        0.8.3       brew      zedis                       Redis GUI built with Rust and GPUI                                                                                                                                                            installed
zoxide                       0.9.9       brew      zoxide                      Shell extension to navigate your filesystem faster                                                                                                                                            installed

```

Dry-run installing a single package and its transitive dependencies:

```properties
envkit --dry-run packages install fzf-tab

$ git clone https://github.com/Aloxaf/fzf-tab /Users/mateo/.fzf-tab

summary (1 total, 0s): 1 installed, 0 already installed, 0 failed
```

Add a curl installer script, run it via sh, and save it to packages.yaml:

```properties
envkit packages add goku \
  --provider curl \
  --url https://raw.githubusercontent.com/jcaromiq/goku/v3.0.0/scripts/install.sh \
  --interpreter sh \
  --target /usr/local/bin \
  --install

goku-macOS-x86_64
Downloading goku from https://github.com/jcaromiq/goku/releases/download/v3.0.0/goku-macOS-x86_64.tar.gz ...

2026-12-26 09:22:37 (24.3 MB/s) - ‘/var/folders/jl/sjm9dx655cs24z0s93zmfx7r0000gn/T/tmp.vsmi5wpfdu/input.tar.gz’ saved [2547489/2547489]

Moving /var/folders/jl/sjm9dx655cs24z0s93zmfx7r0000gn/T/tmp.vsmi5wpfdu/goku to ./goku ...

You can now run the goku using './goku'

summary (1 total, 2.71s): 1 installed, 0 already installed, 0 failed
```

## Global Flags

See [Global CLI Flags & Environment](globals.md) for full details on `--config` (`-c`), `--dry-run` (`-n`), `--workers` (`-w`), `--version` (`-v`), `ENVKIT_PATH`, `NO_COLOR`, config file discovery precedence, and `Ctrl+C` handling.

## Commands

### Top-Level Commands

| Command                                | Usage                                             | Purpose                                                                  |
| -------------------------------------- | ------------------------------------------------- | ------------------------------------------------------------------------ |
| [`config`](commands/config.md)         | `envkit config path [-q]`                         | Print the resolved `packages.yaml` path and every search location        |
| [`completion`](commands/completion.md) | `envkit completion <bash\|zsh\|fish\|powershell>` | Generate shell completions with dynamic package, tag, and provider hints |

### Package Subcommands (`envkit packages`)

| Subcommand                                          | Usage                                     | Purpose                                                                                                                                 |
| --------------------------------------------------- | ----------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------- |
| [`add`](commands/packages/add.md)                   | `envkit packages add [name]`              | Validate and insert (or with `--force`, overwrite) a package in `packages.yaml`, or run the interactive wizard                          |
| [`browse`](commands/packages/browse.md)             | `envkit packages browse`                  | Full-screen interactive Bubbletea TUI dashboard with fuzzy filter and single-key actions (default on TTY for `envkit packages`)         |
| [`doctor`](commands/packages/doctor.md)             | `envkit packages doctor`                  | Validate manifest, check provider CLIs, `install_path`, missing binaries, and untrusted Homebrew taps                                   |
| [`edit`](commands/packages/edit.md)                 | `envkit packages edit [name]`             | Interactively edit an existing package entry in `packages.yaml` via Bubbletea                                                           |
| [`import`](commands/packages/import.md)             | `envkit packages import [--provider ...]` | Discover locally installed tools across `brew`, `uvx`, `asdf`, `npm`, `pnpm`, `helm`, `macports`, and `go` missing from `packages.yaml` |
| [`install`](commands/packages/install.md)           | `envkit packages install [package...]`    | Install missing packages (plus transitive dependencies)                                                                                 |
| [`list`](commands/packages/list.md)                 | `envkit packages list [package...]`       | Check installation status and detected versions; print as a table, JSON, or YAML                                                        |
| [`providers`](commands/packages/providers/index.md) | `envkit packages providers`               | List all built-in providers with their purpose and use cases                                                                            |
| [`remove`](commands/packages/remove.md)             | `envkit packages remove <name>`           | Remove a package entry from `packages.yaml` without uninstalling the binary                                                             |
| [`search`](commands/packages/search.md)             | `envkit packages search [query...]`       | Search packages across all fields, check `PATH`, and detect installed versions                                                          |
| [`status`](commands/packages/status.md)             | `envkit packages status [package...]`     | Print compact 3-column status (`NAME`, `PROVIDER`, `STATUS`)                                                                            |
| [`uninstall`](commands/packages/uninstall.md)       | `envkit packages uninstall [package...]`  | Uninstall packages (interactive multi-select picker when bare; `--all` or filters for batch)                                            |
| [`upgrade`](commands/packages/upgrade.md)           | `envkit packages upgrade [package...]`    | Upgrade selected, filtered, or all packages                                                                                             |

### Dotfile Subcommands (`envkit dotfiles`)

| Subcommand                                      | Usage                               | Purpose                                                                             |
| ----------------------------------------------- | ----------------------------------- | ----------------------------------------------------------------------------------- |
| [`install`](commands/dotfiles/install.md)         | `envkit dotfiles install [name...]`    | Link or copy dotfiles to their target locations                                    |
| [`uninstall`](commands/dotfiles/uninstall.md)         | `envkit dotfiles uninstall [name...]`  | Remove dotfile links and optionally restore backups                                 |
| [`list`](commands/dotfiles/list.md)             | `envkit dotfiles list [name...]`    | List dotfiles with status, provider, and other metadata                             |
| [`status`](commands/dotfiles/status.md)         | `envkit dotfiles status [name...]`  | Show detailed link status and detect drift                                          |
| [`add`](commands/dotfiles/add.md)               | `envkit dotfiles add [name]`        | Interactive wizard to add a new dotfile entry                                       |
| [`edit`](commands/dotfiles/edit.md)             | `envkit dotfiles edit [name]`       | Interactively edit an existing dotfile entry                                        |
| [`browse`](commands/dotfiles/browse.md)         | `envkit dotfiles browse`            | Full-screen TUI dashboard for dotfiles (auto-opens on TTY for `envkit dotfiles`)    |
| [`doctor`](commands/dotfiles/doctor.md)         | `envkit dotfiles doctor`            | Validate manifest and check dotfile status and drift                                |

## Shared Execution Model

### Targeting One Package vs. Batch Runs

When a single package is explicitly targeted as a positional argument (and no extra dependencies expand the run to multiple packages), `envkit` streams subprocess `stdout`/`stderr` live and attaches `stdin` so interactive prompts such as `sudo` work directly.

```bash
$ envkit packages add --install --provider brew gat

==> Pouring gat--0.32.0.arm64_tahoe.bottle.tar.gz
🍺  /opt/homebrew/Cellar/gat/0.32.0: 11 files, 16.5MB
==> Caveats
zsh completions have been installed to:
  /opt/homebrew/share/zsh/site-functions

summary (1 total, 3.37s): 1 installed, 0 already installed, 0 failed
added gat (brew, latest) to /Users/mateo/.envkit/packages.yaml
```

When no packages are named or multiple packages run (including a single package whose dependencies must also be checked/installed), command output is captured quietly and `envkit` prints timestamped progress lines (or a Bubbletea progress bar on a TTY) plus a summary:

```bash
$ envkit packages install

  ✓ Progress: ██████████████████████ 152/152

summary (152 total, 3.2s): 2 installed, 150 already installed, 0 failed
```

### Order of Operations

1. **Flag parsing**: Cobra binds global flags (`-c`, `-n`, `-w`) onto a shared `Options` struct before dispatching to the subcommand.
2. **Load and validate**: `envkit.Load` reads the resolved manifest and `Config.Validate` checks duplicate labels, known providers, provider-specific `URLChecker` rules, provider-only flags (`interpreter`, `save`), dependency existence, and cycles.
3. **Selection**: `install` calls `Config.SelectWithDeps` (expanding transitive dependencies in topological order); `upgrade`, `uninstall`, `status`, and `list` call `Config.Select` (affecting only the named entries).
4. **Execution and reporting**: `Manager` runs the action, prints per-package progress lines, and on failure prints all leaf errors under an `errors:` heading before returning `<N> package(s) failed` with exit code `1`.
5. **Manifest persistence**: Mutating commands write via AST-preserving YAML edits only after validation and any requested action succeed (and `--dry-run` is `false`).

## Edge Cases & Gotchas

- **TTY color detection**: ANSI colors are enabled only when stdout/stderr is a character device (`os.ModeCharDevice`) and `NO_COLOR` is unset or empty.
- **No automatic dependency uninstall**: `packages uninstall <name>` removes only `<name>`, never its dependencies, to avoid breaking other packages that share them.
- **Required target for mutating flags**: Passing `--dependency`, `--command`, or `--sudo` to `packages install` — or `--remove` to `packages uninstall` — without at least one target package fails immediately rather than mutating every package in `packages.yaml`.
