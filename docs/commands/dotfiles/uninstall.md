# envkit dotfiles uninstall

Remove dotfile links and optionally restore backups.

## Usage

```bash
envkit dotfiles uninstall nvim-config              # Uninstall one dotfile
envkit dotfiles uninstall nvim-config zsh-config   # Uninstall multiple
envkit dotfiles uninstall nvim-config --restore-backup  # Restore from backup
envkit dotfiles uninstall --profile dev              # Remove the rules of the "dev" profile
envkit --dry-run dotfiles uninstall nvim-config    # Preview
```

## Flags

| Flag | Short | Purpose |
|------|-------|---------|
| `--restore-backup` | - | Restore from `<target>.bak` if it exists |
| `--profile` | - | Uninstall the rules of this profile instead of the dotfile itself |

### Uninstalling a profile

With `--profile`, each rule of that profile is removed from its target. Dotfiles without the profile are skipped unless named explicitly.

- Link rules are removed only when the target is a symlink to the rule's source. Any other file at the target is left alone.
- Copy rules have their target removed.
- Rules with `backup: true` restore `<target>.bak` when it exists.
- Post-install `commands` are not reversed.

## Behavior

For each dotfile:

1. **Remove target**: Delete the symlink or copied file
2. **Restore backup**: If `--restore-backup`, rename `<target>.bak` back to `<target>`

Note: `uninstall` removes the **symlink or copy**, not the original source file.

## Examples

### Uninstall one dotfile
```bash
$ envkit dotfiles uninstall zsh-config
✓ zsh-config uninstalled
summary: uninstalled 1 dotfile(s)
```

### Uninstall and restore backup
```bash
$ envkit dotfiles uninstall zsh-config --restore-backup
✓ zsh-config uninstalled
# Original backed up to ~/.zshrc.bak is restored
summary: uninstalled 1 dotfile(s)
```

### Uninstall multiple dotfiles
```bash
$ envkit dotfiles uninstall nvim-config zsh-config tmux-config
✓ nvim-config uninstalled
✓ zsh-config uninstalled
✓ tmux-config uninstalled
summary: uninstalled 3 dotfile(s)
```

### Preview with dry-run
```bash
$ envkit --dry-run dotfiles uninstall zsh-config
[dry-run] rm -rf /Users/you/.zshrc
[dry-run] mv /Users/you/.zshrc.bak /Users/you/.zshrc
✓ zsh-config uninstalled
summary: uninstalled 1 dotfile(s)
```

## Workflow

Typical workflow when replacing a dotfile:

```bash
# Link with backup
envkit dotfiles install zsh-config --backup
# Inspect/make changes to ~/.zshrc
# ...
# Uninstall and restore original
envkit dotfiles uninstall zsh-config --restore-backup
# Or keep the backup and re-link
envkit dotfiles install zsh-config --force
```

## See Also

- [`envkit dotfiles install`](install.md) — Link dotfiles
- [`envkit dotfiles status`](status.md) — Check status before uninstalling
