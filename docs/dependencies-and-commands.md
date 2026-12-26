# Dependencies & Post-Install Commands

Use `dependencies` when one tool must finish installing before another begins (even across different package managers), and use `commands` to run shell setup steps such as `git config` or `./install` after installation.

## Quick Example

```yaml
plugins:
  - name: git-lfs
    executable: git-lfs
    provider: brew
    version: latest
  - name: gat
    executable: gat
    provider: go
    url: github.com/koki-develop/gat
    version: latest
    dependencies:
      - name: git-lfs # git-lfs must be installed for this package to be installed
  - name: diff-so-fancy
    executable: diff-so-fancy
    provider: github
    url: so-fancy/diff-so-fancy
    version: latest
    commands:
      - git config --global core.pager "diff-so-fancy | less --tabs=4 -RF" # runs post install
      - git config --global interactive.diffFilter "diff-so-fancy --patch" # runs post install
```

```sh
# Pulls in git-lfs (brew) and waits for it before installing gat (go)
envkit packages install gat
```

## Configuration & Options Reference

| Feature                     | YAML Field                      | CLI Flag (`add`)                  | CLI Flag (`install`)              | Persists on `install`                     |
| --------------------------- | ------------------------------- | --------------------------------- | --------------------------------- | ----------------------------------------- |
| Dependencies                | `dependencies: [{ name: ... }]` | `--dependency` (repeatable / CSV) | `--dependency` (repeatable / CSV) | Yes (when non-dry-run succeeds)           |
| Post-install commands       | `commands: [...]`               | `--command` (repeatable array)    | `--command` (repeatable array)    | Yes (when non-dry-run succeeds)           |
| Sudo execution              | `sudo: true`                    | `--sudo`                          | `--sudo`                          | Yes (when non-dry-run succeeds)           |
| Force reinstall & overwrite | —                               | `--force`                         | —                                 | Overwrites YAML entry via `UpsertPackage` |

## Variations & Common Patterns

### 1. Cross-Provider Transitive Dependencies

If package `a` (`git`) depends on `b` (`go`), which depends on `c` (`brew`):

```sh
envkit packages install a
```

- `Config.SelectWithDeps([]string{"a"})` expands and topologically sorts `[c, b, a]`.
- `Manager.Install` runs the `brew`, `go`, and `git` provider groups concurrently, while per-package `depGate` channels block `b` until `c` completes and block `a` until `b` completes.
- If `c` is already installed, `c`'s gate closes cleanly and `b` starts immediately.

### 2. Same-Provider Dependencies in Serial Providers

When both dependent and dependency use a serial provider (`brew`, `npm`, or `pnpm`), `Manager.Install` calls `topoSort` before grouping packages by provider. Even if the dependent appears earlier in `packages.yaml`, the single worker processes the dependency first and never deadlocks.

### 3. Dependency Failure Propagation

When a dependency fails (either in `Provider.Install` or in one of its post-install `commands`):

- Its `depGate` closes with the failure error.
- Every dependent waiting on that gate fails immediately with `dependency "<dep>" failed` without invoking the dependent's provider.
- Unrelated packages in the same run continue normally; all errors are printed together at the end.

### 4. Post-Install Commands on Fresh Install vs. Already Installed

- **Fresh install**: After `Provider.Install` succeeds, `envkit` runs every string in `p.Commands` in order via `sh -c <cmd>` (or `sudo sh -c <cmd>` when `p.Sudo` is `true`).
- **Already installed (no** `--command` **on CLI)**: `p.Commands` are skipped so repeated `envkit packages install` runs stay fast and idempotent.
- **Already installed (explicit** `--command` **passed on CLI)**: Only the explicitly supplied CLI commands run (via `Manager.ExtraCommands`), and if they succeed in a non-dry-run invocation they are appended (deduplicated) to `commands:` in `packages.yaml`.

### 5. Running Installer Commands With `--sudo`

