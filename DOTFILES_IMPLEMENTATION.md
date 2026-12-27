# Dotfiles Manager Implementation

Complete implementation of the `envkit dotfiles` subsystem for managing configuration files with symlinks/copies, drift detection, and version control integration.

## Overview

The dotfiles manager allows users to declare and manage configuration files in `packages.yaml` alongside package declarations. Features:

- **Symlink or copy mode**: Auto-sync via symlinks or snapshot copies
- **Drift detection**: Identify when targets differ from sources
- **Post-link commands**: Run validation or reload commands
- **Dependency ordering**: Link dotfiles only after required packages install
- **Backup on link**: Optionally preserve original files
- **Multi-provider**: Support `local`, `git`, `github`, `curl` sources

## Architecture

### Core Types

#### `envkit/dotfiles.go`

Defines the data model for dotfiles:

- **`Dotfile`**: Single configuration entry with source, target, provider, link mode, etc.
- **`DotfileStatus`**: Enum for link states (linked, copied, unlinked, missing, drift, error)
- **`DotfileCheckResult`**: Status check outcome with details

Updated `Config` struct to include `Dotfiles []Dotfile` field for YAML unmarshaling.

#### `envkit/dotfiles_manager.go`

Manager for filesystem operations:

- **`DotfilesManager`**: Orchestrates linking, uninstalling, and status checks
  - `CheckStatus(d Dotfile) DotfileCheckResult` — Inspect current state
  - `Link(d Dotfile, backup bool) error` — Create symlink/copy
  - `Unlink(d Dotfile, restoreBackup bool) error` — Remove link

Helper functions:

- `hashFile()` — Simple drift detection (file size hash)
- `copyPath()` — Recursive copy (file or directory)

### CLI Commands

#### `cmd/envkit/dotfiles/`

Complete command group mirroring `packages` structure:

**Core subcommands** (implemented):

- `install` — Link all missing or specific dotfiles (`--force`, `--backup`, `--all`)
- `uninstall` — Remove links (`--restore-backup`)
- `list` — List dotfiles with filtering (`--provider`, `--tags`, `--missing`, `-o json/yaml`)
- `status` — Show link status and detect drift (`--verbose`)
- `doctor` — Validate manifest and health check

**Interactive subcommands** (stubbed for future):

- `add` — Interactive wizard to add new dotfile
- `edit` — Interactive editor for existing dotfile
- `browse` — Full-screen TUI dashboard

**Root command** (`dotfiles.go`):

- Shared `Options` struct (File, DryRun, Workers)
- TTY detection for interactive fallback
- Command tree composition

### Integration

#### `cmd/envkit/main.go`

Added dotfiles command group to root command alongside packages:

```go
root.AddCommand(dotfiles.NewCmd(&dotfiles.Options{
    File:    opts.File,
    DryRun:  opts.DryRun,
    Workers: opts.Workers,
}))
```

#### `envkit/config.go`

Added dotfiles validation to `Config.Validate()`:

- Check unique dotfile names
- Validate required fields (name, target)
- Check provider validity
- Verify dependencies reference existing packages
- Reject empty tags

## YAML Schema

```yaml
dotfiles:
  - name: nvim-config # Required; unique identifier
    source: ~/.config/nvim # Optional if url set
    target: ~/.config/nvim # Required; link/copy destination
    link: true # Boolean (default: true; symlink vs copy)

    provider: local # Optional: local, git, github, curl
    url: https://github.com/... # Optional; for git/github/curl
    version: main # Optional; git ref

    backup: true # Optional; save original to .bak
    sudo: false # Optional; run commands with sudo

    description: Neovim config # Optional; metadata
    tags: [editor] # Optional; for filtering

    dependencies: # Optional; must link/install first
      - name: neovim

    commands: # Optional; post-link shell commands
      - nvim -c "checkhealth" -c "qa"
```

## Documentation

Complete user-facing documentation in `docs/commands/dotfiles/`:

- **`index.md`** — Overview, status values, examples
- **`install.md`** — Linking with backup, force, dry-run
- **`uninstall.md`** — Unlinking, restore backup workflow
- **`list.md`** — List dotfiles, filtering, output formats
- **`status.md`** — Status checking, drift detection, examples
- **`doctor.md`** — Health check, validation
- **`add.md`** — Interactive add wizard (future)
- **`edit.md`** — Interactive edit (future)
- **`browse.md`** — TUI dashboard (future)

