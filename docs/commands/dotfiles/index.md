# Dotfiles Management

Manage configuration files and dotfiles declared in `packages.yaml` via symlinks or copies. Dotfiles let you version-control your personal configs and deploy them consistently across machines.

## Overview

Dotfiles are managed similarly to packages but with key differences:

- **Symlinks or copies**: Link dotfiles to their sources for real-time sync, or copy them for point-in-time snapshots
- **Drift detection**: Automatically detect when targets differ from sources
- **Post-link commands**: Run validation or reload commands after linking (e.g., `nvim -c checkhealth`)
- **Dependency ordering**: Dotfiles can depend on packages (e.g., link neovim config only after installing neovim)

## Commands

| Command | Purpose |
|---------|---------|
| [`install`](install.md) | Link or copy dotfiles to their targets |
| [`uninstall`](uninstall.md) | Remove dotfile links and optionally restore backups |
| [`list`](list.md) | List all dotfiles with their status |
| [`profiles`](profiles.md) | Show profiles, their rules, and statistics |
| [`status`](status.md) | Show detailed link status and drift info |
| [`add`](add.md) | Interactive wizard to add a new dotfile |
| [`edit`](edit.md) | Edit a dotfile entry interactively |
| [`browse`](browse.md) | Full-screen TUI dashboard for dotfiles |
| [`doctor`](doctor.md) | Validate manifest and check for issues |

## Example YAML

```yaml
install_path: ~/.local/bin

packages:
  - name: neovim
    provider: brew
    version: latest

dotfiles:
  - name: nvim-config
    source: ~/.config/nvim              # Current location or repo path
    target: ~/.config/nvim              # Where to link/copy
    link: true                           # symlink (false = copy)
    provider: local                      # or git, github, curl
    description: Neovim configuration
    tags: [editor]
    dependencies:
      - name: neovim                    # Must install neovim first
    commands:
      - nvim -c "checkhealth"           # Post-link validation

  - name: zsh-config
    source: ./dotfiles/.zshrc
    target: ~/.zshrc
    link: true
    tags: [shell]

  - name: tmux-config
    url: https://github.com/user/tmux-dotfiles
    target: ~/.tmux.conf
    link: false
    provider: git
    version: main
    backup: true                        # Save original to .tmux.conf.bak
```

## Status Values

| Status | Meaning |
|--------|---------|
| `linked` | Target is a symlink pointing to source |
| `copied` | Target is a copy of source (content matches) |
| `unlinked` | Target does not exist |
| `missing` | Source does not exist |
| `drift` | Target exists but differs from source (mismatch or content change) |
| `error` | Error checking status (permission denied, etc.) |

## Workflow Examples

### Link all missing dotfiles
```bash
envkit dotfiles install
```

### Link a single dotfile with backup
```bash
envkit dotfiles install nvim-config --backup
```

### Check status of all dotfiles
```bash
envkit dotfiles status --verbose
```

### Detect drift (which dotfiles have changed)
```bash
envkit dotfiles status | grep drift
```

### Remove a dotfile link and restore backup
```bash
envkit dotfiles uninstall zsh-config --restore-backup
```

### Validate manifest
```bash
envkit dotfiles doctor
```

### Preview changes with dry-run
```bash
envkit --dry-run dotfiles install
```

## Field Reference

### Core Fields

- **name**: Required unique identifier (used on CLI)
- **target**: Required destination path (expanded to absolute)
- **source**: Path to the dotfile/repo (expanded to absolute)
- **link**: Boolean (default: true); true = symlink, false = copy

### Source Control

- **provider**: One of `local` (default), `git`, `github`, `curl`
- **url**: Remote repository or file URL (required for git/github/curl)
- **version**: Git ref for git/github providers (default: "main")

### Configuration

- **backup**: When true, save original to `<target>.bak` before linking
- **sudo**: When true, run post-link commands with sudo
- **commands**: List of shell commands to run after linking
- **dependencies**: List of package/dotfile names that must be linked first

### Metadata

- **description**: Human-readable summary
- **tags**: Categorize dotfiles for filtering (e.g., `[editor, shell]`)
