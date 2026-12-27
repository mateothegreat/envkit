// Package orchestration for installing, upgrading, removing, and inspecting
// tools declared in packages.yaml.
//
// How a run unfolds:
//
//  1. Backends implement [Provider] (and optional capability interfaces such
//     as [SerialProvider], [CommandRunnerProvider], [VersionProvider], and
//     [LatestProvider]) to translate lifecycle actions into CLI commands.
//  2. [Manager] schedules work across those providers—running independent
//     providers in parallel, serializing lock-sensitive package managers, and
//     enforcing inter-package dependencies during installation.
//  3. Shared execution helpers (runGroup, runOne, depGate) handle worker
//     pools, Ctrl+C cancellation draining, and cross-provider barriers, while
//     [Manager.Memo] deduplicates expensive read-only probes across workers.
//  4. Every external command crosses one boundary: [Manager.Exec] and
//     [Manager.ExecInDir] log and dry-run-gate mutations, while [Manager.Query]
//     captures silent read-only probes. Outcomes flow through tracker into
//     [Manager.Progress] and [Manager.OnProgress]/[Manager.OnStatusProgress]
//     under a single mutex (logMu).
//
// Read this file top-to-bottom as a progression from contracts to execution:
// provider interfaces first, then [Manager] and its memo cache, then the
// lifecycle actions (see [Manager.Install] and [Manager.Upgrade] for full
// walkthroughs of the two most intricate flows), then the shared worker engine,
// progress reporting, and finally the subprocess boundary.

package envkit

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// Provider is the backend contract for a single package manager (built-ins in
// envkit/providers: asdf, brew, go, npm, pnpm, curl, github, git, helm,
// macports, pip, and uvx).
//
// A provider stays small and stateless by delegating all subprocess I/O to
// [Manager]: mutations go through [Manager.Exec] or [Manager.ExecInDir] (so
// dry-run gating and command logging apply automatically), and read-only checks
// go through [Manager.Query] (paired with [Manager.Memo] for bulk queries).
//
// Methods may be called concurrently from multiple worker goroutines unless the
// provider also implements [SerialProvider] returning true. Additional
// capabilities are opted into via [CommandRunnerProvider], [URLChecker],
// [VersionProvider], and [LatestProvider].
type Provider interface {
	// Install installs p using m. [Manager.Install] calls this only when p is
	// forced via [Manager.Force] or not already detected as installed.
	Install(ctx context.Context, m *Manager, p Package) error
	// Upgrade updates an already-installed package p to its configured version
	// (or latest).
	Upgrade(ctx context.Context, m *Manager, p Package) error
	// Uninstall removes p through the backend.
	Uninstall(ctx context.Context, m *Manager, p Package) error
	// Status reports whether p is installed according to the backend. Called
	// only when p's executable is not already found on PATH.
	Status(ctx context.Context, m *Manager, p Package) (bool, error)
}

// SerialProvider marks a [Provider] whose mutating commands cannot safely
// overlap for the same package manager (for example brew, npm, pnpm, pip, and
// macports contend on global locks or shared caches).
//
// When Serial returns true, [Manager.Install] and [Manager.Upgrade] cap that
// provider's worker pool to 1 while still running other providers concurrently.
type SerialProvider interface {
	// Serial reports whether Install and Upgrade must run this provider's
	// packages one at a time instead of fanning out across [Manager.Workers].
	Serial() bool
}

// CommandRunnerProvider marks a [Provider] that runs [Package.Commands] itself
// during Install (used by GitProvider so setup commands run inside the cloned
// checkout before cleanup). When HandlesCommands returns true, [Manager.Install]
// skips running p.Commands after [Provider.Install] returns.
type CommandRunnerProvider interface {
	// HandlesCommands reports whether the provider already executes p.Commands
	// as part of Install.
	HandlesCommands(p Package) bool
}

// Internal sentinels returned by step functions so runOne and report classify
// expected skips without treating them as failures or blocking dependent gates.
var (
	// errNoProvider marks a package with an empty Provider field (testable
	// outside this package via [IsNoProvider]).
	errNoProvider = errors.New("no provider")
	// errAlreadyInstalled marks a package skipped by Install because it is
	// already present on PATH or in its provider.
	errAlreadyInstalled = errors.New("already installed")
	// errNotInstalled marks a package skipped by Upgrade because it is not
	// currently installed.
	errNotInstalled = errors.New("not installed")
)

