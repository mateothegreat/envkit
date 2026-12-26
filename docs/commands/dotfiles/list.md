# envkit dotfiles list

List all dotfiles with filtering and multiple output formats.

## Usage

```bash
envkit dotfiles list                    # Show all dotfiles
envkit dotfiles list nvim-config        # Show one dotfile
envkit dotfiles list --provider local   # Filter by provider
envkit dotfiles list --tags editor      # Filter by tag
envkit dotfiles list -o json            # JSON output
envkit dotfiles list --missing          # Show only unlinked
```

## Flags

| Flag | Short | Purpose |
|------|-------|---------|
| `--output` | `-o` | Output format: `table` (default), `json`, `yaml` |
| `--provider` | - | Filter by provider (can be used multiple times) |
| `--tags` | - | Filter by tag (can be used multiple times) |
| `--missing` | - | Show only unlinked dotfiles |

## Output Formats

### Table (default)
```
NAME         TARGET              SOURCE                 PROVIDER  STATUS
nvim-config  ~/.config/nvim      ~/.config/nvim         local     linked
zsh-config   ~/.zshrc            ./dotfiles/.zshrc      local     copied
tmux-config  ~/.tmux.conf        https://github.com/... git       unlinked
```

### JSON
```json
[
  {
    "name": "nvim-config",
    "target": "~/.config/nvim",
    "source": "~/.config/nvim",
    "provider": "local",
    "status": "linked",
    "link": true,
    "description": "Neovim configuration",
    "tags": ["editor"]
  }
]
```

### YAML
```yaml
- name: nvim-config
  target: ~/.config/nvim
  source: ~/.config/nvim
  provider: local
  status: linked
  link: true
  description: Neovim configuration
  tags:
    - editor
```

## Examples

### List all dotfiles
```bash
$ envkit dotfiles list
NAME         TARGET         SOURCE              PROVIDER  STATUS
nvim-config  ~/.config/nvim ~/.config/nvim      local     linked
zsh-config   ~/.zshrc       ./dotfiles/.zshrc   local     copied
tmux-config  ~/.tmux.conf   https://github.com  git       unlinked
```

### Filter by provider
```bash
$ envkit dotfiles list --provider git
NAME        TARGET        SOURCE                      PROVIDER  STATUS
tmux-config ~/.tmux.conf   https://github.com/...     git       unlinked
```

### Filter by tag
```bash
$ envkit dotfiles list --tags editor
NAME         TARGET         SOURCE              PROVIDER  STATUS
nvim-config  ~/.config/nvim ~/.config/nvim      local     linked
```

### Show only missing dotfiles
```bash
$ envkit dotfiles list --missing
NAME        TARGET        SOURCE          STATUS
tmux-config ~/.tmux.conf   (not found)     missing
```

### Export to JSON for processing
```bash
$ envkit dotfiles list -o json | jq '.[] | select(.status == "unlinked")'
{
  "name": "tmux-config",
  "target": "~/.tmux.conf",
  "source": "https://github.com/user/tmux",
  "provider": "git",
  "status": "unlinked"
}
```

## See Also

- [`envkit dotfiles status`](status.md) — Detailed status checking
- [`envkit dotfiles doctor`](doctor.md) — Full health check
