# Dotfiles Configuration Guide

Manage personal configuration files (dotfiles) with envkit by declaring them in `packages.yaml` under the `dotfiles` section.

## Quick Start

Add dotfiles to your `packages.yaml`:

```yaml
dotfiles:
  - name: nvim-config
    source: ~/.config/nvim
    target: ~/.config/nvim
    link: true
    description: Neovim configuration
    tags: [editor]
    commands:
      - nvim -c "checkhealth"

  - name: zsh-config
    source: ./dotfiles/.zshrc
    target: ~/.zshrc
    link: true
    tags: [shell]
```

Then link your dotfiles:

```bash
envkit dotfiles install              # Link all missing
envkit dotfiles install nvim-config  # Link one
envkit dotfiles status            # Check status
```

## Full Schema

### Core Fields

```yaml
dotfiles:
  - name: example-config
    source: ~/path/to/source # Required: current location or repo
    target: ~/.config/example # Required: destination path
    link: true # Boolean (default: true)
```

**name** (required)

- Unique identifier used on the CLI
- Example: `nvim-config`, `zsh-dotfiles`

**target** (required)

- Destination path where the dotfile will be linked/copied
- Supports `~` for home directory
- Example: `~/.config/nvim`, `~/.zshrc`, `~/.vim`

**source** (optional if `url` is set)

- Current location of the dotfile (filesystem path or repository name)
- Supports `~` for home directory
- When `url` is set and `source` is omitted, defaults to `target`
- Example: `~/.config/nvim`, `./dotfiles/.zshrc`

**link** (optional, default: true)

- When `true`: Create symlink (auto-sync when source changes)
- When `false`: Copy file (snapshot; local changes persist)
- Example: `link: true`

### Source Control

```yaml
dotfiles:
  - name: tmux-config
    provider: git # or local, github, curl
    url: https://github.com/user/tmux-dotfiles
    version: main # git ref (branch/tag)
    target: ~/.tmux.conf
```

**provider** (optional, inferred from source)

- `local` (default): Filesystem path
- `git`: Clone from git repository
- `github`: Shorthand for GitHub repositories (auto-constructs git URL)
- `curl`: Download from HTTP URL

**url** (required for git/github/curl, optional for local)

- For `git`/`github`: Repository URL or `owner/repo`
- For `curl`: HTTP(S) file URL
- For `local`: Optional alternate path

**version** (optional, default depends on provider)

- For `git`/`github`: Git ref (branch name, tag, commit hash)
- Default: `main` for git/github
- Example: `v1.0.0`, `feature/new-config`, `HEAD~1`

### Linking & Backup

```yaml
dotfiles:
  - name: config
    target: ~/.config/example
    backup: true # Save original to ~/.config/example.bak
    link: true
```

**backup** (optional, default: false)

- When `true`: Automatically save existing target to `<target>.bak` before linking
- Useful for preserving user edits before overwriting
- Can also be specified via `envkit dotfiles install --backup` flag

**sudo** (optional, default: false)

- When `true`: Execute post-link commands with `sudo sh -c`
- Example: `sudo: true` for system-wide configs

### Post-Link Actions

```yaml
dotfiles:
  - name: nvim-config
    target: ~/.config/nvim
    commands:
      - nvim -c "checkhealth"
      - echo 'Neovim configured'
    dependencies:
      - name: neovim # Must install neovim first
```

**commands** (optional)

- List of shell commands to run after linking
- Each command runs via `sh -c` (or `sudo sh -c` if `sudo: true`)
- Useful for validation, reloading, or setup
- Example: `nvim -c "checkhealth"`, `source ~/.zshrc`

**dependencies** (optional)

- List of package/dotfile names that must be linked first
- References `[Package.Label]` from `plugins` section
- Example: Link neovim config only after `neovim` package is installed

### Metadata

```yaml
dotfiles:
  - name: config
    description: My configuration
    tags: [editor, shell]
```

**description** (optional)

- Human-readable summary (shown in `list`, `status`, `browse`)
- Example: `Neovim configuration`, `Shell aliases`