// Manager orchestrates package installation, upgrades, uninstallation, status
// checks, PATH inspection, and version lookups across a map of [Provider]
// backends.
//
// Lifecycle: configure exported fields before starting an action, then leave
// them immutable while the action runs. Because Manager holds internal mutexes
// (logMu, memoMu) and a read-only query cache (memos), never copy a Manager
// after first use. [Manager.Install] keeps memos warm for the duration of the
// run and does not clear them afterward, so construct a fresh Manager if you
// need post-install status or version queries in the same process.
//
// Zero value: Runner defaults to a capture-only [ExecRunner], LookPath defaults
// to [os/exec.LookPath], Workers defaults to [DefaultWorkers], and nil
// Log/Progress writers discard output. However, Providers must be populated
// (typically with providers.All()) or any package with a Provider fails as
// unsupported.
//
// Concurrency: all writes to Log and Progress, all OnProgress and
// OnStatusProgress callbacks, and internal tracker updates are serialized under
// logMu.
type Manager struct {
	// Runner executes external commands. Nil defaults to a capture-only
	// [ExecRunner].
	Runner Runner
	// DryRun logs mutating commands in [Manager.Exec] and [Manager.ExecInDir]
	// without running them. Read-only probes via [Manager.Query] still run so
	// status checks and version lookups reflect real host state.
	DryRun bool
	// Log receives diagnostic lines from [Manager.Logf] (and [Manager.Infof]
	// when Progress is nil). Nil discards output.
	Log io.Writer
	// Providers maps manifest provider names (such as "brew" or "asdf") to
	// their [Provider] implementations, typically providers.All(). Injecting
	// the map here avoids an import cycle between envkit and envkit/providers.
	Providers map[string]Provider
	// Progress receives [Manager.Install]'s closing summary, [Manager.Infof]
	// lines, and—when Verbose is true—timestamped per-package start and finish
	// lines. Nil suppresses progress output.
	Progress io.Writer
	// Verbose turns on timestamped per-package start/done lines on Progress.
	// Leave false for quiet runs or TUI frontends that subscribe to OnProgress.
	Verbose bool
	// Color enables ANSI escape codes on Progress lines and Install's summary.
	// Typically enabled only when Progress is a TTY and NO_COLOR is unset.
	Color bool
	// Workers caps concurrency for [Manager.Status], [Manager.Inspect],
	// [Manager.InstalledVersions], and non-serial provider groups in
	// [Manager.Install] and [Manager.Upgrade]. Values <= 0 use [DefaultWorkers].
	Workers int
	// LookPath overrides [os/exec.LookPath] for PATH checks; tests set this to
	// isolate runs from tools installed on the host.
	LookPath func(file string) (string, error)

	// logMu serializes Log/Progress writes, OnProgress/OnStatusProgress
	// callbacks, and tracker mutations across concurrent workers.
	logMu sync.Mutex

	// memoMu guards memos so bulk read-only provider queries execute once per
	// Manager lifetime (or until resetMemos clears them).
	memoMu sync.Mutex
	memos  map[string]memoResult

	// InstallPath overrides the default "~/.local/bin" destination used by
	// curl, github, and saved git providers unless [Package.Target] is set.
	InstallPath string

	// ExtraCommands maps package labels to explicit post-install shell commands
	// passed on the CLI. When [Manager.Install] sees an already-installed
	// package (not in Force), it runs ExtraCommands instead of skipping the
	// package; freshly installed or forced packages run [Package.Commands].
	ExtraCommands map[string][]string

	// Force maps package labels that [Manager.Install] must reinstall (and run
	// [Package.Commands] for) even when already detected as installed.
	Force map[string]bool

	// OnProgress receives structured "start" and "done" [ProgressEvent] values
	// during Install, Upgrade, and Uninstall. Invoked synchronously under logMu.
	OnProgress func(ProgressEvent)

	// OnStatusProgress receives "start" and "done" [ProgressEvent] values
	// during [Manager.Status] and [Manager.InstalledVersions]. Invoked
	// synchronously under logMu.
	OnStatusProgress func(ProgressEvent)
}

// ProgressEvent reports a single package lifecycle transition to
// [Manager.OnProgress] (Install, Upgrade, Uninstall) or
// [Manager.OnStatusProgress] (Status, InstalledVersions).
//
// Callbacks run synchronously while logMu is held, so they must return quickly
// and must never call back into methods that acquire logMu (such as
// [Manager.Logf] or [Manager.Infof]).
type ProgressEvent struct {
	// Action is "install", "upgrade", or "uninstall" for OnProgress events,
	// and empty for OnStatusProgress events.
	Action string
	// Phase is "start" when a package begins or "done" when it finishes.
	Phase string // "start" or "done"
	// Package is the manifest entry being processed.
	Package Package
	// Status is set on "done" events: "installed", "upgraded", "uninstalled",
	// "already installed", "not installed", "skipped", "failed", or
	// [StatusAlreadyLatest] (empty for InstalledVersions and when Status fails
	// provider lookup).
	Status string
	// FromVersion and ToVersion capture the installed version before and after
	// an Upgrade step. Both are empty for other actions, dry runs, or unknown
	// versions.
	FromVersion string
	ToVersion   string
	// Err holds the raw step error on OnProgress "done" events, including
	// internal skip sentinels such as errAlreadyInstalled.
	Err error
	// ProvDone and ProvTotal track progress within Package's provider group
	// (zero on OnStatusProgress events).
	ProvDone  int
	ProvTotal int
	// TotalDone and Total track progress across the whole run (zero on
	// OnStatusProgress events).
	TotalDone int
	Total     int
}

// StatusAlreadyLatest is the [ProgressEvent.Status] reported when an upgrade
// finds the package already at its latest (or pinned) version.
const StatusAlreadyLatest = "already latest"

// resetMemos drops all cached [Manager.Memo] entries under memoMu so subsequent
// read-only probes observe host changes (invoked by [Manager.Upgrade] after a
// successful upgrade).
func (m *Manager) resetMemos() {
	m.memoMu.Lock()
	defer m.memoMu.Unlock()
	m.memos = nil
}

type memoResult struct {
	out string
	err error
}

