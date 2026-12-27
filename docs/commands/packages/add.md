# `envkit packages add`

Validate and add a package entry to `packages.yaml` (or launch the interactive Bubbletea wizard when invoked with no arguments and no flags).

[← Back to `envkit packages` Reference](index.md)

![envkit packages add](./../../assets/packages-add.gif)

## Usage

```sh
envkit packages add [name] [flags]
```

```bash
envkit packages add --help
Add a package to the file (interactive wizard when called with no args/flags)

Usage:
  envkit packages add [name] [flags]

Aliases:
  add, a

Flags:
      --bin string            executable name (default: name)
      --cask                  install Homebrew package as a cask (--cask)
      --command stringArray   post-install shell command(s) to run after install and save to the packages file
      --dependency strings    package dependency name(s) that must be installed first
      --description string    package description
      --docs string           documentation url
      --force                 overwrite existing entry, install even if already installed, and run commands
  -h, --help                  help for add
      --install               install the package before adding it
      --interpreter string    interpreter to run downloaded curl script (e.g. sh, bash, python3)
      --package string        provider package identifier (default: name)
      --provider string       provider: asdf, brew, go, npm, pnpm, curl, github, git, helm, macports, pip, uvx, docker (required when non-interactive)
      --save                  keep cloned git repository on disk instead of using a temporary directory
      --sudo                  run post-install commands (and curl installer scripts) with sudo
      --tags strings          comma-separated tag(s) to associate with the package (e.g. --tags a,b,c)
      --tap string            brew tap
      --target string         install directory override for curl/github binaries
      --url string            repo, module, or plugin url
      --version string        version to pin, or latest (default "latest")

Global Flags:
  -c, --config string   base config directory (or packages file); overrides ENVKIT_PATH and default search (.envkit, ~/.envkit, ~/.config/envkit)
  -n, --dry-run         print commands without executing them
  -w, --workers int     concurrent workers for status and parallel installs (default 10)
```

## Flags

| Flag            | Type       | Default                   | Description                                                                                                                                                                                                     |
| --------------- | ---------- | ------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `--provider`    | `string`   | _(required)_              | Provider name: `asdf`, `brew`, `curl`, `github`, `git`, `go`, `helm`, `macports`, `npm`, `pnpm`, `pip`, `uvx`, `docker`                                                                                         |
| `--version`     | `string`   | `latest`                  | Version/tag pin or `latest`                                                                                                                                                                                     |
| `--bin`         | `string`   | `<name>`                  | Executable filename written to YAML `executable:` for `PATH` checks and binary placement                                                                                                                        |
| `--url`         | `string`   | `""`                      | Provider-specific source URL, Go module path, or GitHub `owner/repo`                                                                                                                                            |
| `--package`     | `string`   | `""` (`<name>` for `uvx`) | Provider package identifier override (e.g. `robscott/tap/kube-capacity` or `httpie`); always written to YAML for `provider: uvx`. For `provider: docker`, the full `docker run` command (must include `--name`) |
| `--tap`         | `string`   | `""`                      | Homebrew tap name in `owner/repo` format (e.g. `robscott/tap`)                                                                                                                                                  |
| `--cask`        | `bool`     | `false`                   | Install Homebrew package as a cask (`--cask`, `brew` provider only)                                                                                                                                             |
| `--target`      | `string`   | `""`                      | Install directory override for `curl`/`github` binaries or `git` checkouts                                                                                                                                      |
| `--interpreter` | `string`   | `""`                      | Interpreter for `curl` installer scripts (e.g. `sh`, `bash -e`, `python3`)                                                                                                                                      |
| `--save`        | `bool`     | `false`                   | Keep `git` repository checkout on disk instead of using a temporary directory                                                                                                                                   |
| `--sudo`        | `bool`     | `false`                   | Execute post-install commands (and `curl` scripts/downloads) via `sudo`                                                                                                                                         |
| `--docs`        | `string`   | `""`                      | Informational documentation URL (never executed)                                                                                                                                                                |
| `--description` | `string`   | `""`                      | Human-readable summary                                                                                                                                                                                          |
| `--tags`        | `[]string` | `nil`                     | Comma-separated (or repeatable) tags to associate with the package (e.g. `--tags a,b,c`)                                                                                                                        |
| `--dependency`  | `[]string` | `nil`                     | Repeatable (or comma-separated) package labels that must install first                                                                                                                                          |
| `--command`     | `[]string` | `nil`                     | Repeatable post-install shell command (preserves commas and quotes)                                                                                                                                             |
| `--install`     | `bool`     | `false`                   | Install the package (and missing dependencies) before writing it to the manifest                                                                                                                                |
| `--force`       | `bool`     | `false`                   | Overwrite an existing manifest entry, reinstall even if already installed, and run commands                                                                                                                     |

[Global flags](./../../globals.md) (`--config`, `--dry-run`, `--workers`) also apply.

## Interactive Mode

Running `envkit packages add` with no positional arguments and no local flags launches the interactive Bubbletea wizard. It selects a provider first, then prompts for provider-specific fields including tags. For `github` and `brew`, the wizard asynchronously fetches description, docs URL, and Formula vs. Cask detection from the GitHub API and `brew info --json=v2`. Passing `--dry-run` skips writing to `packages.yaml`.

## Examples

### Interactive Wizard

```sh
envkit packages add
```

### Adding Packages Across Providers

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

### Overwriting and Reinstalling With `--force`

```sh
envkit packages add goku \
  --provider curl \
  --url https://raw.githubusercontent.com/jcaromiq/goku/v3.0.0/scripts/install.sh \
  --interpreter sh \
  --target /usr/local/bin \
  --force
```

With `--force`, `packages add` overwrites any existing entry in `packages.yaml`, runs installation even if the binary is already on `PATH`, executes all configured `--command` entries, and prints `updated <name> (<provider>, <version>) in <file>`.

## Notes

- **Duplicate entry hint**: Without `--force`, adding an existing package returns `package "<name>" already exists in <file>` followed by `Install it now with envkit packages install <name>`.
- **Pre-write validation**: `packages add` writes via `AddPackage` (or `UpsertPackage` with `--force`) only after validation and any requested `--install` succeed. On failure, `packages.yaml` is untouched and stderr prints `<name> was not added to <file>`.
- **AST-preserving edits**: Existing comments, formatting, and top-level keys in `packages.yaml` are preserved, and `packages` stays sorted alphabetically by name.