```sh
# Add a git package whose ./install script requires root privileges
envkit packages add goto \
  --provider git \
  --url https://github.com/iridakos/goto.git \
  --command './install' \
  --sudo \
  --install
```

Execution sequence:

1. `git clone https://github.com/iridakos/goto.git <tmpDir>/goto` runs as the regular user.
2. `sudo sh -c ./install` runs inside `<tmpDir>/goto` with `stdin` attached for password prompts.
3. `<tmpDir>` is removed on completion.
4. `goto` is written to `packages.yaml` with `sudo: true`.

### 6. Reinstalling and Running Commands With `packages add --force`

```sh
envkit packages add diff-so-fancy \                                                 in zsh at
  --provider brew \
  --package diff-so-fancy \
  --command 'git config --global core.pager "diff-so-fancy | less --tabs=4 -RF"' \
  --force
```

- `--force` ignores that `diff-so-fancy` already exists in `packages.yaml`.
- `--force` implies installation even when `--install` is omitted.
- `Manager.Force["diff-so-fancy"] = true` bypasses `isInstalled` so the provider reinstalls and all `commands` run, while any dependencies of `diff-so-fancy` are not forced and still skip if already installed.
- On success, `UpsertPackage` replaces the existing entry in `packages.yaml`.

## How It Works / Order of Operations

During `Manager.Install(ctx, pkgs)`:

1. `topoSort(pkgs)` orders dependencies before dependents and rejects cycles.
2. A `depGate` (`sync.Once` + `done chan struct{}` + `err error`) is allocated for each package in the run.
3. Packages are grouped by `Provider`; each group runs in a goroutine (`1` worker for `SerialProvider`, up to `min(workers, len(group))` otherwise).
4. Inside `runOne` for each package `p`:
   1. `waitDeps` blocks until all in-run dependencies close their gates (or `ctx` cancels). If any dependency recorded an error, `runOne` fails immediately.
   2. `m.provider(p)` resolves the provider (`errNoProvider` if empty).
   3. Unless `m.Force[p.Label()]` is true, `m.isInstalled(ctx, prov, p)` checks `PATH` then `prov.Status`. If installed, runs `m.ExtraCommands[p.Label()]` if present, otherwise returns `errAlreadyInstalled`.
   4. Calls `prov.Install(ctx, m, p)`.
   5. Unless `prov` implements `CommandRunnerProvider` with `HandlesCommands(p) == true` (used by `GitProvider` so commands run inside the checkout before temp-dir cleanup), calls `m.RunCommandsInDir(ctx, "", p.Commands, p.Sudo)`.
   6. Signals `p`'s `depGate` (`nil` for success, `errAlreadyInstalled`, or `errNoProvider`; real errors otherwise).
   7. Writes one progress line via `m.report`.

## Edge Cases & Gotchas

- **Quote** `--command` **values in your shell**: `--command` uses `pflag.StringArrayVar`, which preserves commas inside a command string, but your shell still splits unquoted spaces and pipes before `envkit` sees the arguments. Always wrap each command in single quotes: `--command 'git config --global core.pager "diff-so-fancy | less --tabs=4 -RF"'`.
- **Cycle checks happen before installing**: Both `packages add --force` and `packages install --dependency` validate the full candidate manifest (including cycle detection) before running any provider or mutating `packages.yaml`.
- **No partial persistence on failure**: If either `Provider.Install` or any post-install `command` exits non-zero, `packages add` does not write the entry and `packages install` does not persist `--dependency`, `--command`, or `--sudo` to `packages.yaml`.
- **Commands execute sequentially per package**: Multiple entries under `commands:` run one after another; the first non-zero exit stops remaining commands for that package and marks the package failed.
- **Sudo does not elevate package managers like** `brew`: `sudo: true` wraps `commands:` (`sudo sh -c ...`) and `curl` downloads/scripts (`sudo <interpreter> <script>` or `sudo curl`/`sudo chmod`). It does not run `brew`, `asdf`, `go`, `git clone`, `npm`, or `pnpm` as root.