**tags** (optional)

- User-defined labels for filtering and organization
- Example: `[editor, shell, git, k8s]`
- Use in commands: `envkit dotfiles list --tags editor`

## Common Patterns

### Local File

Manage an existing file in your home directory:

```yaml
dotfiles:
  - name: bashrc
    source: ~/.bashrc
    target: ~/.bashrc
    link: true
    tags: [shell]
```

### Local Directory in Repo

Track a configuration directory in your version control:

```yaml
dotfiles:
  - name: vim-config
    source: ./dotfiles/vim
    target: ~/.vim
    link: true
    tags: [editor]
    commands:
      - vim -c "PlugInstall | qa"
```

### Remote Git Repository

Clone and link a dotfiles repository:

```yaml
dotfiles:
  - name: tmux-config
    url: https://github.com/user/tmux-dotfiles
    target: ~/.tmux.conf
    provider: git
    version: main
    link: false
    backup: true
    commands:
      - tmux source-file ~/.tmux.conf
```

### GitHub Shorthand

Use `github` provider for cleaner GitHub URLs:

```yaml
dotfiles:
  - name: neovim-config
    url: user/nvim-config # Becomes https://github.com/user/nvim-config
    provider: github
    target: ~/.config/nvim
    version: main
```

### File from HTTP URL

Copy a file from a remote URL:

```yaml
dotfiles:
  - name: colorscheme
    url: https://raw.githubusercontent.com/user/colors/main/dracula.vim
    provider: curl
    target: ~/.vim/colors/dracula.vim
    link: false
```

### Conditional Post-Link Commands

Run validation after linking:

```yaml
dotfiles:
  - name: neovim-config
    source: ~/.config/nvim
    target: ~/.config/nvim
    link: true
    commands:
      - nvim -c "checkhealth" -c "qa"
      - echo "✓ Neovim configured"
    dependencies:
      - name: neovim
```

### Copy with Backup

Preserve original file when replacing:

```yaml
dotfiles:
  - name: bashrc
    source: ~/.bashrc
    target: ~/.bashrc
    link: false
    backup: true
    commands:
      - source ~/.bashrc
```

### Grouped by Tag

Organize dotfiles with tags for selective linking:

```yaml
dotfiles:
  - name: nvim-config
    tags: [editor]
    # ...

  - name: vim-config
    tags: [editor]
    # ...

  - name: bashrc
    tags: [shell]
    # ...

  - name: zshrc
    tags: [shell]
    # ...
```

Then link by category:

```bash
envkit dotfiles install --tags editor   # Link all editors
envkit dotfiles install --tags shell    # Link all shells
```

### Profiles for Environment-Specific Rules

Group related files by environment or profile. Each profile can have its own rules with different sources and targets:

```yaml
dotfiles:
  - name: my-dotfiles
    provider: git
    url: https://github.com/user/dotfiles.git
    version: main
    target: ~/.dotfiles
    profiles:
      dev:
        rules:
          - source: scripts/dev/setup.sh
            target: ~/bin/setup.sh
            commands:
              - chmod +x ~/bin/setup.sh
              - echo "Dev environment ready"
      prod:
        rules:
          - source: scripts/prod/deploy.sh
            target: ~/bin/deploy.sh
            backup: true
            commands:
              - chmod +x ~/bin/deploy.sh
```

**Profile fields**:

- `profiles` — Map of environment names to profile objects
- `rules` — Array of file/directory rules for the profile
  - `source` (required) — Path within the repository
  - `target` (required) — Destination path (supports `~`)
  - `type` (optional) — `copy` or `link`. Overrides `link` when set.
  - `link` (optional, default: false) — Symlink (`true`) vs copy (`false`). Used when `type` is empty.
  - `mode` (optional) — chmod permission for copy targets, in octal: `0755`, `"0755"`, or `755`. Must be between `0000` and `0777`. Ignored for links.
  - `backup` (optional, default: false) — Preserve original to .bak
  - `commands` (optional) — Post-link shell commands

