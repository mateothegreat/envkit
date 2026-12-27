# envkit — One Manifest for Every Dev Tool 🛠️

Declare, install, upgrade, and inspect your developer tools and dependencies across thirteen different package managers seamlessly from a single centralized `packages.yaml` configuration file. Streamline your entire development environment setup and management process with unified control, eliminating the need to work with multiple separate configuration files or commands across different package management systems.

![](docs/assets/browse.png)

> [!NOTE]
> Full documentation lives in [docs/](docs/readme.md) — jump straight to the [CLI Reference](docs/cli-reference.md) or [Configuration Guide](docs/configuration.md).

## Table of Contents

- [Documentation Index](docs/readme.md)
- [CLI Reference](docs/cli-reference.md)
- [Global CLI Flags](docs/globals.md)
- [Configuration (](docs/configuration.md)`packages.yaml`[)](docs/configuration.md)
- [Providers](docs/providers.md)
- [Dependencies & Post-Install Commands](docs/dependencies-and-commands.md)
- [Go Library API](docs/go-library.md)

## Features

- One `packages.yaml` manifest for thirteen providers: `asdf`, `brew`, `go`, `npm`, `pnpm`, `curl`, `github`, `git`, `helm`, `macports`, `pip`, `uvx`, and `docker` 📦.
- Interactive TUI dashboard (`envkit packages browse`) with fuzzy search, live status, and single-key install, upgrade, edit, uninstall, and docs actions 🖥️.
- Bulk `install` and `upgrade` with parallel execution and live Bubbletea progress bars on TTYs ⚡.
- Before-and-after version reporting on `upgrade`, skipping tools already at the latest version.
- Import locally installed `brew`, `uvx`, `asdf`, `npm`, `pnpm`, `helm`, `macports`, and `go` tools straight into `packages.yaml` with `envkit packages import` 📥.
- Interactive `add` wizard that looks up descriptions, docs links, and Homebrew Formula/Cask types for you ✨.
- Cross-provider `dependencies` and post-install shell `commands` (with `--sudo` when a setup script needs root).
- Safe `--dry-run` (`-n`) mode so you can preview every command before changing anything 🧪.
- Built-in `doctor` checks to validate your manifest, verify provider CLIs, spot missing binaries, and flag untrusted brew taps 🩺.
- Dynamic shell completions (`zsh`, `bash`, `fish`, `powershell`) for package names, `--tags`, and `--provider`.

## Installation

You need Go `1.27.5` or newer (as declared in [go.mod](go.mod)) plus whichever package managers your manifest uses (`brew`, `asdf`, `go`, `npm`, `pnpm`, `curl`, `git`, `helm`, `macports`, `pip`, `uvx`).
Install the latest tagged release into `$(go env GOPATH)/bin/envkit`:

```bash
go install github.com/mateothegreat/envkit/cmd/envkit@latest
```

Or build from source:

```bash
git clone https://github.com/mateothegreat/envkit
cd envkit
make install-cli # Installs to $GOPATH/bin/envkit
# or
go run ./cmd/envkit packages list
```

Now you can simply:

```bash
envkit packages list
```

`envkit` locates your `packages.yaml`, checks `PATH` and each provider, and prints a colorized status table of everything you have declared.

> [!NOTE]
> `envkit` looks for your manifest via `--config`, `ENVKIT_PATH`, upward `.envkit/packages.yaml` discovery from your current directory, `~/.envkit/packages.yaml`, `~/.config/envkit/packages.yaml`, or `./packages.yaml`.

## 60-Second Quickstart

Create a `packages.yaml` manifest:

## ```yaml

install_path: ~/.local/bin
packages: - name: fzf executable: fzf provider: github url: junegunn/fzf version: latest target: /usr/local/bin - name: git-lfs executable: git-lfs provider: brew version: latest commands: - git lfs install - name: ripgrep executable: rg provider: brew version: latest

