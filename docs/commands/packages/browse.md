# `envkit packages browse`

Full-screen interactive Bubbletea TUI dashboard for browsing, filtering, and managing packages in `packages.yaml`.

[← Back to `envkit packages` Reference](index.md)

![browse](../../assets/browse.png)

## Usage

```sh
envkit packages browse
# or, on an interactive terminal:
envkit packages
```

[Global flags](../../globals.md) (`--config`, `--dry-run`, `--workers`) apply.

## Keybindings

| Key       | Action                                                             |
| --------- | ------------------------------------------------------------------ |
| `↑` / `↓` | Move cursor through the package list                               |
| `/`       | Open fuzzy filter input (`Esc` closes and clears the filter)       |
| `f`       | Cycle status filter: all → installed → missing                     |
| `a`       | Open the interactive add wizard as an overlay dialog               |
| `i`       | Install the selected package                                       |
| `u`       | Upgrade the selected package (reports current and latest versions) |
| `e`       | Edit the selected package entry in `packages.yaml`                 |
| `d`       | Uninstall the selected package (prompts for confirmation)          |
| `o`       | Open the package's `docs` URL in the default browser               |
| `r`       | Refresh installation status and detected versions                  |
| `Ctrl+C`  | Cancel a running action (press again to quit)                      |
| `q`       | Quit the dashboard                                                 |

## Behavior

- Checks installation status and installed versions asynchronously in the background while keeping the UI responsive.
- Shows package metadata (provider, detected vs. pinned version, executable, tags, description, docs URL, and status) in the detail panel.
- When running `envkit packages` with no subcommand on a non-interactive stream (piped stdin/stdout), Cobra prints help text instead of launching the TUI.