// Memo runs fn once per unique key on m and caches both its stdout and error
// for subsequent callers (until [Manager.Upgrade] clears the cache).
//
// Providers use Memo to share slow bulk probes—such as `brew list --versions`
// or `brew outdated --json=v2`—across concurrent worker goroutines instead of
// spawning the same subprocess N times.
//
// Locking caveat: memoMu stays locked while fn executes, so fn must never call
// m.Memo recursively (deadlock) and lookups for other keys wait until an
// in-flight miss finishes. Both successes and errors are cached.
//
// Example:
//
//	out, err := m.Memo("brew list --versions", func() (string, error) {
//		return m.Query(ctx, "brew", "list", "--versions")
//	})
func (m *Manager) Memo(key string, fn func() (string, error)) (string, error) {
	m.memoMu.Lock()
	defer m.memoMu.Unlock()
	if r, ok := m.memos[key]; ok {
		return r.out, r.err
	}
	if m.memos == nil {
		m.memos = make(map[string]memoResult)
	}
	out, err := fn()
	m.memos[key] = memoResult{out, err}
	return out, err
}

// DefaultWorkers is the worker pool size used when [Manager.Workers] is <= 0.
const DefaultWorkers = 10

// StatusResult pairs a [Package] with the outcome of [Manager.Status]. The
// zero value represents an uninstalled package with no lookup error.
type StatusResult struct {
	Package Package
	// Installed is true when the executable resolved on PATH or [Provider.Status]
	// reported it installed.
	Installed bool
	// Err holds any provider lookup or status error, including the unexported
	// no-provider sentinel testable via [IsNoProvider].
	Err error
}

// Install installs every package in pkgs that is missing (or forced via
// [Manager.Force]), running independent providers in parallel while honoring
// inter-package dependencies and per-provider serialization.
//
// Callers pass a flat slice—typically from [Config.SelectWithDeps]—and Install
// handles ordering, parallelism, fast PATH skip checks, post-install shell
// commands, progress reporting, and error aggregation.
//
// # How an install run unfolds (full detail)
//
// 1. Topological sort and dependency gates:
//
// Install first calls topoSort(pkgs). If pkgs contains a dependency cycle,
// Install aborts immediately before running any command. Otherwise it allocates
// one one-shot depGate per package label in the sorted order; dependencies not
// present in pkgs are treated as already satisfied and have no gate.
//
// 2. Grouping by provider and sizing worker pools:
//
// Sorted packages are partitioned by Package.Provider (preserving first-seen
// provider order), and each provider group runs in its own goroutine. If a
// provider implements [SerialProvider] returning true (brew, npm, pnpm, pip,
// macports), its group gets 1 worker so its package manager's global lock is
// never contended; every other provider fans out up to min(workers, len(group)).
//
// Because topoSort runs *before* partitioning, every same-provider dependency
// precedes its dependent inside that provider's slice. This invariant is
// load-bearing for serial providers. Consider a cross-provider chain:
//
//	A (brew, serial) <- B (go, parallel) <- C (brew, serial)
//
// topoSort guarantees brew receives [A, C] rather than [C, A]:
//   - brew's single worker installs A and closes A's depGate with nil.
//   - go's worker—blocked in waitDeps on A—wakes up, installs B, and closes
//     B's depGate.
//   - brew's worker moves to C, waits on B's depGate (not A's, which is done),
//     and installs C once B succeeds.
//
// Had C appeared before A in brew's slice, C would occupy brew's sole worker
// waiting on B -> A while A waited for brew's worker—an instant deadlock. Note
// that while C waits on cross-provider dependency B, brew's single worker is
// parked on waitDeps until B finishes or ctx cancels.
//
// 3. Per-package execution inside runOne:
//
// Before touching the provider, runOne waits on all in-run dependency gates via
// waitDeps. If any dependency failed with a real error, runOne fails the
// dependent immediately (`dependency "<name>" failed`) without invoking its
// provider. Once gates clear, the step branches as follows:
//   - Already installed (PATH check, then [Provider.Status]) and not in
//     [Manager.Force]: if [Manager.ExtraCommands] has commands for p.Label(),
//     run them via [Manager.RunCommandsInDir]; otherwise skip with
//     errAlreadyInstalled.
//   - Missing or forced: invoke [Provider.Install]. On success, run
//     [Package.Commands] via [Manager.RunCommandsInDir] unless the provider
//     implements [CommandRunnerProvider] with HandlesCommands(p) == true (for
//     example GitProvider, which runs them inside the cloned checkout).
//
// 4. Gate signaling, cancellation, and error propagation:
//
// Skip sentinels (errNoProvider, errAlreadyInstalled, errNotInstalled) close
// the package's depGate with nil so dependents still unblock—an already-present
// dependency satisfies downstream packages. Real errors close the gate with that
// error so dependents fail fast. On ctx cancellation (Ctrl+C), waitDeps
// unblocks via ctx.Done() and runGroup/each drain queued packages without
// starting them.
//
// 5. Summary and memo cache lifetime:
//
// Once every provider group finishes, Install writes a closing summary line to
// [Manager.Progress] (when non-nil, regardless of [Manager.Verbose]) and
// returns all real failures combined via [errors.Join]. Install does not clear
// [Manager.Memo] entries; construct a fresh Manager if you need post-install
// status or version queries in the same process.
//
// Arguments:
//   - ctx: controls cancellation across dependency waits, status checks,
//     provider installs, and post-install commands.
//   - pkgs: packages to install; nil or empty is a no-op returning nil.
//
// Returns nil when every package succeeds or is skipped, a cycle error if
// topoSort fails, or an [errors.Join] error wrapping each package failure.
//
// Example:
//
//	pkgs, err := cfg.SelectWithDeps(nil)
//	if err != nil {
//		return err
//	}
//	if err := mgr.Install(ctx, pkgs); err != nil {
//		return err
//	}
func (m *Manager) Install(ctx context.Context, pkgs []Package) error {
	ordered, err := topoSort(pkgs)
	if err != nil {
		return err
	}
	gates := make(map[string]*depGate, len(ordered))
	for _, p := range ordered {
		gates[p.Label()] = &depGate{done: make(chan struct{})}
	}
	groups := make(map[string][]Package)
	var names []string
	for _, p := range ordered {
		if _, ok := groups[p.Provider]; !ok {
			names = append(names, p.Provider)
		}
		groups[p.Provider] = append(groups[p.Provider], p)
	}
	errs := make([]error, len(names))
	tr := newTracker(ordered)
	var wg sync.WaitGroup
	for i, name := range names {
		group := groups[name]
		workers := 1
		if !m.isSerial(name) {
			workers = min(m.workers(), len(group))
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = m.runGroup(ctx, "install", group, workers, func(
				ctx context.Context, prov Provider, p Package,
			) error {
				if !m.Force[p.Label()] && m.isInstalled(ctx, prov, p) {
					if explicit := m.ExtraCommands[p.Label()]; len(explicit) > 0 {
						return m.RunCommandsInDir(ctx, "", explicit, p.Sudo)
					}
					return errAlreadyInstalled
				}
				if err := prov.Install(ctx, m, p); err != nil {
					return err
				}
				if crp, ok := prov.(CommandRunnerProvider); ok && crp.HandlesCommands(p) {
					return nil
				}
				return m.RunCommandsInDir(ctx, "", p.Commands, p.Sudo)
			}, tr, gates)
		}()
	}
	wg.Wait()
	m.printSummary(tr)
	return errors.Join(errs...)
}

