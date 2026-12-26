# Global CLI Flags & Environment

All `envkit` commands inherit a shared set of root persistent flags and environment variables for locating `packages.yaml`, controlling concurrency, and enabling safe dry-run previews.

[← Back to CLI Reference](cli-reference.md)

- [Global CLI Flags \& Environment](#global-cli-flags--environment)
  - [Global Persistent Flags](#global-persistent-flags)
    - [Root-Only Flag](#root-only-flag)
  - [Flag Details](#flag-details)
    - [`--config`, `-c`](#--config--c)
    - [`--dry-run`, `-n`](#--dry-run--n)
    - [`--workers`, `-w`](#--workers--w)
  - [Environment Variables](#environment-variables)
  - [Config File Discovery Precedence](#config-file-discovery-precedence)
  - [Signal Handling \& TTY Behavior](#signal-handling--tty-behavior)
  - [Examples](#examples)

## Global Persistent Flags

These flags can be placed anywhere on the command line (before or after a subcommand):

| Flag        | Short | Type     | Default          | Description                                                                                                |
| ----------- | ----- | -------- | ---------------- | ---------------------------------------------------------------------------------------------------------- |
| `--config`  | `-c`  | `string` | _(auto-resolve)_ | Base config directory (or direct packages YAML file); overrides `ENVKIT_PATH` and default directory search |
| `--dry-run` | `-n`  | `bool`   | `false`          | Log mutating commands without executing them; read-only status/version queries still run                   |
| `--workers` | `-w`  | `int`    | `10`             | Concurrency limit for status checks and non-serial provider installs (`<= 0` uses `10`)                    |
| `--help`    | `-h`  | `bool`   | `false`          | Print usage help for `envkit` or the selected subcommand                                                   |

### Root-Only Flag

| Flag        | Short | Type   | Default | Description                                                             |
| ----------- | ----- | ------ | ------- | ----------------------------------------------------------------------- |
| `--version` | `-v`  | `bool` | `false` | Print the `envkit` build version (for example `envkit v0.3.0`) and exit |

Release builds embed the version with `-ldflags "-X main.version=<version>"` (`make install-cli` derives it from `git describe`). Other builds report the module version recorded by the Go toolchain, or `dev` under `go run`.

## Flag Details

### `--config`, `-c`

Points `envkit` at a specific config directory or YAML manifest:

- Passing a directory (for example `--config ~/dotfiles/envkit`) resolves `<dir>/packages.yaml`.
- Passing a file path (an existing file or a path ending in `.yaml`/`.yml`) uses that file directly.
- Leading `~` expands to your home directory.
- Overrides `ENVKIT_PATH` and automatic directory discovery.

### `--dry-run`, `-n`

Previews mutating operations without changing your system or modifying `packages.yaml`:

- Provider install, upgrade, and uninstall commands are logged rather than executed.
- Manifest edits (`add`, `edit`, `remove`, `import`, `install --dependency/--command/--sudo/--tags`, `uninstall --remove`) print `[dry-run] would ...` and leave `packages.yaml` untouched.
- Read-only queries (such as `PATH` lookups and version detection) still run so you can see what would be skipped versus installed.

### `--workers`, `-w`

Sets the maximum number of concurrent workers for status checks, metadata lookups, and parallel providers (`asdf`, `go`, `curl`, `github`, `git`, `helm`, `uvx`).

- Shared-lock package managers (`brew`, `macports`, `npm`, `pnpm`, `pip`) always run serially within their own provider group, while different provider groups still run concurrently.
- Values `<= 0` fall back to the default (`10`).

## Environment Variables

| Variable          | Purpose                                                                                                 |
| ----------------- | ------------------------------------------------------------------------------------------------------- |
| `ENVKIT_PATH`     | Base config directory (`<dir>/packages.yaml`) or direct YAML file path; used when `--config` is not set |
| `XDG_CONFIG_HOME` | Overrides `~/.config` when searching for `$XDG_CONFIG_HOME/envkit/packages.yaml`                        |
| `NO_COLOR`        | When set to any non-empty value, disables ANSI color output even on interactive TTYs                    |

## Config File Discovery Precedence

`envkit` locates `packages.yaml` in this order (highest priority first):

1. `--config` / `-c`
2. `ENVKIT_PATH`
3. `./packages.yaml` in the current working directory (fallback)
4. `./.envkit/packages.yaml` in the current working directory (highest priority in search)
5. Recursive upward search for `.envkit/packages.yaml` from parent directories (`../.envkit/`, `../../.envkit/`, ...)
6. `~/.envkit/packages.yaml`
7. `$XDG_CONFIG_HOME/envkit/packages.yaml` (when set) and `~/.config/envkit/packages.yaml`

Use [`envkit config path`](commands/config.md) to inspect which path is active and see every searched location.

## Signal Handling & TTY Behavior

- **Graceful `Ctrl+C` cancellation**: Pressing `Ctrl+C` (or sending `SIGTERM`) cancels the command context so running batch installs and upgrades stop starting new packages and abort active work cleanly. Pressing `Ctrl+C` a second time terminates immediately.
- **TTY color and UI detection**: Colorized bordered tables and Bubbletea progress spinners/bars activate only when stdout/stderr is a terminal (`os.ModeCharDevice`) and `NO_COLOR` is unset or empty. Piped or redirected output automatically switches to plain, parseable text.

## Examples

```sh
# Use an alternate config directory for a dry-run install
envkit --config ~/my-configs/envkit --dry-run packages install

# Short flags: target a direct manifest file
envkit -c ./packages.yaml packages list

# Disable colors explicitly
NO_COLOR=1 envkit packages list

# Check the installed envkit version
envkit -v
```
