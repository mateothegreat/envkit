# Go Library API

The core engine lives in `github.com/mateo/envkit/envkit` and concrete package manager backends live in `github.com/mateo/envkit/envkit/providers`. Separating the packages avoids import cycles and lets callers inject custom providers or fake command runners in tests.

## Quick Example

```go
package main

import (
	"context"
	"fmt"
	"os"

	"github.com/mateo/envkit/envkit"
	"github.com/mateo/envkit/envkit/providers"
)

func main() {
	cfg, err := envkit.Load("packages.yaml")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	provs := providers.All()
	if err := cfg.Validate(provs); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	pkgs, err := cfg.SelectWithDeps([]string{"fzf-tab"})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	mgr := &envkit.Manager{
		Providers:   provs,
		InstallPath: cfg.InstallPath,
		Workers:     envkit.DefaultWorkers,
		Progress:    os.Stdout,
		Log:         os.Stderr,
	}
	if err := mgr.Install(context.Background(), pkgs); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
```

## Configuration & Options Reference

### Key Exported Types (`envkit`)

| Symbol                  | Kind      | Purpose                                                                                                                    |
| ----------------------- | --------- | -------------------------------------------------------------------------------------------------------------------------- |
| `Config`                | struct    | Top-level manifest (`InstallPath`, `Plugins []Package`)                                                                    |
| `Package`               | struct    | Single tool entry with helper methods `Label()`, `VersionOrLatest()`, `PkgName()`, `BinName()`                             |
| `Dependency`            | struct    | `{ Name string }` referencing another `Package.Label()`                                                                    |
| `Manager`               | struct    | Orchestrates `Install`, `Upgrade`, `Uninstall`, `Status`, `Exec`, `ExecInDir`, `Query`, `Memo`, `RunCommandsInDir`, `Logf` |
| `StatusResult`          | struct    | `{ Package, Installed bool, Err error }` returned by `Manager.Status`                                                      |
| `InspectResult`         | struct    | `{ Package, InPath bool, Path, InstalledVersion string }` returned by `Manager.Inspect`                                    |
| `Provider`              | interface | Required contract: `Install`, `Upgrade`, `Uninstall`, `Status`                                                             |
| `SerialProvider`        | interface | Optional: `Serial() bool` limits a provider group to 1 worker during `Install`                                             |
| `URLChecker`            | interface | Optional: `CheckURL(p Package) error` invoked by `Config.Validate`                                                         |
| `CommandRunnerProvider` | interface | Optional: `HandlesCommands(p Package) bool` signals the provider runs `p.Commands` itself                                  |
| `Runner`                | interface | `Run(ctx, name, args...) (string, error)` external command abstraction                                                     |
| `DirRunner`             | interface | Optional: `RunInDir(ctx, dir, name, args...) (string, error)`                                                              |
| `ExecRunner`            | struct    | Production `Runner` / `DirRunner` backed by `os/exec.CommandContext` (`Stdin`, `Stdout`, `Stderr`, `Dir`)                  |

### Exported Built-in Providers (`envkit/providers`)

| Type               | Registry Key | Optional Interfaces Implemented       |
| ------------------ | ------------ | ------------------------------------- |
| `AsdfProvider`     | `"asdf"`     | —                                     |
| `BrewProvider`     | `"brew"`     | `SerialProvider`, `URLChecker`        |
| `GoProvider`       | `"go"`       | `URLChecker`                          |
| `NpmProvider`      | `"npm"`      | `SerialProvider`, `URLChecker`        |
| `PnpmProvider`     | `"pnpm"`     | `SerialProvider`, `URLChecker`        |
| `CurlProvider`     | `"curl"`     | `URLChecker`                          |
| `GitHubProvider`   | `"github"`   | `URLChecker`                          |
| `GitProvider`      | `"git"`      | `URLChecker`, `CommandRunnerProvider` |
| `HelmProvider`     | `"helm"`     | `URLChecker`                          |
| `MacPortsProvider` | `"macports"` | `SerialProvider`, `URLChecker`        |
| `PipProvider`      | `"pip"`      | `SerialProvider`, `URLChecker`        |
| `UvxProvider`      | `"uvx"`      | `URLChecker`                          |

### `Manager` Fields

| Field           | Type                           | Default When Zero                  | Description                                                               |
| --------------- | ------------------------------ | ---------------------------------- | ------------------------------------------------------------------------- |
| `Runner`        | `Runner`                       | `ExecRunner{}` (capture-only)      | Executes external commands                                                |
| `DryRun`        | `bool`                         | `false`                            | Logs `Exec`/`ExecInDir` without invoking `Runner`; `Query` still executes |
| `Log`           | `io.Writer`                    | `nil` (discarded)                  | Receives `Logf` lines (including dry-run commands)                        |
| `Providers`     | `map[string]Provider`          | `nil`                              | Provider registry (typically `providers.All()`)                           |
| `Progress`      | `io.Writer`                    | `nil` (suppressed)                 | Receives one timestamped line per package plus install summary            |
| `Color`         | `bool`                         | `false`                            | Enables ANSI color escapes on `Progress` output                           |
| `Workers`       | `int`                          | `DefaultWorkers` (`10`)            | Concurrency limit for `Status` and non-serial `Install` groups            |
| `LookPath`      | `func(string) (string, error)` | `exec.LookPath`                    | Override in tests to isolate from host `PATH`                             |
| `InstallPath`   | `string`                       | `""` (`~/.local/bin` in providers) | Default target directory for `curl`, `github`, and saved `git`            |
| `ExtraCommands` | `map[string][]string`          | `nil`                              | Per-package CLI commands executed even when already installed             |
| `Force`         | `map[string]bool`              | `nil`                              | Per-package labels forced to reinstall and run `p.Commands`               |