// RunCommandsInDir runs each shell command in cmds sequentially inside dir via
// `sh -c` (or `sudo sh -c` when sudo is true), routing through
// [Manager.ExecInDir] so dry-run mode and logging match provider commands.
//
// Shared by [Manager.Install] (for [Package.Commands] and
// [Manager.ExtraCommands]) and [CommandRunnerProvider] backends (such as
// GitProvider). Stops at the first failure, wrapping it as
// `command "<cmd>": <err>`. Empty dir inherits the current working directory;
// empty cmds is a no-op returning nil.
//
// Example:
//
//	err := mgr.RunCommandsInDir(ctx, "/tmp/repo", []string{"./install.sh"}, false)
func (m *Manager) RunCommandsInDir(
	ctx context.Context,
	dir string,
	cmds []string,
	sudo bool,
) error {
	for _, c := range cmds {
		var err error
		if sudo {
			_, err = m.ExecInDir(ctx, dir, "sudo", "sh", "-c", c)
		} else {
			_, err = m.ExecInDir(ctx, dir, "sh", "-c", c)
		}
		if err != nil {
			return fmt.Errorf("command %q: %w", c, err)
		}
	}
	return nil
}

// depGate is a one-shot completion barrier used by Install to coordinate
// cross-provider dependencies; dependents wait on done, then inspect err.
type depGate struct {
	once sync.Once
	done chan struct{}
	err  error
}

func (g *depGate) finish(err error) {
	g.once.Do(func() {
		g.err = err
		close(g.done)
	})
}

// waitDeps blocks until every in-run dependency of p closes its gate (or ctx
// cancels), failing immediately if any dependency recorded a real error.
func waitDeps(ctx context.Context, p Package, gates map[string]*depGate) error {
	for _, dep := range p.Dependencies {
		dg, ok := gates[dep.Name]
		if !ok {
			continue
		}
		select {
		case <-dg.done:
		case <-ctx.Done():
			return ctx.Err()
		}
		if dg.err != nil {
			return fmt.Errorf("dependency %q failed", dep.Name)
		}
	}
	return nil
}

func (m *Manager) workers() int {
	if m.Workers <= 0 {
		return DefaultWorkers
	}
	return m.Workers
}

func (m *Manager) isSerial(name string) bool {
	if prov, ok := m.Providers[name]; ok {
		if sp, ok := prov.(SerialProvider); ok {
			return sp.Serial()
		}
	}
	return false
}