````
Inspect what is installed, preview with `--dry-run`, then install or manage your tools:
```bash
# Check status in a colorized table (or -o json / -o yaml), optionally filtered
envkit packages list
envkit packages list --tags cli,git --missing
envkit packages list --provider brew
# Open the interactive TUI dashboard
envkit packages
envkit packages browse
# Search packages, check PATH, and detect installed versions (--verbose for all fields)
envkit packages search ripgrep
envkit packages search ripgrep --verbose
# Preview commands without making changes
envkit --dry-run packages install
# Launch the interactive wizard to add a package (auto-fetches description, docs, and brew Formula/Cask)
envkit packages add
# Install every package in the manifest (same as --all)
envkit packages install
envkit packages install --all
# Filter batch installs and upgrades by tags, provider, or missing status
envkit packages install --tags k8s
envkit packages install --missing --provider brew
envkit packages upgrade
envkit packages upgrade --provider brew
# Interactively edit an existing package without hand-editing YAML
envkit packages edit ripgrep
# Validate manifest, check provider CLIs, missing binaries, and untrusted brew taps
envkit packages doctor
# Discover locally installed tools not yet in packages.yaml and import them
envkit packages import # scan brew, uvx, and asdf together
envkit packages import --provider brew # scan one provider
# Enable dynamic shell completions (zsh, bash, fish, powershell)
eval "$(envkit completion zsh)"
# Add and install a new tool with post-install git configuration
envkit packages add diff-so-fancy \ --provider github \ --url so-fancy/diff-so-fancy \ --command 'git config --global core.pager "diff-so-fancy | less --tabs=4 -RF"' \ --install
````

> [!NOTE]
> `envkit packages upgrade` has no `--all` flag — running it with no package names upgrades every package in your manifest. Same goes for `envkit packages install` with no arguments: it installs everything non-interactively.

## How it works

When you run a command, `envkit` loads and validates your manifest, topologically sorts any cross-provider dependencies, and fans out work by provider—running shared-lock package managers (`brew`, `macports`, `npm`, `pnpm`, `pip`) serially while running all others concurrently up to `--workers` (default `10`).

```text
packages.yaml │ ▼ Load + Validate (provider URL rules, dependency refs, cycle check)
Select / SelectWithDeps ──► topoSort │ ▼ Group by provider (run groups concurrently)
┌──────────────┬───────────────┬───────────────────────────────┐
│ brew / npm / │ asdf / go / │ curl / github / git / helm │
│ pnpm (1 wrk) │ (N workers) │ (N workers) │
└──────┬───────┴───────┬───────┴───────────────┬───────────────┘ ▼ ▼ ▼ waitDeps ──► isInstalled? ──► Provider.Install ──► post-install commands │ ▼ Per-provider progress lines + summary + collected error block
```

Under the hood, a few design choices keep runs fast and your manifest clean:

- **AST-preserving edits**: Mutating commands (`add`, `remove`, `edit`, `import`, or `install` with `--dependency`/`--command`/`--sudo`/`--tags`) modify the `yaml.v3` AST directly, keeping your comments, formatting, and top-level keys intact while sorting `packages` by name.
- **PATH-first status detection**: Before shelling out to slower package managers, `envkit` checks `PATH` via `exec.LookPath` and memoizes read-only queries like `brew list --versions` once per run.
- **Transitive dependencies & post-install commands**: Dependencies install first across providers via per-package completion gates, followed by sequential `sh -c` commands (or `sudo sh -c` when `sudo: true`).
- **Safe dry-run & pre-write validation**: `--dry-run` (`-n`) logs mutating commands without running them or saving flag updates, and `packages add --install` validates and installs before writing to `packages.yaml`.

## Development & Releases

**Version management:** Versions are hardcoded in [`cmd/envkit/version.go`](cmd/envkit/version.go) and automatically updated at build time. The makefile automates the full release workflow:

```bash
make release # Bumps version (via svu minor), commits, tags, pushes, and builds
```

This command:

1. Calculates next semantic version via [`svu`](https://github.com/caarlos0/svu) (e.g., `0.14.0` → `0.15.0`)
2. Updates `cmd/envkit/version.go` with the new version
3. Commits and tags the change on the main branch
4. Pushes commits and tags to GitHub
5. Builds and installs the CLI to `$GOPATH/bin/envkit`
   **Installing a specific release:** Users install tagged releases explicitly:

```bash
go install github.com/mateothegreat/envkit/cmd/envkit@v0.15.0
```

**Testing locally:** `make install-cli` builds from the current `cmd/envkit/version.go`:

```bash
make install-cli
```
