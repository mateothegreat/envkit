# Dotfiles Configuration Path Resolution

Configuration file discovery follows the same precedence as packages.yaml, with standard search paths.

## Search Order

The `PathCandidates()` function returns paths in this order:

1. **Explicit configPath** (from CLI `--config` flag)
2. **Environment variable** `ENVKIT_DOTFILES_PATH`
3. **Project-local** `./.envkit/dotfiles.yaml`
4. **User home** `~/.envkit/dotfiles.yaml`
5. **XDG config** `~/.config/envkit/dotfiles.yaml`

The first found file is used.

## Functions

### PathCandidates(configPath string) []string

Returns all candidate paths in search order. Deduplicates results.

```go
// Search without explicit path (uses environment)
candidates := dotfiles.PathCandidates("")
// Returns all candidates from project/home/xdg

// Use explicit path
candidates := dotfiles.PathCandidates("~/my-dotfiles.yaml")
// Returns that path plus environment paths
```

### FindConfig(configPath string) string

Returns the first found config file path.

```go
// Auto-discover
path := dotfiles.FindConfig("")
if path == "" {
    log.Fatal("No dotfiles.yaml found")
}

// Or use explicit path
path := dotfiles.FindConfig("./dotfiles.yaml")
```

### LoadConfig(configPath string) (\*Config, error)

Loads configuration, auto-discovering if configPath is empty.

```go
// Auto-discover and load
cfg, err := dotfiles.LoadConfig("")
if err != nil {
    // Returns helpful error with all searched paths
}

// Or use explicit path
cfg, err := dotfiles.LoadConfig("~/.envkit/dotfiles.yaml")
```

## Examples

### Standard Setup

Create `~/.envkit/dotfiles.yaml`:

```yaml
dotfiles:
  - name: nvim
    source: ~/.config/nvim
    target: ~/.config/nvim
    link: true
```

### Project Setup

Create `./.envkit/dotfiles.yaml` in your project:

```yaml
dotfiles:
  - name: local-config
    source: ./config
    target: ~/.local/config
    link: true
```

### Environment Variable

```bash
export ENVKIT_DOTFILES_PATH=~/my-dotfiles.yaml
# Now LoadConfig() will find it
```

### Command-Line Override

```bash
envkit dotfiles list --config ~/special-dotfiles.yaml
```

## Default File Names

- Main config: `dotfiles.yaml`
- Directory: `.envkit/`
- Home locations:
  - `~/.envkit/dotfiles.yaml`
  - `~/.config/envkit/dotfiles.yaml`

## Error Handling

If no config is found, `LoadConfig()` returns an error listing all searched paths:

```
dotfiles.yaml not found in search paths:
  [./.envkit/dotfiles.yaml ~/.envkit/dotfiles.yaml ~/.config/envkit/dotfiles.yaml]
```

This helps users understand where to place their configuration.

## Implementation Details

Path expansion (`~` → home directory) is handled automatically by `expandPath()`.

Paths are deduplicated to avoid scanning the same file multiple times.

The search is non-recursive - only specific standard locations are checked.