### Manifest Functions (`envkit`)

| Function                                | Behavior                                                                                               |
| --------------------------------------- | ------------------------------------------------------------------------------------------------------ |
| `Load(file)`                            | Reads and unmarshals `file` into `*Config` (does not run `Validate`)                                   |
| `(*Config).Validate(providers)`         | Validates labels, duplicates, providers, `URLChecker`, `interpreter`/`save`, dependencies, and cycles  |
| `(*Config).Select(names)`               | Filters `Plugins` in order of `names` (all when `names` is empty)                                      |
| `(*Config).SelectWithDeps(names)`       | Expands transitive dependencies and returns a topologically sorted slice                               |
| `FilterByTags(pkgs, tags)`              | Filters packages declaring any tag in `tags` (case-insensitive)                                        |
| `SearchPackages(pkgs, queries, tags)`   | Filters packages by `tags` and substring `queries` across all manifest fields                          |
| `AddPackage(file, p)`                   | Appends `p` (returning error wrapping `ErrPackageExists` on duplicate), sorts ascending, preserves AST |
| `UpsertPackage(file, p)`                | Replaces matching `Label()` or appends `p`, sorts ascending, preserves AST                             |
| `RemovePackage(file, name)`             | Removes entry matching `name` from `plugins`, preserves AST                                            |
| `AddDependencies(file, pkgNames, deps)` | Appends deduplicated dependencies to each package in `pkgNames`, preserves AST                         |
| `AddCommands(file, pkgNames, cmds)`     | Appends deduplicated post-install commands to each package in `pkgNames`, preserves AST                |
| `SetSudo(file, pkgNames, sudo)`         | Sets `sudo: true` or removes the `sudo` key on each package in `pkgNames`, preserves AST               |
| `IsNoProvider(err)`                     | Reports whether `err` indicates an empty `Package.Provider` skip                                       |

## Variations & Common Patterns

### 1. Implementing a Custom Provider

```go
package myproviders

import (
	"context"
	"errors"

	"github.com/mateo/envkit/envkit"
)

type CargoProvider struct{}

func (CargoProvider) Serial() bool { return false }

func (CargoProvider) CheckURL(p envkit.Package) error {
	if p.URL != "" {
		return errors.New("cargo does not accept url")
	}
	return nil
}

func (CargoProvider) Install(ctx context.Context, m *envkit.Manager, p envkit.Package) error {
	args := []string{"install", p.PkgName()}
	if v := p.VersionOrLatest(); v != "latest" {
		args = append(args, "--version", v)
	}
	_, err := m.Exec(ctx, "cargo", args...)
	return err
}

func (c CargoProvider) Upgrade(ctx context.Context, m *envkit.Manager, p envkit.Package) error {
	return c.Install(ctx, m, p)
}

func (CargoProvider) Uninstall(ctx context.Context, m *envkit.Manager, p envkit.Package) error {
	_, err := m.Exec(ctx, "cargo", "uninstall", p.PkgName())
	return err
}

func (CargoProvider) Status(ctx context.Context, m *envkit.Manager, p envkit.Package) (bool, error) {
	out, err := m.Memo("cargo install --list", func() (string, error) {
		return m.Query(ctx, "cargo", "install", "--list")
	})
	if err != nil {
		return false, nil
	}
	return len(out) > 0, nil
}
```

Register it alongside built-ins:

```go
provs := providers.All()
provs["cargo"] = myproviders.CargoProvider{}
```

### 2. Deterministic Unit Testing With a Fake `Runner` and `LookPath`

```go
package envkit_test

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/mateo/envkit/envkit"
	"github.com/mateo/envkit/envkit/providers"
)

type stubRunner struct {
	calls []string
}

func (s *stubRunner) Run(_ context.Context, name string, args ...string) (string, error) {
	s.calls = append(s.calls, name+" "+strings.Join(args, " "))
	return "", nil
}

func TestBrewInstall(t *testing.T) {
	r := &stubRunner{}
	m := &envkit.Manager{
		Runner:    r,
		Providers: providers.All(),
		LookPath:  func(string) (string, error) { return "", os.ErrNotExist },
	}
	err := m.Install(context.Background(), []envkit.Package{
		{Name: "ripgrep", Executable: "rg", Provider: "brew"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.calls) == 0 || r.calls[len(r.calls)-1] != "brew install ripgrep" {
		t.Fatalf("unexpected calls: %v", r.calls)
	}
}
```

## How It Works / Order of Operations

- **`Exec` vs. `Query`**: Providers call `Manager.Exec` / `Manager.ExecInDir` for mutations (skipped when `DryRun` is `true`, logged to `Log`) and `Manager.Query` for read-only inspection (always executed even in `DryRun`, with streaming writers stripped when `Runner` is an `ExecRunner` so status probes never leak onto stdout).
- **`Memo`**: `Manager.Memo(key, fn)` holds `memoMu` across the first call for `key` so concurrent goroutines requesting `brew list --versions` share one subprocess invocation.

## Edge Cases & Gotchas

- **Do not copy `Manager` after first use**: `Manager` embeds `sync.Mutex` fields (`logMu`, `memoMu`). Always pass `*envkit.Manager`.
- **Running tests in this repository**: Run `go test -race ./...` from the repository root. Note that `makefile`'s `test` target invokes `gotestsum ... .` on the root directory, which contains no Go files (`./...` is required for `go test`).
- **Joined multi-errors**: `Manager.Install`, `Upgrade`, and `Uninstall` join per-provider errors which themselves join per-package errors via `errors.Join`. Callers inspecting leaf errors should unwrap recursively (as `cmd/envkit/packages/action.go` does in `flatten`).
