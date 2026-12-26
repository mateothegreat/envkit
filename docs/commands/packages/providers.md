# Supported Providers

`envkit` manages tools across thirteen package managers and package sources. Each provider handles installation, upgrade, uninstall, and version detection through native package manager queries.

[← Back to `envkit packages` Reference](index.md)

## Provider Reference

| Provider   | Purpose                                       | Use When                                                            |
| ---------- | --------------------------------------------- | ------------------------------------------------------------------- |
| `asdf`     | Multi-language version manager                | Managing versioned tools (Node, Python, Ruby, Go, etc.) in projects |
| `brew`     | macOS package manager                         | Installing CLI tools, libraries, and applications on macOS          |
| `curl`     | Direct binary download                        | Installing precompiled binaries from HTTP(S) URLs                   |
| `github`   | GitHub release binary downloads               | Installing tools released as GitHub release artifacts               |
| `git`      | Git repository checkout                       | Installing tools from source or git-only distributions              |
| `go`       | Go package manager (via `go install`)         | Installing Go CLI tools and utilities                               |
| `helm`     | Kubernetes package manager (plugins)          | Installing Helm plugins for Kubernetes workflows                    |
| `macports` | macOS alternative package manager             | Using MacPorts packages on macOS (alternative to Homebrew)          |
| `npm`      | Node.js package manager (global)              | Installing Node.js CLI tools globally                               |
| `pnpm`     | Node.js package manager (pnpm variant)        | Installing Node.js CLI tools via pnpm (faster than npm)             |
| `pip`      | Python package manager                        | Installing Python CLI tools and utilities                           |
| `uvx`      | Python uv tool runner (isolated environments) | Installing Python tools without polluting global Python environment |
| `docker`   | Containers from a `docker run` command        | Running long-lived services such as web UIs, with the port as a localhost URL |

## Provider-Specific Fields

### `asdf`

```yaml
name: python
provider: asdf
version: "3.11.0" # Specific version or "latest"
```

### `brew`

```yaml
name: ripgrep
provider: brew
cask: false # true for Homebrew casks (GUI apps)
tap: "user/tap" # Optional third-party tap (owner/repo format)
package: "ripgrep" # Usually inferred from name
```

### `curl`

```yaml
name: custom-binary
provider: curl
url: "https://example.com/bin/custom" # HTTP(S) URL to binary
target: "/usr/local/bin" # Optional install directory (default: ~/.local/bin)
interpreter: "sh" # Optional script interpreter (e.g., bash, python3)
```

### `github`

```yaml
name: gh
provider: github
url: "cli/cli" # GitHub owner/repo
version: "v2.0.0" # GitHub release tag
target: "/usr/local/bin" # Optional install directory
```

### `git`

```yaml
name: custom-tool
provider: git
url: "https://github.com/user/repo.git"
version: "v1.0.0" # Git tag or branch
target: "/opt/custom" # Optional checkout directory
save: true # Keep checkout on disk (default: false, uses temp)
```

### `go`

```yaml
name: gopls
provider: go
package: "github.com/golang/tools/gopls" # Go module path
version: "v0.13.0" # Version tag
```

### `helm`

```yaml
name: secrets
provider: helm
package: "secrets" # Helm plugin name
url: "https://github.com/jkroepke/helm-secrets" # Optional GitHub repo
version: "4.1.0" # Plugin version
```

### `macports`

```yaml
name: sqlite3
provider: macports
package: "sqlite3 +universal" # MacPorts package with optional variants (+variant)
version: "latest"
```

### `npm`

```yaml
name: ts-node
provider: npm
package: "ts-node" # npm package name
version: "latest" # Version or "latest"
```

### `pnpm`

```yaml
name: tsx
provider: pnpm
package: "tsx" # pnpm package name
version: "latest"
```

### `pip`

```yaml
name: httpie
provider: pip
package: "httpie" # Python package name (supports extras: httpie[cli])
version: "latest"
```

### `uvx`

```yaml
name: ruff
provider: uvx
package: "ruff" # Python package name (uv tool syntax)
version: "latest"
```

## Filtering Packages by Provider

Filter packages during install, upgrade, or uninstall by provider name:

```sh
# Install only Homebrew and npm packages
envkit packages install --provider brew,npm

# Upgrade all Go tools
envkit packages upgrade --provider go

# Uninstall all Python packages
envkit packages uninstall --provider pip,uvx
```

## See Also

- [`envkit packages providers list`](providers/list.md) — Print this provider table from the CLI
- [`envkit packages add`](add.md) — Add packages with provider-specific options
- [`envkit packages import`](import.md) — Discover and import installed tools from providers
