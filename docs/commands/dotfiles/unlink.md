# envkit dotfiles unlink

Remove dotfile links and optionally restore backups.

## Usage

```bash
envkit dotfiles unlink nvim-config              # Unlink one dotfile
envkit dotfiles unlink nvim-config zsh-config   # Unlink multiple
envkit dotfiles unlink nvim-config --restore-backup  # Restore from backup
envkit --dry-run dotfiles unlink nvim-config    # Preview
```

## Flags

| Flag | Short | Purpose |
|------|-------|---------|
| `--restore-backup` | - | Restore from `<target>.bak` if it exists |

## Behavior

For each dotfile:

1. **Remove target**: Delete the symlink or copied file
2. **Restore backup**: If `--restore-backup`, rename `<target>.bak` back to `<target>`

Note: `unlink` removes the **symlink or copy**, not the original source file.

## Examples

### Unlink one dotfile
```bash
$ envkit dotfiles unlink zsh-config
✓ zsh-config unlinked
summary: unlinked 1 dotfile(s)
```

### Unlink and restore backup
```bash
$ envkit dotfiles unlink zsh-config --restore-backup
✓ zsh-config unlinked
# Original backed up to ~/.zshrc.bak is restored
summary: unlinked 1 dotfile(s)
```

### Unlink multiple dotfiles
```bash
$ envkit dotfiles unlink nvim-config zsh-config tmux-config
✓ nvim-config unlinked
✓ zsh-config unlinked
✓ tmux-config unlinked
summary: unlinked 3 dotfile(s)
```

### Preview with dry-run
```bash
$ envkit --dry-run dotfiles unlink zsh-config
[dry-run] rm -rf /Users/you/.zshrc
[dry-run] mv /Users/you/.zshrc.bak /Users/you/.zshrc
✓ zsh-config unlinked
summary: unlinked 1 dotfile(s)
```

## Workflow

Typical workflow when replacing a dotfile:

```bash
# Link with backup
envkit dotfiles link zsh-config --backup
# Inspect/make changes to ~/.zshrc
# ...
# Unlink and restore original
envkit dotfiles unlink zsh-config --restore-backup
# Or keep the backup and re-link
envkit dotfiles link zsh-config --force
```

## See Also

- [`envkit dotfiles link`](link.md) — Link dotfiles
- [`envkit dotfiles status`](status.md) — Check status before unlinking