Example:

```yaml
rules:
  - source: scripts/test.sh
    target: ~/bin/test.sh
    type: copy          # real file
    mode: 0755          # chmod after copy
  - source: config/hello
    target: ~/.config/hello
    type: link          # symbolic link to the repo file
```

Notes:

- `mode` is applied on every install of a copy rule. If the target already exists, its content is left alone (unless `backup: true` replaces it), but its permissions are set to `mode`.
- `mode` is never applied to a symlink target, because that would change the permissions of the repository file it points to.
- For a directory copy, `mode` applies to the top-level directory only.
- `envkit dotfiles profiles` shows each rule's `TYPE` and `MODE` and warns when `mode` is set on a link rule.

Profiles are useful for:

- **Multi-environment configs** — Different setups for dev/staging/prod
- **Role-based dotfiles** — Different files for different job roles
- **Selective linking** — Link only the rules you need for your environment

## Status & Drift Detection

After linking, check status:

```bash
$ envkit dotfiles status
NAME         STATUS   TARGET
nvim-config  linked   ~/.config/nvim
zsh-config   copied   ~/.zshrc
tmux-config  unlinked ~/.tmux.conf
```

**Status values**:

- `linked`: Target is symlink pointing to source (healthy)
- `copied`: Target is copy matching source (healthy)
- `unlinked`: Target doesn't exist
- `missing`: Source doesn't exist
- `drift`: Target exists but differs from source

Drift means the target was modified locally or source changed. Resolve by:

```bash
# Review changes
envkit dotfiles status nvim-config --verbose

# Re-link to overwrite
envkit dotfiles install nvim-config --force

# Or restore from backup
envkit dotfiles uninstall nvim-config --restore-backup
envkit dotfiles install nvim-config
```

## Linking Workflow

### First-time setup

```bash
# Check what will be linked
envkit dotfiles status

# Preview linking
envkit --dry-run dotfiles install

# Link with backup to preserve originals
envkit dotfiles install --backup

# Verify
envkit dotfiles doctor
```

### Update from remote

```bash
# Fetch latest changes
git pull

# Re-link dotfiles
envkit dotfiles install --force

# Check for drift
envkit dotfiles status | grep drift
```

### Add new dotfile

```bash
# Interactive wizard
envkit dotfiles add

# Or define in YAML and link
envkit dotfiles install myconfig
```

## Examples

### Complete dotfiles setup

```yaml
install_path: ~/.local/bin

plugins:
  - name: neovim
    provider: brew
    version: latest

  - name: tmux
    provider: brew
    version: latest

  - name: zsh
    provider: brew
    version: latest

dotfiles:
  - name: neovim-config
    source: ~/.config/nvim
    target: ~/.config/nvim
    link: true
    tags: [editor]
    dependencies:
      - name: neovim
    commands:
      - nvim -c "checkhealth" -c "qa"

  - name: tmux-config
    url: https://github.com/user/tmux-dotfiles
    target: ~/.tmux.conf
    provider: git
    version: main
    link: true
    tags: [terminal]
    dependencies:
      - name: tmux
    backup: true
    commands:
      - tmux source ~/.tmux.conf

  - name: zsh-config
    source: ./dotfiles/zsh
    target: ~/.zshrc
    link: true
    tags: [shell]
    backup: true
    commands:
      - source ~/.zshrc

  - name: gitconfig
    source: ~/.gitconfig
    target: ~/.gitconfig
    link: true
    tags: [git]
```

Then:

```bash
# Install packages
envkit packages install

# Link all dotfiles
envkit dotfiles install

# Verify everything
envkit dotfiles doctor
```

## See Also

- [`envkit dotfiles install`](commands/dotfiles/install.md) — Link dotfiles
- [`envkit dotfiles status`](commands/dotfiles/status.md) — Check status
- [`envkit dotfiles doctor`](commands/dotfiles/doctor.md) — Validate manifest
- [Configuration Guide](configuration.md) — Full packages.yaml reference
