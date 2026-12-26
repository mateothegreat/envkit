# `envkit packages providers list`

Print every built-in provider as a table with its `NAME`, `PURPOSE`, and `USE WHEN`.

[← Back to `envkit packages providers` Reference](index.md)

## Usage

```sh
envkit packages providers list
```

![list providers](./../../../assets/1798278668643.png)

## Flags

No command-specific flags. [Global flags](./../../../globals.md) are accepted but have no effect.

## Behavior

- Lists all thirteen built-in providers: `asdf`, `brew`, `curl`, `docker`, `github`, `git`, `go`, `helm`, `macports`, `npm`, `pnpm`, `pip`, and `uvx`.
- Needs no `packages.yaml`. The output is the same on any machine.

## Examples

```sh
# Show every provider and when to use it
envkit packages providers list

# Find the provider for macOS GUI apps and CLI tools
envkit packages providers list | grep -i macos

# Plain output for scripts
envkit packages providers list | awk '{print $1}'
```

## See Also

- [`envkit packages providers`](./../providers.md) — Provider-specific YAML fields and filtering
- [`envkit packages add`](./../add.md) — Add a package using one of these providers