**Configuration guide**: `docs/dotfiles-configuration.md`

- Full field reference
- Common patterns (local file, git repo, remote URL, etc.)
- Workflow examples
- Complete example manifest

## Usage Examples

### Link missing dotfiles

```bash
$ envkit dotfiles install
✓ nvim-config linked
✓ zsh-config linked
summary: linked 2 dotfile(s)
```

### Check status and detect drift

```bash
$ envkit dotfiles status
NAME         STATUS   TARGET
nvim-config  linked   ~/.config/nvim
zsh-config   drift    ~/.zshrc
tmux-config  unlinked ~/.tmux.conf
```

### Link with backup

```bash
$ envkit dotfiles install zsh-config --backup
✓ zsh-config linked
# Original saved to ~/.zshrc.bak
```

### Validate manifest

```bash
$ envkit dotfiles doctor
✓ Manifest is valid
✓ nvim-config linked
⚠ zsh-config not linked
✗ tmux-config source not found
2 dotfile(s) need attention
```

### Export to JSON

```bash
$ envkit dotfiles list -o json | jq '.[] | select(.status == "unlinked")'
```

## Status Detection Logic

For each dotfile, `CheckStatus()` determines its state:

1. **Check source exists** → `missing` if not found
2. **Check target exists** → `unlinked` if not found
3. **If target is symlink**:
   - Points to source? → `linked`
   - Points elsewhere? → `drift`
4. **If target is regular file (and expecting copy)**:
   - Hashes match source? → `copied`
   - Hashes differ? → `drift`
5. **If target type mismatches source** → `drift`

Drift indicates manual edits, source changes, or structural mismatches.

## Future Work

### Stubbed Implementations

Following files are ready for interactive UI development:

- `cmd/envkit/dotfiles/add.go` — Add wizard (Bubbletea)
- `cmd/envkit/dotfiles/edit.go` — Edit UI (Bubbletea)
- `cmd/envkit/dotfiles/browse.go` — TUI dashboard (Bubbletea)

### Enhancements

- Diff support: `envkit dotfiles diff <name>` — Show source vs target
- Watch mode: `envkit dotfiles watch` — Monitor for drift
- Import: `envkit dotfiles import` — Discover local configs
- Merge strategy: Handle conflicting targets across machines
- Templates: Mustache/etc for conditional dotfiles
- Encryption: Support encrypted configs in repo

## Testing

Build and test:

```bash
cd /Users/mateo/workspace/envkit
go build -o /tmp/envkit-test ./cmd/envkit

/tmp/envkit-test dotfiles --help
/tmp/envkit-test dotfiles list
/tmp/envkit-test dotfiles status --verbose
/tmp/envkit-test --dry-run dotfiles install
```

## Code Statistics

- **New files**: 12 (3 core, 9 CLI, documentation)
- **Modified files**: 2 (config.go for schema, main.go for integration)
- **Lines added**: ~2400 (core logic + docs + stubs)
- **Test coverage**: Ready for unit tests (manager, validation)

## Integration Points

- **Manifest discovery**: Reuses `envkit.Load()` and `Config.Validate()`
- **Path expansion**: Uses `util.ExpandTilde()` for `~` handling
- **Flags & options**: Shares dry-run, workers, config flags with packages
- **Dependencies**: Can reference package names; packages must install first
- **Post-commands**: Same shell execution model as packages

## Command Flow Example

```
envkit dotfiles install zsh-config --backup
↓
Load packages.yaml via envkit.Load()
↓
Validate manifest (config.Validate)
↓
Select dotfile by name
↓
Check dependencies (linked?)
↓
Create DotfilesManager(dryRun=false)
↓
Check status (target exists?)
↓
Backup target (target + ".bak")
↓
Symlink source → target
↓
Execute post-link commands
↓
Return summary
```

## See Also

- [CLI Reference](docs/cli-reference.md) — Full command list
- [Dotfiles Configuration](docs/dotfiles-configuration.md) — Field reference
- [Configuration Guide](docs/configuration.md) — Packages.yaml overview
