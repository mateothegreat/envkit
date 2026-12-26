# envkit dotfiles edit

Interactively edit an existing dotfile entry in packages.yaml.

## Usage

```bash
envkit dotfiles edit nvim-config
```

## Workflow

The interactive editor allows you to modify:

- **Source**: Current location of the dotfile
- **Target**: Where it's linked/copied
- **Provider**: How it's sourced (`local`, `git`, `github`, `curl`)
- **Link mode**: Symlink or copy
- **Description**: Summary text
- **Tags**: Categories for filtering
- **Commands**: Post-link validation/setup commands
- **Backup**: Auto-backup on re-link
- **Sudo**: Run post-link commands with sudo

## Examples

### Edit a dotfile entry
```bash
$ envkit dotfiles edit nvim-config
# Interactive editor opens with current values
# Change fields and save
nvim-config updated in packages.yaml
```

## See Also

- [`envkit dotfiles add`](add.md) — Add a new dotfile
- [`envkit dotfiles list`](list.md) — View all dotfiles
