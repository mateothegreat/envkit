# `envkit packages install`

Install missing packages (along with their transitive dependencies) declared in `packages.yaml`.

[← Back to CLI Reference](../../cli-reference.md)
[← Back to `envkit packages` Reference](index.md)

## Usage

```sh
envkit packages install [package...] [flags]
```

## Flags

| Flag           | Short | Type       | Default | Description                                                                                                                    |
| -------------- | ----- | ---------- | ------- | ------------------------------------------------------------------------------------------------------------------------------ |
| `--all`        | `-a`  | `bool`     | `false` | Install all packages in `packages.yaml` non-interactively                                                                      |
| `--missing`    | —     | `bool`     | `false` | Install only packages that are not currently installed                                                                         |
| `--provider`   | —     | `[]string` | `nil`   | Filter packages by provider(s): `asdf`, `brew`, `curl`, `github`, `git`, `go`, `helm`, `macports`, `npm`, `pnpm`, `pip`, `uvx` |
| `--tags`       | —     | `[]string` | `nil`   | Filter by tag(s) when no package names given, or attach/save tags onto targeted package(s)                                     |
| `--dependency` | —     | `[]string` | `nil`   | Repeatable dependency name(s) to install first and save onto targeted package(s)                                               |
| `--command`    | —     | `[]string` | `nil`   | Repeatable post-install command(s) to run (even if already installed) and save onto targeted package(s)                        |
| `--sudo`       | —     | `bool`     | `false` | Run post-install commands (and `curl` installs) with `sudo` and save `sudo: true` onto targeted package(s)                     |
| `--verbose`    | `-v`  | `bool`     | `false` | Print timestamped progress lines for each package (instead of TUI or summary-only mode)                                        |

[Global flags](../../globals.md) (`--config`, `--dry-run`, `--workers`) also apply.

## Behavior

- Running `envkit packages install` with no positional arguments installs every package in `packages.yaml` non-interactively (`--all` / `-a` states this explicitly).
- Expands transitive dependencies via `Config.SelectWithDeps` in topological order so dependencies always install before dependents.
- **Single-package streaming vs. batch mode**: When a single package is named as a positional argument and no extra dependencies expand the run, `envkit` streams subprocess `stdout`/`stderr` live and attaches `stdin` so interactive prompts such as `sudo` work directly. Multi-package TTY runs display a live Bubbletea progress bar and per-package status (`<name>:<provider>`); non-TTY batch runs emit timestamped progress lines and a summary.
- **Ctrl+C cancellation**: Pressing `Ctrl+C` during a batch run cancels pending installs gracefully; pressing it a second time exits immediately.

## Examples

```sh
# Install every package in packages.yaml
envkit packages install
envkit packages install --all

# Preview what would be installed without running mutating commands
envkit --dry-run packages install

# Install a single package (streams live output)
envkit packages install ripgrep

# Filter batch installs by status, provider, or tags
envkit packages install --missing
envkit packages install --missing --provider brew
envkit packages install --tags k8s,cli

# Install git-lfs before gat and persist the dependency to packages.yaml
envkit packages install gat --dependency git-lfs

# Run a post-install command on an already-installed package and save it
envkit packages install git-split-diffs \
  --command 'git config --global core.pager "git-split-diffs --color | less -RFX"'

# Run a git package's ./install script under sudo and save sudo: true
envkit packages install goto --sudo

# Print timestamped progress lines instead of TUI progress bar
envkit packages install --verbose
# Output: 2026-12-26 01:13:00 installing ripgrep with brew provider
#         2026-12-26 01:13:05 [ripgrep:brew] 1/3 installed
#         2026-12-26 01:13:06 installing jq with brew provider
#         2026-12-26 01:13:10 [jq:brew] 2/3 already installed
#         ...
#         summary (3 total, 15s): 1 installed, 2 already installed, 0 failed
```

## Notes

- Passing `--dependency`, `--command`, or `--sudo` without at least one positional package argument fails immediately rather than mutating every package in `packages.yaml`.
- `--dependency`, `--command`, `--sudo`, and `--tags` changes on targeted packages are persisted to `packages.yaml` only after installation succeeds and `--dry-run` is `false`.