// Upgrade updates every installed package in pkgs concurrently by provider,
// short-circuiting packages that are already current and reporting exact
// before/after version transitions.
//
// # How an upgrade run unfolds (full detail)
//
// Like [Manager.Install], Upgrade groups pkgs by provider (preserving
// first-seen order), runs each provider group in parallel, and caps
// [SerialProvider] groups to 1 worker while fanning non-serial providers out up
// to min(workers, len(group)). Inside each package step, however, Upgrade
// follows a five-stage pipeline built around version tracking and cache
// invalidation:
//
// 1. Dry-run bypass:
//
// When [Manager.DryRun] is true, Upgrade skips both isInstalled and
// [LatestProvider] and calls [Provider.Upgrade] directly. That way `--dry-run`
// always prints the upgrade commands that would execute rather than hiding
// packages behind live host checks.
//
// 2. Presence guard:
//
// In a real run, Upgrade checks isInstalled (PATH first, then
// [Provider.Status]). Missing packages return errNotInstalled, which runOne
// classifies as skipped rather than failed.
//
// 3. Pre-upgrade snapshot and LatestProvider short-circuit:
//
// Upgrade captures `before := m.ResolveVersion(ctx, p)`. If the provider
// implements [LatestProvider] (such as BrewProvider, backed by a single
// memoized `brew outdated --json=v2` probe) and reports a known latest version
// equal to `before`, Upgrade records `(before, before)` on the tracker and
// returns nil immediately—avoiding a slow, serialized `brew upgrade` call
// while still letting report emit [StatusAlreadyLatest].
//
// 4. Mutation and memo invalidation:
//
// Otherwise Upgrade invokes [Provider.Upgrade]. Because [Manager.ResolveVersion]
// reads bulk version tables cached via [Manager.Memo] (such as
// `brew list --versions`), a second lookup would return the stale pre-upgrade
// version unless the cache is invalidated. Immediately after a successful
// upgrade, Upgrade calls resetMemos() to drop all cached entries under memoMu.
// Note that resetMemos clears every key on m (not just the upgrading provider's
// keys), so concurrent groups simply re-probe fresh state on their next miss.
//
// 5. Post-upgrade snapshot and outcome classification:
//
// Upgrade calls ResolveVersion a second time and stores `(before, after)` on
// the tracker under logMu. When report formats the "done" [ProgressEvent] and
// verbose progress line:
//   - `before != "" && before == after` -> [StatusAlreadyLatest] ("already at
//     the latest/pinned version (<after>)").
//   - `before != "" && after != "" && before != after` -> "upgraded"
//     ("upgraded <before> → <after>").
//   - Either version unknown -> plain "upgraded".
//
// How Upgrade differs from Install: Upgrade does not topologically sort pkgs,
// does not enforce dependency gates (dependencies are assumed already present),
// and does not print a closing summary line.
//
// Arguments:
//   - ctx: controls cancellation across version probes and provider upgrades.
//   - pkgs: packages to upgrade; nil or empty is a no-op returning nil.
//
// Returns nil if every package upgrades or is skipped, or an [errors.Join]
// error collecting all failures.
//
// Example:
//
//	if err := mgr.Upgrade(ctx, pkgs); err != nil {
//		return err
//	}
func (m *Manager) Upgrade(ctx context.Context, pkgs []Package) error {
	groups := make(map[string][]Package)
	var names []string
	for _, p := range pkgs {
		if _, ok := groups[p.Provider]; !ok {
			names = append(names, p.Provider)
		}
		groups[p.Provider] = append(groups[p.Provider], p)
	}
	errs := make([]error, len(names))
	tr := newTracker(pkgs)
	var wg sync.WaitGroup
	for i, name := range names {
		group := groups[name]
		workers := 1
		if !m.isSerial(name) {
			workers = min(m.workers(), len(group))
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = m.runGroup(ctx, "upgrade", group, workers, func(
				ctx context.Context, prov Provider, p Package,
			) error {
				// Not-installed packages are skipped, not failed. Dry runs
				// still print the command that would run.
				if m.DryRun {
					return prov.Upgrade(ctx, m, p)
				}
				if !m.isInstalled(ctx, prov, p) {
					return errNotInstalled
				}
				// Compare the installed version before and after so the
				// result can say whether anything actually changed.
				before := m.ResolveVersion(ctx, p)
				// Providers that know the newest version let already-current
				// packages skip the (slow, serialized) upgrade command.
				if lp, ok := prov.(LatestProvider); ok && before != "" {
					if latest, known := lp.LatestVersion(ctx, m, p); known && latest == before {
						tr.setVersions(m, p, before, before)
						return nil
					}
				}
				if err := prov.Upgrade(ctx, m, p); err != nil {
					return err
				}
				// Version queries are memoized; drop them so the second
				// lookup sees what the upgrade installed.
				m.resetMemos()
				tr.setVersions(m, p, before, m.ResolveVersion(ctx, p))
				return nil
			}, tr, nil)
		}()
	}
	wg.Wait()
	return errors.Join(errs...)
}

// Uninstall removes each package in pkgs sequentially in input order via
// [Provider.Uninstall], stopping before new packages if ctx is cancelled.
//
// Unlike [Manager.Install], Uninstall runs on a single goroutine without PATH
// pre-checks, dependency reordering, or a closing summary line. Provider-less
// entries are skipped; real failures are returned via [errors.Join].
func (m *Manager) Uninstall(ctx context.Context, pkgs []Package) error {
	return m.each(ctx, "uninstall", pkgs, func(ctx context.Context, prov Provider, p Package) error {
		return prov.Uninstall(ctx, m, p)
	}, newTracker(pkgs), nil)
}

// Status reports whether each package in pkgs is installed, returning results
// in the exact input order of pkgs.
//
// Runs across [Manager.Workers] goroutines (defaulting to [DefaultWorkers]),
// trying a fast PATH lookup first before falling back to [Provider.Status]
// (which can share bulk queries via [Manager.Memo]). Per-package errors are
// recorded on [StatusResult.Err] rather than aborting other checks, and live
// "start"/"done" events are emitted to [Manager.OnStatusProgress] under logMu.
//
// Example:
//
//	for _, r := range mgr.Status(ctx, cfg.Packages) {
//		fmt.Printf("%s installed=%t err=%v\n", r.Package.Label(), r.Installed, r.Err)
//	}
func (m *Manager) Status(ctx context.Context, pkgs []Package) []StatusResult {
	out := make([]StatusResult, len(pkgs))
	workers := m.Workers
	if workers <= 0 {
		workers = DefaultWorkers
	}
	jobs := make(chan int)
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				out[i] = m.status(ctx, pkgs[i])
			}
		}()
	}
	for i := range pkgs {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	return out
}

