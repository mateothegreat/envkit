# envkit dotfiles browse

Interactive full-screen TUI dashboard for managing dotfiles.

## Usage

```bash
envkit dotfiles browse
```

Automatically opens on TTY when running `envkit dotfiles` with no subcommand.

## Features

- **Fuzzy search**: Filter dotfiles by name, provider, or tag
- **Status view**: See linked, unlinked, missing, and drift states at a glance
- **Quick actions**: Single-key shortcuts for link, uninstall, status, edit
- **Pagination**: Navigate through long dotfile lists
- **Real-time refresh**: Auto-detect changes in packages.yaml

## Keyboard Shortcuts

| Key | Action |
|-----|--------|
| `/` | Fuzzy search/filter |
| `Enter` | Select dotfile or confirm action |
| `l` | Link selected dotfile |
| `u` | Uninstall selected dotfile |
| `s` | Show status details |
| `e` | Edit selected dotfile |
| `d` | Show diff (source vs target) |
| `r` | Refresh |
| `Esc` | Clear search or exit |
| `q` | Quit |

## Examples

### Open dashboard
```bash
$ envkit dotfiles browse
# Full-screen TUI with all dotfiles listed
# Use / to search, arrow keys to navigate
# Press l to link, u to uninstall, etc.
```

### Auto-open on TTY
```bash
$ envkit dotfiles
# Automatically opens browse if stdout is a TTY
# Or run non-interactively in pipes:
$ envkit dotfiles | grep unlinked
```

## See Also

- [`envkit dotfiles status`](status.md) — Command-line status view
- [`envkit dotfiles install`](install.md) — Link dotfiles from CLI
