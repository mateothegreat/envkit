# envkit dotfiles install

Create symlinks or copies of dotfiles at their target locations.

## Usage

```bash
envkit dotfiles install [name...]              # Link all missing dotfiles
envkit dotfiles install nvim-config            # Link one dotfile
envkit dotfiles install nvim-config zsh-config # Link multiple dotfiles
envkit --dry-run dotfiles install              # Preview without changes
```

## Flags

| Flag               | Short | Purpose                                                                            |
| ------------------ | ----- | ---------------------------------------------------------------------------------- |
| `--force`          | -     | Re-link even if already linked (overwrites target)                                 |
| `--backup`         | -     | Save original target to `<target>.bak` before linking                              |
| `--all`            | -     | Link all dotfiles (useful with other filters)                                      |
| `--profile <name>` | -     | Install the rules of this profile (for example `dev`) instead of the whole dotfile |

## Behavior

With no arguments and no `--profile`, `install` reports `nothing to install` when no dotfile is unlinked or missing, and lists the available profiles.

With `--profile <name>`, each rule in that profile is installed: `source` is resolved inside the dotfile's repository (`target` for `url` entries), copied (`type: copy`, default) or symlinked (`type: link`), and `mode` is applied to copies. A target that is an existing directory receives the source inside it. Existing targets are skipped unless the rule sets `backup: true`. Rule `commands` run with `sh -c` after each rule.

When called with no arguments, `install` only links **unlinked dotfiles** (dotfiles whose targets don't exist yet). Use `--all` or `--force` to link already-linked dotfiles.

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
$ envkit dotfiles install
✓ nvim-config linked
✓ zsh-config linked
✓ tmux-config linked
summary: linked 3 dotfile(s)
```

### Force re-link one dotfile

```bash
$ envkit dotfiles install nvim-config --force
✓ nvim-config linked
summary: linked 1 dotfile(s)
```

### Link with backup (preserve original)

```bash
$ envkit dotfiles install zsh-config --backup
✓ zsh-config linked
summary: linked 1 dotfile(s)
# Original ~/.zshrc backed up to ~/.zshrc.bak
```

### Preview changes with dry-run

```bash
$ envkit --dry-run dotfiles install zsh-config
[dry-run] mkdir -p /Users/you
[dry-run] ln -s ./dotfiles/.zshrc /Users/you/.zshrc
[dry-run] sh -c "source ~/.zshrc"
✓ zsh-config linked
summary: linked 1 dotfile(s)
```

### Link multiple dotfiles

```bash
$ envkit dotfiles install nvim-config zsh-config
✓ nvim-config linked
✓ zsh-config linked
summary: linked 2 dotfile(s)
```

## Error Handling

| Error                   | Cause                           | Fix                                      |
| ----------------------- | ------------------------------- | ---------------------------------------- |
| `source does not exist` | Source path not found           | Fix `source` path in YAML                |
| `target already exists` | Target exists and not backed up | Use `--backup` or manually remove target |
| `unknown dependency`    | Referenced package not found    | Add package to `packages` section        |
| `permission denied`     | No write access to target dir   | Adjust permissions or use `sudo: true`   |

## Integration

After linking, dotfiles auto-sync when symlinked (`link: true`). To detect accidental changes:

```bash
envkit dotfiles status | grep drift
```

Drift indicates the target differs from the source (useful for detecting manual edits).