// status resolves one package: microsecond PATH lookup first, then
// [Provider.Status], emitting "start"/"done" to OnStatusProgress under logMu.
func (m *Manager) status(ctx context.Context, p Package) StatusResult {
	m.logMu.Lock()
	if m.OnStatusProgress != nil {
		m.OnStatusProgress(ProgressEvent{Phase: "start", Package: p})
	}
	m.logMu.Unlock()

	res := StatusResult{Package: p}
	if name := p.BinName(); name != "" && name != "." {
		if _, err := m.lookPath(name); err == nil {
			res.Installed = true
			m.logMu.Lock()
			if m.OnStatusProgress != nil {
				m.OnStatusProgress(ProgressEvent{Phase: "done", Package: p, Status: "installed"})
			}
			m.logMu.Unlock()
			return res
		}
	}
	prov, err := m.provider(p)
	if err != nil {
		res.Err = err
		m.logMu.Lock()
		if m.OnStatusProgress != nil {
			m.OnStatusProgress(ProgressEvent{Phase: "done", Package: p})
		}
		m.logMu.Unlock()
		return res
	}
	res.Installed, res.Err = prov.Status(ctx, m, p)
	m.logMu.Lock()
	if m.OnStatusProgress != nil {
		status := "not installed"
		if res.Installed {
			status = "installed"
		}
		m.OnStatusProgress(ProgressEvent{Phase: "done", Package: p, Status: status})
	}
	m.logMu.Unlock()
	return res
}

// isInstalled mirrors status's PATH-then-provider check but treats provider
// status errors as not installed so Install/Upgrade proceed and surface the
// underlying failure directly.
func (m *Manager) isInstalled(ctx context.Context, prov Provider, p Package) bool {
	if name := p.BinName(); name != "" && name != "." {
		if _, err := m.lookPath(name); err == nil {
			return true
		}
	}
	installed, err := prov.Status(ctx, m, p)
	return err == nil && installed
}

func (m *Manager) lookPath(file string) (string, error) {
	if m.LookPath != nil {
		return m.LookPath(file)
	}
	return exec.LookPath(file)
}

// IsNoProvider reports whether err wraps the unexported errNoProvider sentinel,
// letting callers tell provider-less manifest entries apart from real lookup
// errors in [StatusResult.Err].
func IsNoProvider(err error) bool {
	return errors.Is(err, errNoProvider)
}

// provider resolves p.Provider in m.Providers, returning errNoProvider when
// blank or an unsupported-provider error when unregistered.
func (m *Manager) provider(p Package) (Provider, error) {
	if p.Provider == "" {
		return nil, errNoProvider
	}
	prov, ok := m.Providers[p.Provider]
	if !ok {
		return nil, fmt.Errorf("unsupported provider %q", p.Provider)
	}
	return prov, nil
}

// --- Execution engine ---
//
// Install, Upgrade, and Uninstall all funnel through each, runGroup, and
// runOne so cancellation, gate handoffs, error wrapping, and progress hooks
// behave identically across actions.

type step func(ctx context.Context, prov Provider, p Package) error

// each runs fn sequentially over pkgs, stopping before launching new packages
// once ctx is cancelled.
func (m *Manager) each(
	ctx context.Context,
	action string,
	pkgs []Package,
	fn step,
	tr *tracker,
	gates map[string]*depGate,
) error {
	var errs []error
	for _, p := range pkgs {
		// Stop starting packages once the run is cancelled (Ctrl+C).
		if ctx.Err() != nil {
			break
		}
		if err := m.runOne(ctx, action, p, fn, tr, gates); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// runGroup fans fn out across workers goroutines (falling back to each when
// workers <= 1). Once ctx cancels, workers drain queued indices without
// starting new packages; errors are joined in input slice order.
func (m *Manager) runGroup(
	ctx context.Context,
	action string,
	pkgs []Package,
	workers int,
	fn step,
	tr *tracker,
	gates map[string]*depGate,
) error {
	if workers <= 1 {
		return m.each(ctx, action, pkgs, fn, tr, gates)
	}
	errs := make([]error, len(pkgs))
	jobs := make(chan int)
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				// Drain without starting packages once cancelled.
				if ctx.Err() != nil {
					continue
				}
				errs[i] = m.runOne(ctx, action, pkgs[i], fn, tr, gates)
			}
		}()
	}
	for i := range pkgs {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	return errors.Join(errs...)
}

// runOne drives one package through its full lifecycle: await dependency gates,
// resolve provider, emit start, invoke fn, release its gate (passing nil for
// skip sentinels so dependents still proceed), emit done, and wrap real errors.
func (m *Manager) runOne(
	ctx context.Context,
	action string,
	p Package,
	fn step,
	tr *tracker,
	gates map[string]*depGate,
) error {
	var err error
	if gates != nil {
		err = waitDeps(ctx, p, gates)
	}
	if err == nil {
		var prov Provider
		prov, err = m.provider(p)
		if err == nil {
			m.reportStart(tr, action, p)
			err = fn(ctx, prov, p)
		}
	}
	realErr := err != nil && !IsNoProvider(err) &&
		!errors.Is(err, errAlreadyInstalled) && !errors.Is(err, errNotInstalled)
	if gate := gates[p.Label()]; gate != nil {
		if realErr {
			gate.finish(err)
		} else {
			gate.finish(nil)
		}
	}
	m.report(tr, action, p, err)
	if realErr {
		return fmt.Errorf("%s %s: %w", action, p.Label(), err)
	}
	return nil
}

// --- Progress tracking and terminal formatting ---

