# Configuration Integration Guide

This guide explains how to use the new consolidated configuration management system in envkit, which integrates `github.com/mateothegreat/go-config` for unified config loading and merging.

## Overview

The integration provides:

1. **BaseConfig**: A consolidated configuration structure combining auth settings, packages, and dotfiles
2. **AuthConfig**: New auth section for SSH keys, known_hosts, and Git credentials
3. **Config Merging**: Automatic merging of base + packages + dotfiles configs
4. **go-config Integration**: Leverages `go-config` for robust YAML loading and validation

## Configuration Structure

### BaseConfig

```go
type BaseConfig struct {
    Auth        AuthConfig  // Auth and SSH settings
    InstallPath string      // Package installation directory
    Packages    []Package   // List of packages
    Dotfiles    []Dotfile   // List of dotfiles
}
```

### AuthConfig

```go
type AuthConfig struct {
    SSHKeys   []string // SSH key paths
    KnownHosts string  // known_hosts file path
    GitUser   string   // Git email
    GitName   string   // Git name
}
```

## Usage Examples

### 1. Load Base Configuration

Load a single consolidated config file with everything:

```go
package main

import (
    "context"
    "log"
    "github.com/mateothegreat/envkit/envkit"
)

func main() {
    cfg, err := envkit.LoadBaseConfig(
        context.Background(),
        "~/.config/envkit/config.yaml", // base config
        "",  // no separate packages file
        "",  // no separate dotfiles file
    )
    if err != nil {
        log.Fatal(err)
    }

    // Use configuration
    log.Printf("SSH Keys: %v", cfg.Auth.SSHKeys)
    log.Printf("Packages: %d", len(cfg.Packages))
    log.Printf("Dotfiles: %d", len(cfg.Dotfiles))
}
```

### 2. Load and Merge Multiple Files

Load base config and merge in separate packages/dotfiles files:

```go
func main() {
    cfg, err := envkit.LoadBaseConfig(
        context.Background(),
        "~/.config/envkit/config.yaml",  // base (includes auth)
        "~/.config/envkit/packages.yaml", // merge packages
        "~/.config/envkit/dotfiles.yaml", // merge dotfiles
    )
    if err != nil {
        log.Fatal(err)
    }
    // Later configs override earlier ones (by label/name)
}
```

### 3. Load Packages with Auth

Load packages.yaml while preserving auth settings from elsewhere:

```go
func main() {
    // Load auth from base
    baseAuth := &envkit.AuthConfig{
        SSHKeys: []string{"~/.ssh/id_rsa"},
        GitUser: "user@example.com",
    }

    cfg, err := envkit.LoadPackagesConfig(
        context.Background(),
        "packages.yaml",
        baseAuth,
    )
    if err != nil {
        log.Fatal(err)
    }

    // cfg has auth + packages, but no dotfiles
}
```

### 4. Load Dotfiles with Auth

Similar to packages, but for dotfiles:

```go
func main() {
    baseAuth := &envkit.AuthConfig{
        SSHKeys: []string{"~/.ssh/id_rsa"},
    }

    cfg, err := envkit.LoadDotfilesConfig(
        context.Background(),
        "dotfiles.yaml",
        baseAuth,
    )
    if err != nil {
        log.Fatal(err)
    }

    // cfg has auth + dotfiles, but no packages
}
```

### 5. Convert Between BaseConfig and Config

For compatibility with existing code that expects `Config`:

```go
func main() {
    // Convert BaseConfig to Config
    baseCfg := &envkit.BaseConfig{
        InstallPath: "~/.local/bin",
        Packages: []envkit.Package{
            {Name: "jq", Provider: "brew"},
        },
    }
    cfg := baseCfg.ToConfig()

    // Convert Config back to BaseConfig with auth
    cfg2 := &envkit.Config{
        InstallPath: "~/.local/bin",
        Packages: []envkit.Package{
            {Name: "jq", Provider: "brew"},
        },
    }
    auth := &envkit.AuthConfig{
        GitUser: "user@example.com",
    }
    baseCfg2 := cfg2.ToBaseConfig(auth)
}
```

## Configuration File Format

### Base Config (config.yaml)

