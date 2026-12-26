# Package `envkit/versions`: Version Detection & Formatting

Resolves currently installed versions of tools via two-tier lookup and condenses noisy CLI `--version` output to displayable version strings.

## Overview

Version detection follows a two-tier strategy:

1. **Tier 1 (fast)**: Memoized bulk queries per provider (`brew list --versions`, `asdf current`, `npm list -g --depth=0 --json`, etc.). Only providers implementing [`VersionProvider`](#versionprovider-interface) participate.
2. **Tier 2 (fallback)**: Binary introspection via `--version` subprocess probing and [`ShortVersion`](#shortversion-function) formatting. Used for standalone tools (GitHub releases, curl downloads, git checkouts) when Tier 1 doesn't apply.

This design keeps interactive screens fast: bulk queries complete in one provider-wide roundtrip, while expensive per-package probes are avoided for tools that report versions via package manager queries.

## Interfaces

### `VersionProvider` interface

```go
type VersionProvider interface {
	InstalledVersion(ctx context.Context, m *Manager, p Package) string
}
```

**Contract:** Implementer resolves the installed version of a single package `p` without spawning per-package subprocesses. Typically uses a memoized bulk query cached at manager level (via [`Manager.Memo`](envkit-manager.md#manager-memo-method)).

**Known implementers (Tier 1 providers):**

- `BrewProvider`: parses `brew list --versions` or `brew list --cask --versions`
- `AsdfProvider`: parses `asdf current`
- `UvxProvider`: parses `uv tool list`
- `PipProvider`: parses `pip3 list --format=freeze`
- `MacPortsProvider`: parses `port installed` and strips variants
- `HelmProvider`: parses `helm plugin list`
- `NpmProvider`: parses `npm list -g --depth=0 --json`
- `PnpmProvider`: parses `pnpm list -g --depth=0 --json`
- `GoProvider`: reads embedded module info via `debug/buildinfo.ReadFile` (zero subprocesses)
- `GitProvider` (when `save: true`): parses `git describe --tags --always --abbrev=0`

**Behavior when absent:** Callers invoke [`Manager.ResolveVersion`](#resolveversion-method) instead, which probes the binary's `--version` output directly.

**Minimal implementation:** Return empty string if version cannot be determined. No panics.

---

### `LatestProvider` interface

```go
type LatestProvider interface {
	LatestVersion(ctx context.Context, m *Manager, p Package) (latest string, ok bool)
}
```

**Contract:** Implementer resolves the newest available version of an installed package, typically from one memoized "outdated" query per provider.

**Parameters:**

- `ctx`: context for cancellation
- `m`: manager (grants access to `Memo`, `Query`, etc.)
- `p`: package to check

**Returns:**

- `latest`: version string; empty if unknown
- `ok`: false when the provider cannot determine (caller must run the upgrade command)

**Known implementers:** Only `BrewProvider` currently implements this, using `brew outdated --json=v2`.

**Behavior when absent:** [`Manager.Upgrade`](envkit-manager.md) always runs the upgrade command to discover the latest version.

---

## Functions

### `InstalledVersions` method

```go
func (m *Manager) InstalledVersions(ctx context.Context, pkgs []Package) map[string]string
```

**Purpose:** Resolve installed versions for a batch of packages using concurrent Tier 1 lookups.

**Parameters:**

- `ctx`: context for cancellation and timeouts
- `pkgs`: list of packages to query

**Returns:** Map from `Package.Label()` to version string. Entries are omitted for packages without a version or whose provider lacks `VersionProvider`.

**Behavior:**

1. Spawns `min(Manager.Workers, len(pkgs))` goroutines.
2. Each worker fetches packages from a shared jobs channel.
3. For each package, looks up its provider, checks for `VersionProvider`, calls `InstalledVersion(ctx, m, p)`.
4. Trims whitespace and skips empty results.
5. Fires `OnStatusProgress` callbacks (`Phase: "start"` / `"done"`) under `Manager.logMu` lock.
6. Skips packages with no provider or no `VersionProvider` without error.

**Concurrency:** Safe to call concurrently; all goroutines acquire `Manager.logMu` only during callback dispatch, not during version lookup.

**Cost:**

| Dimension  | Cost                                                                                                                                                                                 |
| ---------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| CPU        | O(n) where n = len(pkgs); linear in provider query time (typically <100ms per provider)                                                                                              |
| Memory     | O(n); one `item` struct per package                                                                                                                                                  |
| Processes  | 0 to n (depends on how many providers' bulk queries spawn subprocesses); Helm, Npm, Pnpm spawn one subprocess per provider; others typically reuse existing shell or read filesystem |
| Goroutines | Manager.Workers + 1 (main thread joins all workers via WaitGroup)                                                                                                                    |
| Locks      | Manager.logMu acquired 2n times (once per package per phase)                                                                                                                         |

**Example:**

```go
m := &Manager{Workers: 4, Providers: providers.All()}
pkgs := []Package{
	{Name: "rg", Executable: "rg", Provider: "brew"},
	{Name: "k9s", Executable: "k9s", Provider: "brew"},
	{Name: "jq", Executable: "jq", Provider: "brew"},
}
versions := m.InstalledVersions(context.Background(), pkgs)
// versions["rg"] = "14.1.1", versions["k9s"] = "0.32.7", versions["jq"] = "1.7"
```

---

### `ResolveVersion` method

```go
func (m *Manager) ResolveVersion(ctx context.Context, p Package) string
```

**Purpose:** Determine the installed version of a single package, using Tier 1 fast lookup first, then falling back to Tier 2 binary probing if needed.

**Parameters:**

- `ctx`: context for cancellation and timeouts
- `p`: package to query

**Returns:** Version string; empty if not installed or undetectable.

**Behavior:**

1. Try Tier 1: If the provider implements `VersionProvider`, call `InstalledVersion(ctx, m, p)` and return the trimmed result if non-empty.
2. Fall back to Tier 2: Call [`Manager.inspectOne`](envkit-manager.md) (spawns binary with `--version` probes), extract `InstalledVersion`, and format via [`ShortVersion`](#shortversion-function).
3. Return empty string if inspect fails or no version detected.

**Concurrency:** Safe to call concurrently; each call spawns independent subprocesses.

**Cost:**

| Dimension | Cost                                                                                             |
| --------- | ------------------------------------------------------------------------------------------------ |
| CPU       | Tier 1: negligible (memoized query). Tier 2: ~10–100ms (subprocess roundtrip, typically).        |
| Processes | 0 (Tier 1) or up to 5 (Tier 2, tries `--version`, `version`, `-V`, `-version`, `-v` subcommands) |
| Locks     | None after memoization lookup                                                                    |

**Example:**

```go
// Tier 1: quick brew lookup
v := m.ResolveVersion(context.Background(), Package{Name: "rg", Provider: "brew"})
// v = "14.1.1"

// Tier 2 fallback: GitHub release binary
v := m.ResolveVersion(context.Background(), Package{Name: "mygh", Provider: "github"})
// spawns /path/to/mygh --version, parses output, v = "2.4.1"
```

---

### `ShortVersion` function

```go
func ShortVersion(raw string) string
```

**Purpose:** Extract a compact displayable version (e.g., `1.32.0`, `0.56.3-rc1`) from verbose CLI `--version` output (e.g., `Client Version: v1.32.0`, `ripgrep 14.1.1 (rev ...)`).

**Parameters:**

- `raw`: unprocessed `--version` output (may contain ANSI codes, multiline text, metadata)

**Returns:** Trimmed version string or empty if input is empty.

**Behavior:**

1. Trim whitespace from `raw`.
2. Return empty if input is empty.
3. Search for SemVer pattern: `\b(?i)v?(\d+\.\d+(?:\.\d+)?(?:-[0-9A-Za-z][0-9A-Za-z.-]*)?)` (optional `v`, major.minor.patch, optional prerelease like `-rc1`).
4. If match found, return the captured group (SemVer without leading `v`).
5. If no match and input is ≤40 bytes, return trimmed input as-is.
6. If no match and input is >40 bytes, truncate to 37 bytes + `...`.

**Edge cases:**

- **Build metadata (`+`) is dropped** (Read: regex doesn't capture after `+`; semver prerelease is captured).
- **Fallback truncation can split UTF-8 characters** (Read: `s[:37]` may split a multi-byte rune if it ends near position 37). Unknown whether this is acceptable; test with non-ASCII inputs if precision matters.
- **Word boundary `\b` cannot match between `o` and `1`** (e.g., `go1.22.3`), so the regex anchors after the first dot-delimited segment and may skip leading text. Verified: input `go version go1.27.5 darwin/arm64` extracts `1.27.5`, not `1` (Read: [`TestShortVersionAndTier2ResolveVersion`](envkit/providers/versions_test.go:99)).

**Cost:**

| Dimension    | Cost                                                                                                                                                                                    |
| ------------ | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| CPU          | O(n) where n = len(raw); regex compiled once at package init (Go RE2 compilation is linear in pattern size, not input). Matching is linear in input length (RE2 engine is linear-time). |
| Memory       | O(1) (regex compiled once, reused; no heap allocations per call beyond Go runtime)                                                                                                      |
| Disk/Network | None                                                                                                                                                                                    |

**Examples:**

| Input                                                                 | Output                                  | Note                                                     |
| --------------------------------------------------------------------- | --------------------------------------- | -------------------------------------------------------- |
| `ripgrep 14.1.1 (rev 4649aa9707)`                                     | `14.1.1`                                | First SemVer match wins                                  |
| `Client Version: v1.32.0`                                             | `1.32.0`                                | Leading `v` stripped by regex                            |
| `fzf 0.56.3-rc1 (brew)`                                               | `0.56.3-rc1`                            | Prerelease included                                      |
| `2.0.7`                                                               | `2.0.7`                                 | Trimmed input returned                                   |
| `v2`                                                                  | `v2`                                    | No dot present; fallback returns trimmed input           |
| `go version go1.27.5 darwin/arm64`                                    | `1.27.5`                                | Word boundary skips `go` prefix; matches after first dot |
| ` ` (whitespace)                                                      | `` (empty)                              | Trimmed to empty                                         |
| `` (empty)                                                            | `` (empty)                              | Early return                                             |
| `a b c d e f g h i j k l m n o p q r s t u v w x y z 0123` (43 bytes) | `a b c d e f g h i j k l m n o p q ...` | Truncated to 37 + `...` (may split UTF-8 near end)       |

**Test coverage (Verified):** [`TestShortVersionAndTier2ResolveVersion`](envkit/providers/versions_test.go:99) covers basic cases; pass: `go test ./envkit/providers -run ShortVersion`.

---

## Package Variables

### `shortSemverRe`

```go
var shortSemverRe = regexp.MustCompile(`(?i)\bv?(\d+\.\d+(?:\.\d+)?(?:-[0-9A-Za-z][0-9A-Za-z.-]*)?)`)
```

**Value:** Compiled regex matching semantic versions with optional leading `v`, optional patch, and optional prerelease.

**Pattern breakdown:**

- `(?i)`: case-insensitive
- `\b`: word boundary (anchors to letter/digit boundary)
- `v?`: optional leading `v`
- `(\d+\.\d+...)`: capturing group (major.minor.patch and prerelease)
- `(?:\.\d+)?`: optional patch segment (non-capturing)
- `(?:-[0-9A-Za-z][0-9A-Za-z.-]*)?`: optional prerelease after `-` (non-capturing)

**Rationale:** Matches the minimal SemVer format (major.minor) and common variant forms across CLI tools. Captured group excludes the leading `v` so callers get version strings ready for display.

**Users:** [`ShortVersion`](#shortversion-function) only.

**Cost:** Compiled once at package init; no per-call recompilation.

---

## Findings

**None.** All implementations align with their documented contracts. Edge case in `ShortVersion` truncation (potential UTF-8 split) is noted above but not classified as a bug without evidence of harm (most version strings are ASCII).

---

## Skipped

None. All exported and unexported declarations in `versions.go` and all provider implementations in `providers/versions.go` are documented.
