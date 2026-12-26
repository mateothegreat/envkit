# `envkit packages providers`

Inspect the built-in package providers that `envkit` uses to install, upgrade, and uninstall packages.

[← Back to `envkit packages` Reference](./../index.md)

## Usage

```bash
$ envkit packages providers --help

Inspect the built-in package providers

Usage:
  envkit packages providers [flags]
  envkit packages providers [command]

Available Commands:
  list        List all built-in providers with their purpose and use cases

Flags:
  -h, --help   help for providers

Global Flags:
  -c, --config string   base config directory (or packages file); overrides ENVKIT_PATH and default search (.envkit, ~/.envkit, ~/.config/envkit)
  -n, --dry-run         print commands without executing them
  -w, --workers int     concurrent workers for status and parallel installs (default 10)

Use "envkit packages providers [command] --help" for more information about a command.
```

## Subcommands

| Subcommand        | Usage                            | Purpose                                                     |
| ----------------- | -------------------------------- | ----------------------------------------------------------- |
| [`list`](list.md) | `envkit packages providers list` | Print every built-in provider with its purpose and use case |

## Examples

```sh
# See which providers are available
envkit packages providers list

# Find the provider for a tool you want to install
envkit packages providers list | grep -i npm
```

## See Also

- [`envkit packages providers`](./../providers.md) — Provider-specific YAML fields and filtering
- [`envkit packages add`](./../add.md) — Add a package using one of these providers
