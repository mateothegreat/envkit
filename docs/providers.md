# Providers

> `envkit` includes eleven built-in providers, all registered via `providers.All()`. Each provider manages its own installation, upgrades, uninstallation, status checks, URL validation, and concurrency controls independently, allowing every provider to handle these responsibilities according to its own internal logic and operational requirements.

![Providers](assets/1798281866534.png)

- [Providers](#providers)
  - [Quick Examples](#quick-examples)
  - [Configuration \& Options Reference](#configuration--options-reference)
    - [Provider Capability Matrix](#provider-capability-matrix)
  - [Provider Usage](#provider-usage)
    - [`asdf` - Version-Managed Tools](#asdf---version-managed-tools)
    - [`brew` - Homebrew Formulae and Taps](#brew---homebrew-formulae-and-taps)
    - [`go` - Go CLI Tools](#go---go-cli-tools)
    - [`npm` and `pnpm` - Global Node CLIs](#npm-and-pnpm---global-node-clis)
    - [`curl` - Direct Binary Download vs. Installer Script](#curl---direct-binary-download-vs-installer-script)
    - [`github` - Prebuilt GitHub Release Binaries](#github---prebuilt-github-release-binaries)
    - [`git` - Temporary Build Checkout vs. Saved Repository](#git---temporary-build-checkout-vs-saved-repository)
    - [`helm` - Helm CLI Plugins](#helm---helm-cli-plugins)
    - [`macports` - macOS Ports via MacPorts](#macports---macos-ports-via-macports)
    - [`pip` - Python Packages via pip3](#pip---python-packages-via-pip3)
    - [`uvx` - Python Tools via uv tool](#uvx---python-tools-via-uv-tool)
    - [`docker` - Containers from a docker run Command](#docker---containers-from-a-docker-run-command)
  - [How It Works / Order of Operations](#how-it-works--order-of-operations)
  - [Edge Cases \& Gotchas](#edge-cases--gotchas)
  - [See Also](#see-also)

## Quick Examples

```yaml
packages:
  - name: ripgrep
    executable: rg
    provider: brew
    version: latest
  - name: fzf
    executable: fzf
    provider: github
    url: junegunn/fzf
    version: latest
    target: /usr/local/bin
  - name: goku
    executable: goku
    provider: curl
    url: https://raw.githubusercontent.com/jcaromiq/goku/v3.0.0/scripts/install.sh
    interpreter: sh
    target: /usr/local/bin
  - name: goto
    executable: goto
    provider: git
    url: https://github.com/iridakos/goto.git
    commands:
      - ./install
    sudo: true
```

## Configuration & Options Reference

### Provider Capability Matrix

| Provider   | Description                                   | Concurrency                                            | `url` Rule                                                     |
| ---------- | --------------------------------------------- | ------------------------------------------------------ | -------------------------------------------------------------- |
| `asdf`     | Multi-language version manager                | Parallel (`--workers`); `asdf set -u` mutex-serialized | Optional (custom plugin git repo)                              |
| `brew`     | macOS package manager                         | Serial (`1` worker)                                    | Forbidden (use `tap` / `docs`)                                 |
| `go`       | Go package manager (via `go install`)         | Parallel (`--workers`)                                 | Required; module path without `http(s)://`                     |
| `npm`      | Node.js package manager (global)              | Serial (`1` worker)                                    | Forbidden                                                      |
| `pnpm`     | Node.js package manager (pnpm variant)        | Serial (`1` worker)                                    | Forbidden                                                      |
| `curl`     | Direct binary download                        | Parallel (`--workers`)                                 | Required; must start with `http://` or `https://`              |
| `github`   | GitHub release binary downloads               | Parallel (`--workers`)                                 | Required (or `package`); `owner/repo` or GitHub URL            |
| `git`      | Git repository checkout                       | Parallel (`--workers`)                                 | Required; `https://`, `http://`, `ssh://`, `git://`, or `git@` |
| `helm`     | Kubernetes package manager (plugins)          | Parallel (`--workers`)                                 | Required (non-empty)                                           |
| `macports` | macOS alternative package manager             | Serial (`1` worker)                                    | Forbidden (use `package` / `docs`)                             |
| `pip`      | Python package manager                        | Serial (`1` worker)                                    | Optional (`git+`, `http://`, or `https://`)                    |
| `uvx`      | Python uv tool runner (isolated environments) | Parallel (`--workers`)                                 | Optional (`git+`, `http://`, or `https://`)                    |
| `docker`   | Containers from a `docker run` command        | Parallel (`--workers`)                                 | Derived from `-p` (`http://localhost:<port>`); do not set      |

## Provider Usage

### `asdf` - Version-Managed Tools

Running via the command line:

```bash
envkit packages add gobackup \
  --provider asdf \
  --bin gobackup \
  --url https://github.com/0ghny/asdf-gobackup.git \
  --version 3.1.1 \
  --docs https://gobackup.github.io/ \
  --description "Database and file backup CLI" \
  --tags backup,database,storage \
  --install
```

Configuration added to `packages.yaml` after install:

```yaml
- name: gobackup
  executable: gobackup
  provider: asdf
  url: https://github.com/0ghny/asdf-gobackup.git
  version: 3.1.1
  docs: https://gobackup.github.io/
  description: Database and file backup CLI
  tags:
    - backup
    - database
    - storage
```

- **Install**: Checks `asdf plugin list`, runs `asdf plugin add <label> [url]` if missing, resolves `latest` via `asdf latest <label>`, runs `asdf install <label> <ver>`, then acquires `asdfSetMu` and runs `asdf set -u <label> <ver>`.
- **Upgrade**: Runs `asdf plugin update <label>` followed by `Install`.
- **Uninstall**: Resolves version and runs `asdf uninstall <label> <ver>`.

### `brew` - Homebrew Formulae and Taps

Running via the command line:

```sh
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
  --install
```

Configuration added to packages.yaml after install:

```yaml
- name: kube-capacity
  executable: kube-capacity
  provider: brew
  tap: robscott/tap
  package: robscott/tap/kube-capacity
  version: latest
  docs: https://github.com/robscott/kube-capacity
  description: Kubernetes cluster resource capacity overview
  tags:
    - k8s
    - monitoring
    - resources
  dependencies:
    - name: kubectl
```

- **Install / Upgrade**: Runs `brew tap <tap>` when `tap` is set (`owner/repo`), then `brew install [--cask] <pkg>` or `brew upgrade [--cask] <pkg>`. On Homebrew 7+, if Homebrew refuses to load from an untrusted tap, automatically runs `brew trust --formula|--cask <tap>/<pkg>` for that specific entry and retries once.
- **Uninstall**: Runs `brew uninstall [--cask] <pkg>`.
- **Status**: Runs `brew list --versions` (or `brew list --cask --versions` when `cask: true`) at most once per `Manager` instance via `Manager.Memo` and compares against `path.Base(p.PkgName())`.

### `go` - Go CLI Tools

Running via the command line:

```sh
envkit packages add air \
  --provider go \
  --bin air \
  --url github.com/air-verse/air \
  --version latest \
  --docs https://github.com/air-verse/air \
  --description "Live reload for Go applications" \
  --tags go,watcher,reloader \
  --dependency golang \
  --install
```

Configuration added to packages.yaml after install:

```yaml
- name: air
  executable: air
  provider: go
  url: github.com/air-verse/air
  version: latest
  docs: https://github.com/air-verse/air
  description: Live reload for Go applications
  tags:
    - go
    - watcher
    - reloader
  dependencies:
    - name: golang
```

- **Install / Upgrade**: Runs `go install <url>@<version>`.
- **Uninstall**: Resolves `go env GOBIN` (falling back to `<first GOPATH>/bin`) and deletes `<goBinDir>/<BinName()>`.

### `npm` and `pnpm` - Global Node CLIs

Running via the command line:

```sh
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
```

Configuration added to packages.yaml after install:

```yaml
- name: "@opencode/cli"
  executable: opencode
  package: "@opencode/cli"
  provider: npm
  version: latest
  docs: https://opencode.ai
  description: AI coding agent CLI
  tags:
    - ai
    - agent
    - coding
  dependencies:
    - name: node

- name: markdown-cleaner-cli
  executable: mdclean
  package: markdown-cleaner-cli
  provider: pnpm
  version: latest
  docs: https://ioncakephper.github.io/markdown-cleaner-cli
  description: Clean and normalize Markdown files
  tags:
    - markdown
    - formatter
  dependencies:
    - name: node
```

- **npm**: `npm install -g <pkg>@<ver>` / `npm uninstall -g <pkg>`.
- **pnpm**: `pnpm add -g <pkg>@<ver>` / `pnpm remove -g <pkg>`.
- Both implement `SerialProvider` to avoid concurrent global cache/store corruption and check `PATH` directly for status.

### `curl` - Direct Binary Download vs. Installer Script

**Direct binary download** (no `interpreter`):

```sh
envkit packages add yt-dlp \
  --provider curl \
  --bin yt-dlp \
  --url https://github.com/yt-dlp/yt-dlp/releases/latest/download/yt-dlp_macos \
  --target ~/.local/bin \
  --docs https://github.com/yt-dlp/yt-dlp \
  --description "Media downloader CLI" \
  --tags media,video,audio \
  --install
```

```yaml
- name: yt-dlp
  executable: yt-dlp
  provider: curl
  url: https://github.com/yt-dlp/yt-dlp/releases/latest/download/yt-dlp_macos
  target: ~/.local/bin
  docs: https://github.com/yt-dlp/yt-dlp
  description: Media downloader CLI
  tags:
    - media
    - video
    - audio
```

Downloads `url` directly to `<binDir>/<BinName()>` and sets mode `0755` (or uses `sudo mkdir -p`, `sudo curl`, `sudo chmod 0755` when `sudo: true`).

**Installer script** (with `interpreter`):

```sh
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
```

```yaml
- name: goku
  executable: goku
  provider: curl
  url: https://raw.githubusercontent.com/jcaromiq/goku/v3.0.0/scripts/install.sh
  interpreter: sh
  target: /usr/local/bin
  sudo: true
  docs: https://goku.observabilityinsight.com
  description: Fast HTTP load testing tool
  tags:
    - benchmark
    - load-testing
    - http
```

- Downloads `url` to a unique temporary file (`envkit-*-<basename>`).
- Runs `<interpreter...> <script>` (splitting `interpreter` on whitespace so `bash -e` or `/usr/bin/env python3` work) inside an isolated temporary working directory. Prepends `sudo` when `sudo: true`.
- If the script creates `./<BinName()>` in that working directory, moves it to `<binDir>/<BinName()>` with mode `0755` (cross-filesystem safe).
- Deletes both the temporary script and working directory afterward.

### `github` - Prebuilt GitHub Release Binaries

```sh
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
```

```yaml
- name: diff-so-fancy
  executable: diff-so-fancy
  provider: github
  url: so-fancy/diff-so-fancy
  version: latest
  target: /usr/local/bin
  docs: https://github.com/so-fancy/diff-so-fancy
  description: Human-readable git diff pager
  tags:
    - git
    - diff
    - pager
  commands:
    - git config --global core.pager "diff-so-fancy | less --tabs=4 -RF"
    - git config --global interactive.diffFilter "diff-so-fancy --patch"
```

- Accepts `owner/repo`, `github.com/owner/repo`, `https://github.com/owner/repo`, or `.git`-suffixed URLs in `url` (or `package` when `url` is empty).
- Queries `/repos/<owner>/<repo>/releases?per_page=100` (sending `Authorization: Bearer <token>` if `GITHUB_TOKEN` or `GH_TOKEN` is set).
- **Release selection**: For `latest` or empty `version`, picks the most recently published non-draft stable release (falling back to the newest non-draft prerelease if no stable releases exist). Pinned versions match `tag_name` with or without a leading `v`.
- **Asset selection**: Filters out checksums, signatures, metadata, and OS packages (`.sha256`, `.sig`, `.deb`, `.rpm`, `.dmg`, `.pkg`, `.msi`, `.tar.xz`, `.tar.bz2`, `.zst`, etc.), matches `runtime.GOOS` and `runtime.GOARCH` aliases, and prefers `.tar.gz`/`.tgz` > `.zip` > raw executable.
- **Atomic write**: Extracts `<BinName()>` (or `<BinName()>.exe`, or the sole file in the archive), writes to a temp file in `<binDir>`, `chmod 0755`, and atomically renames into place.
- **Release summary output**: Prints the resolved release tag/title, publish date, release URL, selected asset name/size, and destination path via `Manager.Infof` during install and `--dry-run`.

### `git` - Temporary Build Checkout vs. Saved Repository

**Temporary checkout (**`save: false`**, default)**:

```sh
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
```

```yaml
- name: goto
  executable: goto
  provider: git
  url: https://github.com/iridakos/goto.git
  version: latest
  target: /usr/local/bin
  sudo: true
  docs: https://iridakos.com/programming/2019/04/10/shell-navigation-with-autocomplete
  description: Shell directory bookmark navigation
  tags:
    - shell
    - navigation
  commands:
    - ./install
```

Clones into `os.MkdirTemp("", "envkit-git-*")/<label>`, executes every entry in `commands` with working directory set to the cloned repository, and removes the temporary directory when done. `Upgrade` re-runs the temporary install.

**Saved repository (**`save: true`**)**:

```sh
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
```

```yaml
- name: fzf-tab
  executable: fzf-tab
  provider: git
  url: https://github.com/Aloxaf/fzf-tab
  version: latest
  target: ~/.fzf-tab
  save: true
  docs: https://github.com/Aloxaf/fzf-tab
  description: Replace zsh tab completion menu with fzf
  tags:
    - shell
    - zsh
    - completion
    - fuzzy
  dependencies:
    - name: fzf
```

Clones into `target` (or `<install_path>/<label>`), executes any `commands` inside that directory, and retains the repository on disk. `Upgrade` runs `git -C <dest> pull --ff-only` for `latest`, or `git -C <dest> fetch --tags` + `git -C <dest> checkout <version>` for pinned tags/branches. Forced reinstalls on an existing `<dest>/.git` delegate to `Upgrade`.

### `helm` - Helm CLI Plugins

```sh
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
```

```yaml
- name: diff
  executable: helm-diff
  provider: helm
  url: https://github.com/databus23/helm-diff
  version: 3.9.14
  docs: https://github.com/databus23/helm-diff
  description: Preview Helm upgrade changes as a diff
  tags:
    - k8s
    - helm
    - diff
  dependencies:
    - name: helm
```

- **Install**: `helm plugin install <url>` (plus `--version <v>` when pinned).
- **Upgrade**: `helm plugin update <label>`.
- **Uninstall**: `helm plugin uninstall <label>`.
- **Status**: Matches first column of `helm plugin list` against `p.Label()`.

### `macports` - macOS Ports via MacPorts

```sh
envkit packages add ffmpeg \
  --provider macports \
  --package "ffmpeg +gpl2 +nonfree" \
  --docs https://ports.macports.org/port/ffmpeg/ \
  --install
```

```yaml
- name: ffmpeg
  executable: ffmpeg
  provider: macports
  version: latest
  package: "ffmpeg +gpl2 +nonfree"
  docs: https://ports.macports.org/port/ffmpeg/
```

- **Install / Upgrade**: Runs `sudo port install <pkg...>` or `sudo port upgrade <pkg...>` (whitespace-separated `+variant` flags in `package` are passed as arguments).
- **Uninstall**: Runs `sudo port uninstall <base-port>` (stripping any `+variant` flags).
- **Status**: Runs `port installed` once per `Manager` via `Manager.Memo` and matches active port lines (`<name> @<version> (active)`).

### `pip` - Python Packages via pip3

```sh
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
```

```yaml
- name: httpie
  executable: http
  package: httpie
  provider: pip
  version: latest
  docs: https://httpie.io/docs/cli
  description: Human-friendly HTTP CLI client
  tags:
    - http
    - api
    - testing
  dependencies:
    - name: python
```

- **Install**: Runs `pip3 install <spec>` (retries with `--break-system-packages` automatically if PEP 668 `externally-managed-environment` is returned).
- **Upgrade**: Runs `pip3 install --upgrade <spec>`.
- **Uninstall**: Runs `pip3 uninstall -y <base-pkg>` (stripping any `[extras]` or version specifiers).
- **Status**: Runs `pip3 list --format=freeze` once per `Manager` via `Manager.Memo` and compares PEP 503-normalized distribution names.
- Implements `SerialProvider` to avoid concurrent `site-packages` writes.

### `uvx` - Python Tools via uv tool

Pass only the Python package spec (with optional `[extras]`) to `--package`, not `uvx --from ...`. `UvxProvider` invokes `uv tool install <spec>` directly:

```sh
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

envkit packages add mypy \
  --provider uvx \
  --bin mypy \
  --package 'mypy[faster-cache,reports]' \
  --version 1.13.0 \
  --docs https://mypy-lang.org \
  --description "Static type checker for Python" \
  --tags python,linter,typing \
  --dependency uv \
  --install
```

```yaml
- name: httptap
  executable: httptap
  package: "httptap[completion]"
  provider: uvx
  version: latest
  docs: https://docs.httptap.dev
  description: HTTP request timing and waterfall inspector
  tags:
    - http
    - testing
    - network
  dependencies:
    - name: uv

- name: mypy
  executable: mypy
  package: "mypy[faster-cache,reports]"
  provider: uvx
  version: "1.13.0"
  docs: https://mypy-lang.org
  description: Static type checker for Python
  tags:
    - python
    - linter
    - typing
  dependencies:
    - name: uv
```

- **Install**: Runs `uv tool install <spec>` (where `<spec>` uses `package` + `==<version>` or PEP 440 range like `>=0.3,<0.4`, or `<url>[@<version>]` when `url` is set).
- **Upgrade**: Runs `uv tool upgrade <base-pkg>` when `version` is `latest` and `url` is empty; otherwise re-installs via `uv tool install --force <spec>`.
- **Uninstall**: Runs `uv tool uninstall <base-pkg>` (stripping any `[extras]` or version specifiers).
- **Status**: Runs `uv tool list` at most once per `Manager` via `Manager.Memo` and compares PEP 503-normalized package names.
- `packages add --provider uvx`: Always persists `package:` in `packages.yaml` (defaulting to `<name>` when `--package` is omitted).

### `docker` - Containers from a docker run Command

Pass the full `docker run` line to `--package`. envkit runs it with `sh -c`, so `$HOME` and other variables expand. Line continuations (`\`) are allowed:

```sh
envkit packages add taskwarrior-webui \
  --provider docker \
  --package 'docker run -d -p 8080:80 --name taskwarrior-webui \
    -v $HOME/.taskrc:/.taskrc -v $HOME/.task:/.task \
    dcsunset/taskwarrior-webui:3' \
  --description "Web UI for Taskwarrior" \
  --install
```

```yaml
- name: taskwarrior-webui
  provider: docker
  package: "docker run -d -p 8080:80 --name taskwarrior-webui -v $HOME/.taskrc:/.taskrc -v $HOME/.task:/.task dcsunset/taskwarrior-webui:3"
  url: http://localhost:8080
```

- **Required**: `--name <container>`. Without it, validation fails because uninstall needs the container name.
- **URL**: The first `-p host:container` mapping sets `url: http://localhost:<host>`, written at add time. Ports without a host part (`-p 80`) leave `url` empty.
- **Install**: Runs the command with `sh -c`. Fails if a container with that name already exists.
- **Upgrade**: Runs `docker rm -f <name>`, then the command again.
- **Uninstall**: Runs `docker rm -f <name>`, which deletes the container and any data kept only inside it.
- **Status**: Runs `docker container inspect` on the container name. If Docker is not running, the package shows as not installed.

## How It Works / Order of Operations

Destination directory resolution (`binDir`) used by `curl`, `github`, and saved `git` packages:

1. `p.Target` when non-empty.
2. `Manager.InstallPath` (from top-level `install_path` in `packages.yaml`) when non-empty.
3. `~/.local/bin` fallback.
4. Leading `~` or `~/` is expanded via `os.UserHomeDir()`.

## Edge Cases & Gotchas

- **Missing binary on uninstall (**`curl`**,** `github`**,** `go`**, unsaved** `git`**)**: `removeBinary` returns an error instead of succeeding silently if `<dir>/<bin>` does not exist. When a binary with the same name exists elsewhere on `PATH`, the error reports that path so you can spot tools installed by a different provider.
- **Git uninstall safety guard**: Saved `git` packages refuse to delete `dest` unless `<dest>/.git` exists, preventing accidental deletion of directories like `/usr/local/bin`. Unsaved `git` packages without `target` cannot be uninstalled automatically and return a descriptive error.
- **GitHub API rate limits**: Unauthenticated requests to `api.github.com` are limited to 60/hour. Export `GITHUB_TOKEN` or `GH_TOKEN` when installing many `github` packages.
- **Unsupported GitHub archive formats**: `GitHubProvider` only extracts `.tar.gz`, `.tgz`, `.zip`, and raw binaries. Releases shipping exclusively `.tar.xz`, `.tar.bz2`, or `.zst` will fail asset selection.
- **Dry-run with** `asdf` **and** `github`: In `--dry-run` mode, `asdf latest` falls back to `<latest>` if the plugin is not installed yet; `github` still calls the GitHub Releases API (read-only) so the dry-run log shows the exact release tag and asset URL that would be downloaded.

## See Also

- [`envkit packages providers list`](commands/packages/providers/list.md) — Print this provider table from the CLI
- [`envkit packages add`](commands/packages/add.md) — Add packages with provider-specific options
- [`envkit packages import`](commands/packages/import.md) — Discover and import installed tools from providers
