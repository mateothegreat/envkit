# envkit dotfiles add

Add a new dotfile to packages.yaml with an interactive wizard.

## Usage

```bash
envkit dotfiles add                        # Interactive wizard
envkit dotfiles add nvim-config            # Wizard prefilled with name
envkit dotfiles add nvim-config --install  # Add and link immediately
```

## Flags

| Flag | Short | Purpose |
|------|-------|---------|
| `--install` | - | Link the dotfile immediately after adding |
| `--force` | - | Overwrite if dotfile already exists |

## Workflow

The interactive wizard guides you through:

1. **Name**: Unique identifier for the dotfile
2. **Target**: Where the dotfile should live (e.g., `~/.config/nvim/init.lua`)
3. **Source**: Current location or repository
4. **Provider**: How to fetch the source (`local`, `git`, `github`, `curl`)
5. **Link mode**: Symlink (auto-sync) or copy (snapshot)
6. **Description**: Optional summary
7. **Tags**: Optional categories (e.g., `editor`, `shell`)
8. **Post-link commands**: Optional setup/validation commands

## Examples

### Interactive add
```bash
$ envkit dotfiles add
? Name: nvim-config
? Target: ~/.config/nvim
? Source: ~/.config/nvim
? Provider (local/git/github/curl): local
? Symlink (y/n)? y
? Description: Neovim configuration
? Tags (comma-separated): editor,config
? Add post-link commands? n

nvim-config (local, local → ~/.config/nvim) added to packages.yaml
```

### Add and link immediately
```bash
$ envkit dotfiles add nvim-config --install
? Target: ~/.config/nvim
? Source: ~/.config/nvim
? Provider: local
? Symlink: y
...
✓ nvim-config linked
added nvim-config to packages.yaml
```

### Add from remote repository
```bash
$ envkit dotfiles add tmux-config
? Target: ~/.tmux.conf
? Source: https://github.com/user/tmux-dotfiles
? Provider: git
? Version (branch/tag): main
? Symlink: n
? Add post-link commands? y
? Command 1: tmux source ~/.tmux.conf
? Command 2: (blank to finish)
...
tmux-config (git, https://github.com/user/tmux-dotfiles → ~/.tmux.conf) added
```

## See Also

- [`envkit dotfiles install`](install.md) — Link dotfiles after adding
- [`envkit dotfiles edit`](edit.md) — Edit existing dotfile
