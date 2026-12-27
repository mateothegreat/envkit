# envkit dotfiles doctor

Validate the dotfiles manifest and check for issues.

## Usage

```bash
envkit dotfiles doctor
```

## Checks

- **Manifest validation**: Checks for YAML syntax, missing required fields, duplicate names, invalid providers
- **Source existence**: Verifies each dotfile's source exists
- **Target status**: Reports linked, copied, unlinked, or drift states
- **Dependencies**: Verifies referenced packages are installed
- **Permissions**: Checks write access to target directories

## Output

```
✓ Manifest is valid
✓ nvim-config linked
✓ zsh-config copied
⚠ tmux-config not linked
✗ git-config source not found

3 dotfile(s) need attention
```

## Status Indicators

| Indicator | Meaning                                              |
| --------- | ---------------------------------------------------- |
| ✓         | Healthy; dotfile is linked or copied                 |
| ⚠         | Warning; dotfile is unlinked but source exists       |
| ✗         | Error; source not found, permission denied, or drift |

## Examples

### Full health check

```bash
$ envkit dotfiles doctor
✓ Manifest is valid
✓ nvim-config linked
✓ zsh-config copied
⚠ tmux-config not linked
✗ git-config source not found

2 dotfile(s) need attention
```

## Common Issues

### Source not found

**Cause**: Source path in YAML is incorrect or file was deleted  
**Fix**: Update `source` path in YAML or add remote URL with git/github provider

### Drift detected

**Cause**: Target exists but differs from source  
**Fix**: Run `envkit dotfiles install <name> --force` to overwrite, or investigate changes with `envkit dotfiles status --verbose`

### Permission denied

**Cause**: No write access to target directory  
**Fix**: Adjust permissions or use `sudo: true` in YAML (runs post-link commands with sudo)

### Manifest invalid

**Cause**: Syntax error or invalid field in YAML  
**Fix**: Check error message and fix YAML in packages.yaml

## See Also

- [`envkit dotfiles status`](status.md) — Detailed status of each dotfile
- [`envkit dotfiles install`](install.md) — Link missing dotfiles
- [`envkit packages doctor`](./../packages/doctor.md) — Validate packages manifest
