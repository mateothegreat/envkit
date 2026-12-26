# envkit

```
                              $$\       $$\   $$\
                              $$ |      \__|  $$ |
 $$$$$$\  $$$$$$$\ $$\    $$\ $$ |  $$\ $$\ $$$$$$\
$$  __$$\ $$  __$$\\$$\  $$  |$$ | $$  |$$ |\_$$  _|
$$$$$$$$ |$$ |  $$ |\$$\$$  / $$$$$$  / $$ |  $$ |
$$   ____|$$ |  $$ | \$$$  /  $$  _$$<  $$ |  $$ |$$\
\$$$$$$$\ $$ |  $$ |  \$  /   $$ | \$$\ $$ |  \$$$$  |
 \_______|\__|  \__|   \_/    \__|  \__|\__|   \____/
```

`envkit` is a Go CLI and library for declaring, installing, upgrading, uninstalling, and inspecting developer tools from a single `packages.yaml` manifest across twelve package managers (`asdf`, `brew`, `go`, `npm`, `pnpm`, `curl`, `github`, `git`, `helm`, `macports`, `pip`, and `uvx`).

## How It Works

- **Declarative manifest with AST-preserving edits**: `packages.yaml` lists tools under `plugins` and is resolved via `--file`, `--config`, `ENVKIT_PATH`, recursive upward `.envkit/` discovery from `cwd`, `~/.envkit/`, `~/.config/envkit/`, or `./packages.yaml`. Mutating commands (`packages add`, `packages remove`, `packages install` with `--dependency`/`--command`/`--sudo`/`--tags`) edit the raw `yaml.v3` AST so comments, formatting, and top-level keys stay intact while keeping entries sorted by name.
- **Parallel installs with per-provider serialization**: Different providers run concurrently. Providers with shared global locks (`brew`, `macports`, `npm`, `pnpm`, `pip`) run one package at a time; all others (`asdf`, `go`, `curl`, `github`, `git`, `helm`, `uvx`) fan out up to `--workers` (default `10`).
- **PATH-first status detection**: Before invoking slower package managers, `envkit` checks `PATH` via `exec.LookPath` and memoizes expensive read-only queries such as `brew list --versions` once per run.
- **Transitive dependencies and post-install commands**: Packages can declare `dependencies` that install first across providers via per-package completion gates, and post-install `commands` executed via `sh -c` (or `sudo sh -c` when `sudo: true`).
- **Safe dry-run and strict pre-write validation**: Global `--dry-run` (`-n`) logs mutating commands without executing them or persisting `packages install` flag updates. `packages add --install` validates and installs before writing to `packages.yaml`.

```text
packages.yaml
   │
   ▼  Load + Validate (provider URL rules, dependency refs, cycle check)
Select / SelectWithDeps ──► topoSort
   │
   ▼  Group by provider (run groups concurrently)
┌──────────────┬───────────────┬───────────────────────────────┐
│ brew / npm / │ asdf / go /   │ curl / github / git / helm    │
│ pnpm (1 wrk) │ (N workers)   │ (N workers)                   │
└──────┬───────┴───────┬───────┴───────────────┬───────────────┘
       ▼               ▼                       ▼
   waitDeps ──► isInstalled? ──► Provider.Install ──► post-install commands
       │
       ▼
   Per-provider progress lines + summary + collected error block
```

## Requirements & Install

Requires Go `1.27.5` or newer (as declared in `go.mod`) plus whichever underlying package managers your manifest references (`brew`, `asdf`, `go`, `npm`, `pnpm`, `curl`, `git`, `helm`).

Install the CLI into `$(go env GOPATH)/bin/envkit`:

```sh
make install-cli
```

Or build directly:

```sh
go build -o "$(go env GOPATH)/bin/envkit" ./cmd/envkit
```

Run without installing:

```sh
go run ./cmd/envkit packages list
```

## 60-Second Quickstart

Create a `packages.yaml` manifest:

```yaml
---
install_path: ~/.local/bin
plugins:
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
  - name: ripgrep
    executable: rg
    provider: brew
    version: latest
```

Inspect what is installed, preview an install with `--dry-run`, then install:

```sh
# Check status in a colorized table (or -o json / -o yaml), optionally filtered
envkit packages list
envkit packages list --tags cli,git --missing
envkit packages list --provider brew

# Interactive TUI dashboard (fuzzy search, live status, single-key install/upgrade/edit/uninstall/open docs)
envkit packages
envkit packages browse

# Search packages (table by default, --verbose for all fields), check PATH, and detect versions
envkit packages search ripgrep
envkit packages search ripgrep --verbose

# Preview commands without making changes
envkit --dry-run packages install --all

# Launch interactive Bubbletea wizard to add or install packages (no args/flags)
# Automatically fetches description, docs, and brew Formula/Cask type for github/brew
envkit packages add
envkit packages install

# Filter batch installs/upgrades by tags, provider, or missing status (with live progress bars on TTY)
envkit packages install --all
envkit packages install --tags k8s
envkit packages install --missing --provider brew
envkit packages upgrade --provider brew

# Interactively edit an existing package without hand-editing YAML
envkit packages edit ripgrep

# Validate manifest, check provider CLIs, missing binaries, and untrusted brew taps
envkit packages doctor

# Discover locally installed tools not yet in packages.yaml and import them
envkit packages import --provider brew

# Enable dynamic shell completions (zsh, bash, fish)
eval "$(envkit completion zsh)"

# Add and install a new tool with post-install git configuration
envkit packages add diff-so-fancy \
  --provider github \
  --url so-fancy/diff-so-fancy \
  --command 'git config --global core.pager "diff-so-fancy | less --tabs=4 -RF"' \
  --install
```

## Documentation

| Guide                                                                     | Covers                                                                                                    |
| ------------------------------------------------------------------------- | --------------------------------------------------------------------------------------------------------- |
| [Documentation Index](docs/readme.md)                                     | Overview of all reference documents                                                                       |
| [CLI Reference](docs/cli-reference.md)                                    | Global flags, every `packages` subcommand, output modes, streaming vs. batch output, and exit behavior    |
| [Configuration (`packages.yaml`)](docs/configuration.md)                  | Top-level keys, every `Package` field, validation rules, AST-preserving edits, and sorting                |
| [Providers](docs/providers.md)                                            | Mechanics, URL rules, concurrency, version pinning, and edge cases for all 11 providers                   |
| [Dependencies & Post-Install Commands](docs/dependencies-and-commands.md) | `dependencies`, topological ordering, completion gates, `commands`, `--sudo`, and `--force`               |
| [Go Library API](docs/go-library.md)                                      | Embedding `envkit.Config`, `envkit.Manager`, custom `Provider` implementations, and fake `Runner` testing |
