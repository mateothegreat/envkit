# Packages

<!-- TOC -->

- [Packages](#packages)
- [envkit packages Commands](#envkit-packages-commands)

<!-- /TOC -->

```yaml
$ envkit packages --help

Manage packages listed in the packages file (opens TUI when run interactively)

Usage:
  envkit packages [flags]
  envkit packages [flags] [command]

Available Commands:
  add         Add a package to the file (interactive wizard when called with no args/flags)
  browse      Interactive TUI dashboard for browsing and managing packages
  doctor      Check manifest validity, provider CLIs, missing binaries, and untrusted brew taps
  edit        Interactively edit an existing package in the packages file
  import      Discover locally installed tools missing from packages.yaml and import them
  install     Install packages (all when no package names; --missing, --provider, or --tags to filter)
  list        List packages from the file
  remove      Remove a package from the file
  search      Search packages and show PATH status and installed version
  status      Show whether packages are installed
  uninstall   Uninstall packages (interactive picker when no args/flags; --all for all)
  upgrade     Upgrade packages (all when none given; supports --provider and --tags)

Flags:
  -h, --help   help for packages

Global Flags:
  -c, --config string   base config directory (or packages file); overrides ENVKIT_PATH and default search (.envkit, ~/.envkit, ~/.config/envkit)
  -n, --dry-run         print commands without executing them
  -w, --workers int     concurrent workers for status and parallel installs (default 10)

Use "envkit packages [command] --help" for more information about a command.
```

# `envkit packages` Commands

| Subcommand                        | Usage                                     | Purpose                                                                                                                                 |
| --------------------------------- | ----------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------- |
| [`add`](add.md)                   | `envkit packages add [name]`              | Validate and insert (or with `--force`, overwrite) a package in `packages.yaml`, or run the interactive wizard                          |
| [`browse`](browse.md)             | `envkit packages browse`                  | Full-screen interactive Bubbletea TUI dashboard with fuzzy filter and single-key actions (default on TTY for `envkit packages`)         |
| [`doctor`](doctor.md)             | `envkit packages doctor`                  | Validate manifest, check provider CLIs, `install_path`, missing binaries, and untrusted Homebrew taps                                   |
| [`edit`](edit.md)                 | `envkit packages edit [name]`             | Interactively edit an existing package entry in `packages.yaml` via Bubbletea                                                           |
| [`import`](import.md)             | `envkit packages import [--provider ...]` | Discover locally installed tools across `brew`, `uvx`, `asdf`, `npm`, `pnpm`, `helm`, `macports`, and `go` missing from `packages.yaml` |
| [`install`](install.md)           | `envkit packages install [package...]`    | Install missing packages (plus transitive dependencies)                                                                                 |
| [`list`](list.md)                 | `envkit packages list [package...]`       | Check installation status and detected versions; print as a table, JSON, or YAML                                                        |
| [`providers`](providers/index.md) | `envkit packages providers`               | Inspect the built-in package providers and their purpose and use cases                                                                  |
| [`remove`](remove.md)             | `envkit packages remove <name>`           | Remove a package entry from `packages.yaml` without uninstalling the binary                                                             |
| [`search`](search.md)             | `envkit packages search [query...]`       | Search packages across all fields, check `PATH`, and detect installed versions                                                          |
| [`status`](status.md)             | `envkit packages status [package...]`     | Print compact 3-column status (`NAME`, `PROVIDER`, `STATUS`)                                                                            |
| [`uninstall`](uninstall.md)       | `envkit packages uninstall [package...]`  | Uninstall packages (interactive multi-select picker when bare; `--all` or filters for batch)                                            |
| [`upgrade`](upgrade.md)           | `envkit packages upgrade [package...]`    | Upgrade selected, filtered, or all packages                                                                                             |