```yaml
auth:
  ssh_keys:
    - ~/.ssh/id_rsa
    - ~/.ssh/id_ed25519
  known_hosts: ~/.ssh/known_hosts
  git_user: "user@example.com"
  git_name: "Example User"

install_path: ~/.local/bin

packages:
  - name: jq
    provider: brew
    version: "1.7.1"
  - name: ripgrep
    executable: rg
    provider: brew

dotfiles:
  - name: bashrc
    source: ~/dotfiles/bashrc
    target: ~/.bashrc
    link: true
```

### Separate Packages Config (packages.yaml)

```yaml
install_path: ~/.local/bin

packages:
  - name: fzf
    provider: brew
  - name: kubectl
    provider: brew
    version: "1.28.0"
```

### Separate Dotfiles Config (dotfiles.yaml)

```yaml
dotfiles:
  - name: vimrc
    source: ~/dotfiles/vimrc
    target: ~/.vimrc
    link: true
  - name: zshrc
    source: ~/dotfiles/zshrc
    target: ~/.zshrc
```

## Merging Behavior

When multiple config files are loaded:

1. **Base config** is loaded first
2. **Packages config** is merged (later entries override by name/executable)
3. **Dotfiles config** is merged (later entries override by name)

**Priority (highest to lowest)**: dotfiles.yaml > packages.yaml > config.yaml

Example merging:

```
Base config has:
  packages: [jq@1.7.0, ripgrep]
  dotfiles: [bashrc]

+ packages.yaml:
  packages: [jq@1.7.1, fzf]  ← jq updated, fzf added

Result after merge:
  packages: [jq@1.7.1, ripgrep, fzf]  ← jq@1.7.1, ripgrep preserved, fzf added
```

## Implementation Details

### Underlying Library

All file loading uses `github.com/mateothegreat/go-config`, which provides:

- Fluent builder API: `config.LoadWithPlugins(...).Build(target)`
- YAML plugin: `config.FromYAML(sources.YAMLOpts{Path: "..."})`
- Environment variable plugin: `config.FromEnv(...)`
- Validation support via struct tags

### Merge Functions

**mergePackages(base, overlay)**: Combines two package lists

- Overlay packages override base packages by label (name or executable)
- Preserves base order, appends new overlay entries

**mergeDotfiles(base, overlay)**: Combines two dotfile lists

- Overlay dotfiles override base dotfiles by name
- Preserves base order, appends new overlay entries

## Error Handling

```go
cfg, err := envkit.LoadBaseConfig(ctx, "config.yaml", "packages.yaml", "")
if err != nil {
    // Errors returned as:
    // "load base config from config.yaml: <error>"
    // "load packages config from packages.yaml: <error>"
    // If a file doesn't exist and is optional, it's silently skipped
    // If a file doesn't exist and is required (baseConfigFile), error is returned
    log.Fatal(err)
}
```

## Migration Guide

### From Old Config Loading

**Before** (separate config loading):

```go
cfg, _ := envkit.Load("packages.yaml")
dotCfg, _ := dotfiles.LoadConfig("dotfiles.yaml")
// Now you have two separate configs with no connection
```

**After** (consolidated loading):

```go
cfg, _ := envkit.LoadBaseConfig(ctx, "config.yaml", "packages.yaml", "dotfiles.yaml")
// Now you have one config with auth, packages, and dotfiles all integrated
// Convert to old format if needed: legacyCfg := cfg.ToConfig()
```

## Testing

Run integration tests:

```bash
go test ./envkit -v -run "TestMerge|TestTo|TestLoadBase"
```

Tests cover:

- Loading base config with auth, packages, and dotfiles
- Merging packages and dotfiles from multiple sources
- Converting between BaseConfig and Config formats
- Override behavior in merges

## Files Changed/Added

- **Added**: `envkit/config_integration.go` - Main integration implementation
- **Added**: `envkit/config_integration_test.go` - Comprehensive test suite
- **Modified**: `go.mod` - Added `github.com/mateothegreat/go-config` dependency
- **Added**: `INTEGRATION_GUIDE.md` - This documentation

## Future Enhancements

Potential improvements:

- Environment variable overrides for specific config fields
- Profile support (dev/staging/prod) with different settings per environment
- Validation annotations on BaseConfig structs
- Config file templates/scaffolding
- Schema validation and documentation generation
