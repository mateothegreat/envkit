# envkit dotfiles status

Check the current link status and drift of dotfiles.

## Usage

```bash
envkit dotfiles status                    # Show all dotfiles
envkit dotfiles status nvim-config        # Show one dotfile
envkit dotfiles status --verbose          # Detailed output
```

## Flags

| Flag | Short | Purpose |
|------|-------|---------|
| `--verbose` | `-v` | Show detailed fields (target, source, provider) |

## Output

```
NAME         STATUS  TARGET
nvim-config  linked  ~/.config/nvim
zsh-config   copied  ~/.zshrc
tmux-config  unlinked ~/.tmux.conf
```

With `--verbose`:

```
NAME         STATUS  TARGET         SOURCE                PROVIDER
nvim-config  linked  ~/.config/nvim ~/.config/nvim        local
zsh-config   copied  ~/.zshrc       ./dotfiles/.zshrc     local
tmux-config  unlinked ~/.tmux.conf  (error reading source) git
```

## Status Values

| Status | Meaning | Action |
|--------|---------|--------|
| `linked` | Target is a symlink pointing to source | None (healthy) |
| `copied` | Target is a copy matching source | None (healthy) |
| `unlinked` | Target doesn't exist | Run `envkit dotfiles install <name>` |
| `missing` | Source doesn't exist | Fix source path in YAML or fetch from remote |
| `drift` | Target exists but differs from source | Investigate changes; re-link to overwrite |
| `error` | Error reading source/target | Check permissions and paths |

## Examples

### Check all dotfiles
```bash
$ envkit dotfiles status
NAME         STATUS   TARGET
nvim-config  linked   ~/.config/nvim
zsh-config   copied   ~/.zshrc
tmux-config  drift    ~/.tmux.conf
```

### Check one dotfile with details
```bash
$ envkit dotfiles status nvim-config --verbose
NAME         STATUS  TARGET         SOURCE                PROVIDER
nvim-config  linked  ~/.config/nvim ~/.config/nvim        local
```

### Filter for unlinked dotfiles
```bash
$ envkit dotfiles status | grep unlinked
zsh-config   unlinked ~/.zshrc
```

### Filter for drift (changes detected)
```bash
$ envkit dotfiles status | grep drift
tmux-config  drift    ~/.tmux.conf
# Inspect changes:
$ diff ~/.tmux.conf /path/to/dotfiles/.tmux.conf
```

## Understanding Drift

Drift occurs when:

1. **Symlink mismatch**: Symlink points to wrong location
2. **File content differs**: Copied file was edited locally but source changed
3. **Type mismatch**: Target was replaced (file → directory or vice versa)

To resolve drift:

```bash
# Review changes
envkit dotfiles diff tmux-config

# Re-link to overwrite target with source
envkit dotfiles install tmux-config --force

# Or restore from backup if present
envkit dotfiles uninstall tmux-config --restore-backup
envkit dotfiles install tmux-config
```

## See Also

- [`envkit dotfiles install`](install.md) — Link missing dotfiles
- [`envkit dotfiles doctor`](doctor.md) — Full health check