type counter struct {
	total int
	done  int
}

// tracker holds per-run timing, outcome tallies, per-provider counts, and
// upgrade version pairs; callers must hold Manager.logMu for all accesses.
type tracker struct {
	start     time.Time
	total     int
	done      int
	succeeded int
	already   int
	skipped   int
	failed    int
	byProv    map[string]*counter
	// versions maps package label to [before, after] upgrade versions.
	versions map[string][2]string
}

func (tr *tracker) setVersions(m *Manager, p Package, before, after string) {
	m.logMu.Lock()
	defer m.logMu.Unlock()
	if tr.versions == nil {
		tr.versions = make(map[string][2]string)
	}
	tr.versions[p.Label()] = [2]string{before, after}
}

func newTracker(pkgs []Package) *tracker {
	tr := &tracker{
		start:  time.Now(),
		total:  len(pkgs),
		byProv: make(map[string]*counter),
	}
	for _, p := range pkgs {
		c := tr.byProv[p.Provider]
		if c == nil {
			c = &counter{}
			tr.byProv[p.Provider] = c
		}
		c.total++
	}
	return tr
}

// reportStart emits a "start" [ProgressEvent] and, in Verbose mode, prints a
// timestamped start line to [Manager.Progress] under logMu.
func (m *Manager) reportStart(tr *tracker, action string, p Package) {
	m.logMu.Lock()
	defer m.logMu.Unlock()
	c := tr.byProv[p.Provider]
	provDone, provTotal := 0, 0
	if c != nil {
		provDone, provTotal = c.done, c.total
	}
	if m.OnProgress != nil {
		m.OnProgress(ProgressEvent{
			Action:    action,
			Phase:     "start",
			Package:   p,
			ProvDone:  provDone,
			ProvTotal: provTotal,
			TotalDone: tr.done,
			Total:     tr.total,
		})
	}
	// Print first-line message to Progress when verbose mode is enabled
	if m.Progress != nil && m.Verbose {
		fmt.Fprintf(m.Progress, "%s %s %s with %s provider\n",
			time.Now().Format("2006-01-02 15:04:05"),
			m.paint(colorGreen, action+"ing"),
			p.Label(),
			p.Provider)
	}
}

// report tallies p's outcome on tr, emits a "done" [ProgressEvent], and—when
// Verbose is true—writes a timestamped status line (including overall progress
// when multiple providers run). Returns early without mutating tr when both
// Progress and OnProgress are nil.
func (m *Manager) report(tr *tracker, action string, p Package, err error) {
	if m.Progress == nil && m.OnProgress == nil {
		return
	}
	m.logMu.Lock()
	defer m.logMu.Unlock()
	var status, plainStatus string
	var fromVer, toVer string
	if v, ok := tr.versions[p.Label()]; ok && err == nil {
		fromVer, toVer = v[0], v[1]
	}
	switch {
	case IsNoProvider(err):
		tr.skipped++
		plainStatus = "skipped"
		status = m.paint(colorYellow, "skipped: no provider")
	case errors.Is(err, errAlreadyInstalled):
		tr.already++
		plainStatus = "already installed"
		status = m.paint(colorYellow, "already installed")
	case errors.Is(err, errNotInstalled):
		tr.skipped++
		plainStatus = "not installed"
		status = m.paint(colorYellow, "skipped: not installed")
	case err != nil:
		tr.failed++
		plainStatus = "failed"
		status = m.paint(colorRed, action+" failed")
	case action == "upgrade" && fromVer != "" && fromVer == toVer:
		// The upgrade ran but the installed version did not change.
		tr.already++
		plainStatus = StatusAlreadyLatest
		what := "latest"
		if v := p.VersionOrLatest(); v != "latest" {
			what = "pinned"
		}
		status = m.paint(colorYellow, fmt.Sprintf("already at the %s version (%s)", what, toVer))
	default:
		tr.succeeded++
		plainStatus = pastTense(action)
		text := plainStatus
		if action == "upgrade" && fromVer != "" && toVer != "" {
			text = fmt.Sprintf("upgraded %s → %s", fromVer, toVer)
		}
		status = m.paint(colorGreen, text)
	}
	tr.done++
	c := tr.byProv[p.Provider]
	c.done++
	if m.OnProgress != nil {
		m.OnProgress(ProgressEvent{
			Action:      action,
			Phase:       "done",
			Package:     p,
			Status:      plainStatus,
			FromVersion: fromVer,
			ToVersion:   toVer,
			Err:         err,
			ProvDone:    c.done,
			ProvTotal:   c.total,
			TotalDone:   tr.done,
			Total:       tr.total,
		})
	}
	if m.Progress == nil || !m.Verbose {
		return
	}
	count := fmt.Sprintf("%d/%d", c.done, c.total)
	if len(tr.byProv) > 1 {
		count = fmt.Sprintf("%d/%d (%d/%d)", c.done, c.total, tr.done, tr.total)
	}
	tag := m.paint(providerColor(p.Provider), "["+p.Label()+":"+p.Provider+"]")
	fmt.Fprintf(m.Progress, "%s %s %s %s\n",
		time.Now().Format("2006-01-02 15:04:05"), tag, count, status)
}

