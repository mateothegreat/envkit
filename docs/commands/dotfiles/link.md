# envkit dotfiles link

Create symlinks or copies of dotfiles at their target locations.

## Usage

```bash
envkit dotfiles link [name...]              # Link all missing dotfiles
envkit dotfiles link nvim-config            # Link one dotfile
envkit dotfiles link nvim-config zsh-config # Link multiple dotfiles
envkit --dry-run dotfiles link              # Preview without changes
```

## Flags

| Flag | Short | Purpose |
|------|-------|---------|
| `--force` | - | Re-link even if already linked (overwrites target) |
| `--backup` | - | Save original target to `<target>.bak` before linking |
| `--all` | - | Link all dotfiles (useful with other filters) |

## Behavior

When called with no arguments, `link` only links **unlinked dotfiles** (dotfiles whose targets don't exist yet). Use `--all` or `--force` to link already-linked dotfiles.

For each dotfile:

1. **Check dependencies**: Wait for referenced packages to be installed
2. **Check status**: Skip if already linked (unless `--force`)
3. **Backup target**: Save original to `<target>.bak` if `--backup` or `backup: true` in YAML
4. **Create link/copy**: 
   - If `link: true`: Create symlink (original source readable; updates auto-sync)
   - If `link: false`: Copy file (snapshot; changes don't auto-sync)
5. **Run post-link commands**: Execute any `commands` declared (useful for validation)

## Examples

### Link missing dotfiles interactively
```bash
$ envkit dotfiles link
✓ nvim-config linked
✓ zsh-config linked
✓ tmux-config linked
summary: linked 3 dotfile(s)
```

### Force re-link one dotfile
```bash
$ envkit dotfiles link nvim-config --force
✓ nvim-config linked
summary: linked 1 dotfile(s)
```

### Link with backup (preserve original)
```bash
$ envkit dotfiles link zsh-config --backup
✓ zsh-config linked
summary: linked 1 dotfile(s)
# Original ~/.zshrc backed up to ~/.zshrc.bak
```

### Preview changes with dry-run
```bash
$ envkit --dry-run dotfiles link zsh-config
[dry-run] mkdir -p /Users/you
[dry-run] ln -s ./dotfiles/.zshrc /Users/you/.zshrc
[dry-run] sh -c "source ~/.zshrc"
✓ zsh-config linked
summary: linked 1 dotfile(s)
```

### Link multiple dotfiles
```bash
$ envkit dotfiles link nvim-config zsh-config
✓ nvim-config linked
✓ zsh-config linked
summary: linked 2 dotfile(s)
```

## Error Handling

| Error | Cause | Fix |
|-------|-------|-----|
| `source does not exist` | Source path not found | Fix `source` path in YAML |
| `target already exists` | Target exists and not backed up | Use `--backup` or manually remove target |
| `unknown dependency` | Referenced package not found | Add package to `plugins` section |
| `permission denied` | No write access to target dir | Adjust permissions or use `sudo: true` |

## Integration

After linking, dotfiles auto-sync when symlinked (`link: true`). To detect accidental changes:

```bash
envkit dotfiles status | grep drift
```

Drift indicates the target differs from the source (useful for detecting manual edits).
