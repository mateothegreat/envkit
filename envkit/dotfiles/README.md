# Envkit Dotfiles Package

Reusable dotfiles management library with support for local and git-based sources.

## Features

- **Symlink or Copy**: Link dotfiles for auto-sync or copy for snapshots
- **Multiple Providers**: Support for local filesystem and git repositories
- **Drift Detection**: Detect when dotfiles have been modified
- **Flexible Configuration**: Both `dotfiles.yaml` and embedded in `packages.yaml`
- **Post-Link Commands**: Run validation or reload commands after linking
- **Backup Support**: Optionally back up existing files before linking

## Package Structure

### Core Types (`dotfiles.go`)

- `Dotfile`: Configuration entry for a single dotfile
- `DotfileStatus`: Enum for link states (linked, copied, unlinked, missing, drift, error)

### Utilities (`utils.go`)

Reusable path and file operations:

- `ExpandPath()`: Expand ~ to home directory
- `FileHash()`: MD5 hash for drift detection
- `IsSymlink()`: Check if path is a symlink
- `CopyPath()`: Recursive copy (file or directory)
- `BackupFile()`: Save file to .bak
- `RestoreBackup()`: Restore from .bak

### Provider Interface (`provider.go`)

Pluggable providers for different sources:

- `Provider`: Interface for custom providers
- `LocalProvider`: Filesystem-based source
- `GitProvider`: Git repository source
- `NewProvider()`: Factory for creating providers

### Manager (`manager.go`)

Main API for dotfile operations:

- `Manager`: Orchestrates linking, uninstalling, checking
- `Check()`: Inspect current state of a dotfile
- `Link()`: Create symlink or copy
- `Uninstall()`: Remove link/copy
- `Search()`: Find dotfiles by name, provider, or tag

### Configuration (`config.go`)

Loading and validation:

- `Config`: Top-level configuration structure
- `LoadConfig()`: Load from dotfiles.yaml or packages.yaml
- `SaveConfig()`: Write configuration
- `Validate()`: Check configuration for errors

## Usage Example

```go
package main

import (
	"context"
	"log"

	"github.com/mateothegreat/envkit/envkit/dotfiles"
)

func main() {
	// Load configuration
	cfg, err := dotfiles.LoadConfig("/path/to/packages.yaml")
	if err != nil {
		log.Fatal(err)
	}

	// Validate
	if err := cfg.Validate(); err != nil {
		log.Fatal(err)
	}

	// Create manager
	mgr := dotfiles.NewManager(false, true) // dryRun=false, verbose=true

	// Link all dotfiles
	for _, d := range cfg.Dotfiles {
		result := mgr.Check(context.Background(), d)
		log.Printf("%s: %s", d.Name, result.Status)

		if result.Status == dotfiles.StatusUnlinked {
			if err := mgr.Link(context.Background(), d); err != nil {
				log.Printf("Error linking %s: %v", d.Name, err)
			}
		}
	}
}
```

## Configuration Format

### dotfiles.yaml

Standalone configuration:

```yaml
dotfiles:
  - name: nvim-config
    source: ~/.config/nvim
    target: ~/.config/nvim
    link: true
    provider: local
    description: Neovim configuration
    tags: [editor]
    backup: true
    commands:
      - nvim -c "checkhealth"
```

### packages.yaml

Embedded configuration:

```yaml
install_path: ~/.local/bin

packages:
  - name: neovim
    provider: brew
    version: latest

dotfiles:
  - name: nvim-config
    source: ~/.config/nvim
    target: ~/.config/nvim
    link: true
```

## Supported Providers

### Local Provider

Filesystem-based sources:

```yaml
dotfiles:
  - name: config
    source: ~/.config/app
    target: ~/.config/app
    provider: local
```

### Git Provider

Git repositories:

```yaml
dotfiles:
  - name: config
    url: https://github.com/user/dotfiles
    source: ~/.dotfiles
    target: ~/.config/app
    provider: git
    version: main
```

### GitHub Provider

GitHub shorthand:

```yaml
dotfiles:
  - name: config
    url: user/dotfiles # Becomes https://github.com/user/dotfiles
    source: ~/.dotfiles
    target: ~/.config/app
    provider: github
    version: main
```

## Status Detection

The `Check()` method returns these states:

| Status     | Meaning                              |
| ---------- | ------------------------------------ |
| `linked`   | Target is symlink pointing to source |
| `copied`   | Target is copy matching source       |
| `unlinked` | Target doesn't exist                 |
| `missing`  | Source doesn't exist                 |
| `drift`    | Mismatch (content or type)           |
| `error`    | Error checking status                |

## Extending with Custom Providers

Implement the `Provider` interface:

```go
type CustomProvider struct{}

func (p *CustomProvider) Name() string {
	return "custom"
}

func (p *CustomProvider) Fetch(ctx context.Context, d *Dotfile) error {
	// Fetch source from custom location
	return nil
}

func (p *CustomProvider) GetSourcePath(d *Dotfile) (string, error) {
	// Return expanded source path
	return "", nil
}
```

## Design Principles

1. **Reusability**: All utility functions are exported and composable
2. **Pluggability**: Provider interface allows custom implementations
3. **Zero Dependencies**: Only uses stdlib and gopkg.in/yaml.v3
4. **Clear Separation**: UI logic separate from core operations
5. **Explicit Errors**: All errors are descriptive and actionable

## Implementation Checklist

- [x] Core types (Dotfile, Status)
- [x] Utility functions (paths, files, hashing)
- [x] Provider interface and implementations (Local, Git)
- [x] Manager with Link/Uninstall/Check operations
- [x] Configuration loading and validation
- [x] Search functionality
- [ ] Command-line integration (see `cmd/envkit/dotfiles`)
- [ ] Interactive TUI (Bubbletea)
- [ ] Post-link command execution
- [ ] Import from existing configs