// printSummary writes Install's closing tally to [Manager.Progress] regardless
// of [Manager.Verbose].
func (m *Manager) printSummary(tr *tracker) {
	if m.Progress == nil {
		return
	}
	elapsed := time.Since(tr.start).Round(10 * time.Millisecond)
	parts := []string{
		m.paint(colorGreen, fmt.Sprintf("%d installed", tr.succeeded)),
		m.paint(colorYellow, fmt.Sprintf("%d already installed", tr.already)),
	}
	if tr.skipped > 0 {
		parts = append(parts, m.paint(colorYellow, fmt.Sprintf("%d skipped", tr.skipped)))
	}
	failed := fmt.Sprintf("%d failed", tr.failed)
	if tr.failed > 0 {
		failed = m.paint(colorRed, failed)
	}
	parts = append(parts, failed)
	m.logMu.Lock()
	defer m.logMu.Unlock()
	fmt.Fprintf(
		m.Progress,
		"\nsummary (%d total, %s): %s\n",
		tr.total,
		elapsed,
		strings.Join(parts, ", "),
	)
}

// providerColor maps each built-in provider to a distinct ANSI SGR foreground
// code so interleaved progress lines stay scannable (red is reserved for errors).
func providerColor(provider string) string {
	switch provider {
	case "asdf":
		return "92" // bright green
	case "brew":
		return "33" // yellow
	case "go":
		return "34" // blue
	case "npm":
		return "96" // bright cyan
	case "pnpm":
		return "93" // bright yellow
	case "curl":
		return "94" // bright blue
	case "github":
		return "95" // bright magenta
	case "git":
		return "38;5;43" // teal (256-color); red is reserved for errors
	case "helm":
		return "36" // cyan
	case "macports":
		return "38;5;141" // lavender (256-color); red is reserved for errors
	case "uvx":
		return "35" // magenta
	case "pip":
		return "32" // green
	}
	return "37" // white
}

const (
	colorRed    = "31"
	colorGreen  = "32"
	colorYellow = "33"
)

func (m *Manager) paint(code, s string) string {
	if !m.Color {
		return s
	}
	return "\x1b[" + code + "m" + s + "\x1b[0m"
}

func pastTense(action string) string {
	switch action {
	case "install":
		return "installed"
	case "upgrade":
		return "upgraded"
	case "uninstall":
		return "uninstalled"
	}
	return action + "ed"
}

// --- Subprocess boundary and synchronized logging ---
//
// Providers never call os/exec directly. Routing mutations through Exec or
// ExecInDir guarantees consistent command logging and dry-run suppression;
// routing probes through Query keeps them silent and live even during dry runs.

// Exec logs a mutating external command and executes it through
// [Manager.Runner], returning ("", nil) without running when [Manager.DryRun]
// is true.
//
// Example:
//
//	_, err := m.Exec(ctx, "brew", "install", p.PkgName())
func (m *Manager) Exec(ctx context.Context, name string, args ...string) (string, error) {
	m.Logf("    $ %s %s", name, strings.Join(args, " "))
	if m.DryRun {
		return "", nil
	}
	return m.runner().Run(ctx, name, args...)
}

// ExecInDir behaves like [Manager.Exec] while running the command in directory
// dir when [Manager.Runner] implements [DirRunner].
//
// Caveat: if [Manager.Runner] does not implement [DirRunner], dir is silently
// ignored and [Runner.Run] is used instead. The logged command line omits dir.
//
// Example:
//
//	_, err := m.ExecInDir(ctx, workDir, "sh", "-c", "./install.sh")
func (m *Manager) ExecInDir(ctx context.Context, dir, name string, args ...string) (string, error) {
	m.Logf("    $ %s %s", name, strings.Join(args, " "))
	if m.DryRun {
		return "", nil
	}
	if dr, ok := m.runner().(DirRunner); ok {
		return dr.RunInDir(ctx, dir, name, args...)
	}
	return m.runner().Run(ctx, name, args...)
}

// Query executes a read-only probe (such as `brew list --versions` or
// `asdf latest`), running even when [Manager.DryRun] is true and without
// logging to [Manager.Log].
//
// When [Manager.Runner] is an [ExecRunner] (or nil), Query runs a fresh
// capture-only `ExecRunner{}` so internal probes never stream to the user's
// terminal. Custom [Runner] implementations (such as test fakes) are invoked
// directly so tests can observe and stub every query.
//
// Example:
//
//	out, err := m.Query(ctx, "asdf", "plugin", "list")
func (m *Manager) Query(ctx context.Context, name string, args ...string) (string, error) {
	// Queries must not stream to the user's terminal, so use a capture-only runner.
	if _, ok := m.runner().(ExecRunner); ok {
		return ExecRunner{}.Run(ctx, name, args...)
	}
	return m.runner().Run(ctx, name, args...)
}

func (m *Manager) runner() Runner {
	if m.Runner == nil {
		return ExecRunner{}
	}
	return m.Runner
}

// Logf writes one formatted line to [Manager.Log] under logMu so concurrent
// providers do not interleave output. No-op when Log is nil; write errors are
// ignored.
func (m *Manager) Logf(format string, a ...any) {
	if m.Log != nil {
		m.logMu.Lock()
		defer m.logMu.Unlock()
		fmt.Fprintf(m.Log, format+"\n", a...)
	}
}

// Infof writes one formatted line to [Manager.Progress] (falling back to
// [Manager.Log]) under logMu. No-op when both are nil; write errors are
// ignored.
func (m *Manager) Infof(format string, a ...any) {
	w := m.Progress
	if w == nil {
		w = m.Log
	}
	if w == nil {
		return
	}
	m.logMu.Lock()
	defer m.logMu.Unlock()
	fmt.Fprintf(w, format+"\n", a...)
}
