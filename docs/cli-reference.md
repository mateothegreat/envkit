# CLI Reference

`envkit` exposes package management operations under `envkit packages <subcommand>`, plus configuration inspection under `envkit config` and shell completions under `envkit completion`. All commands share [global persistent flags](globals.md) for manifest location, dry-run mode, and worker concurrency.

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

## Global Flags

See [Global CLI Flags & Environment](globals.md) for full details on `--config` (`-c`), `--dry-run` (`-n`), `--workers` (`-w`), `--version` (`-v`), `ENVKIT_PATH`, `NO_COLOR`, config file discovery precedence, and `Ctrl+C` handling.

## Commands

### Package Subcommands (`envkit packages`)

| Subcommand                                    | Alias | Usage                                     | Purpose                                                                                                                               |
| --------------------------------------------- | ----- | ----------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------- |
| [`add`](commands/packages/add.md)             | —     | `envkit packages add [name]`              | Validate and insert (or with `--force`, overwrite) a package in `packages.yaml`, or run the interactive wizard                        |
| [`browse`](commands/packages/browse.md)       | —     | `envkit packages browse`                  | Full-screen interactive Bubbletea TUI dashboard with fuzzy filter and single-key actions (default on TTY for `envkit packages`)       |
| [`doctor`](commands/packages/doctor.md)       | —     | `envkit packages doctor`                  | Validate manifest, check provider CLIs, `install_path`, missing binaries, and untrusted Homebrew taps                                 |
| [`edit`](commands/packages/edit.md)           | —     | `envkit packages edit [name]`             | Interactively edit an existing package entry in `packages.yaml` via Bubbletea                                                         |
| [`import`](commands/packages/import.md)       | —     | `envkit packages import [--provider ...]` | Discover locally installed tools across `brew`, `uvx`, `asdf`, `npm`, `pnpm`, `helm`, `macports`, and `go` missing from `packages.yaml` |
| [`install`](commands/packages/install.md)     | —     | `envkit packages install [package...]`    | Install missing packages (plus transitive dependencies)                                                                               |
| [`list`](commands/packages/list.md)           | —     | `envkit packages list [package...]`       | Check installation status and detected versions; print as a table, JSON, or YAML                                                      |
| [`remove`](commands/packages/remove.md)       | `rm`  | `envkit packages remove <name>`           | Remove a package entry from `packages.yaml` without uninstalling the binary                                                           |
| [`search`](commands/packages/search.md)       | —     | `envkit packages search [query...]`       | Search packages across all fields, check `PATH`, and detect installed versions                                                        |
| [`status`](commands/packages/status.md)       | —     | `envkit packages status [package...]`     | Print compact 3-column status (`NAME`, `PROVIDER`, `STATUS`)                                                                          |
| [`uninstall`](commands/packages/uninstall.md) | —     | `envkit packages uninstall [package...]`  | Uninstall packages (interactive multi-select picker when bare; `--all` or filters for batch)                                          |
| [`upgrade`](commands/packages/upgrade.md)     | —     | `envkit packages upgrade [package...]`    | Upgrade selected, filtered, or all packages                                                                                           |

### Top-Level Commands

| Command                                | Usage                                             | Purpose                                                                  |
| -------------------------------------- | ------------------------------------------------- | ------------------------------------------------------------------------ |
| [`config`](commands/config.md)         | `envkit config path [-q]`                         | Print the resolved `packages.yaml` path and every search location        |
| [`completion`](commands/completion.md) | `envkit completion <bash\|zsh\|fish\|powershell>` | Generate shell completions with dynamic package, tag, and provider hints |

## Shared Execution Model

### Targeting One Package vs. Batch Runs

When a single package is explicitly targeted as a positional argument (and no extra dependencies expand the run to multiple packages), `envkit` streams subprocess `stdout`/`stderr` live and attaches `stdin` so interactive prompts such as `sudo` work directly.

When no packages are named or multiple packages run (including a single package whose dependencies must also be checked/installed), command output is captured quietly and `envkit` prints timestamped progress lines (or a Bubbletea progress bar on a TTY) plus a summary:

```text
2026-12-25 10:46:33 [git-lfs:brew] 1/1 (1/2) already installed
2026-12-25 10:46:33 [fzf-tab:git] 1/1 (2/2) already installed

summary (2 total, 0s): 0 installed, 2 already installed, 0 failed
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
