// Concurrent package lifecycle orchestration for envkit.
//
// Purpose: coordinate install, upgrade, uninstall, and status operations across
// pluggable [Provider] backends with dependency ordering, per-provider
// serialization, dry-run gating, read-only query memoization, and thread-safe
// progress/log reporting.
//
// Value: individual providers stay small and stateless while callers get
// parallel execution, Ctrl+C cancellation, structured [ProgressEvent] hooks,
// and consistent error aggregation without reimplementing worker pools.
//
// Impact: every mutating and read-only `envkit packages` command runs through
// [Manager]. Changing concurrency, memoization, or callback locking affects
// all 12 built-in providers and both CLI and TUI frontends.

package packages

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

// Provider is the contract implemented by every package manager backend
// (built-in: asdf, brew, go, npm, pnpm, curl, github, git, helm, macports,
// pip, and uvx).
//
// Purpose: decouple package-manager-specific CLI invocations from envkit's
// orchestration, dependency ordering, dry-run handling, and progress UI.
//
// Value: adding a new package manager requires implementing only four methods
// (plus optional [URLChecker], [SerialProvider], [CommandRunnerProvider],
// [VersionProvider], or [LatestProvider] interfaces).
//
// Impact: registered by name in [Manager.Providers] and validated via
// [Config.Validate]. Implementations must execute external commands through
// [Manager.Exec]/[Manager.ExecInDir] (mutations) and [Manager.Query] (reads)
// rather than calling [os/exec] directly so dry-run mode, logging, output
// capture, and test runners work uniformly.
//
// Constraints: methods are invoked concurrently from worker goroutines unless
// the provider also implements [SerialProvider] returning true; implementations
// must be safe for concurrent calls (typically stateless value types).
type Provider interface {
	// Install installs package p using m. [Manager.Install] calls Install only
	// when p is forced via [Manager.Force] or not already detected as installed.
	Install(ctx context.Context, m *Manager, p Package) error
	// Upgrade updates installed package p to its configured version (or latest).
	Upgrade(ctx context.Context, m *Manager, p Package) error
	// Uninstall removes package p via the provider.
	Uninstall(ctx context.Context, m *Manager, p Package) error
	// Status reports whether package p is currently installed according to
	// the provider. Called as a fallback when p's executable is not on PATH.
	Status(ctx context.Context, m *Manager, p Package) (bool, error)
}

// SerialProvider is an optional interface implemented by a [Provider] whose
// mutating commands cannot safely run concurrently for the same package
// manager (for example brew, npm, pnpm, pip, and macports hold global locks or
// mutate shared caches/registries).
//
// Impact: when Serial returns true, [Manager.Install] and [Manager.Upgrade]
// cap that provider's worker pool to 1 while still running different providers
// concurrently alongside it.
type SerialProvider interface {
	// Serial reports whether packages belonging to this provider must run one
	// at a time during Install and Upgrade rather than fanning out across
	// [Manager.Workers].
	Serial() bool
}

// CommandRunnerProvider is an optional interface implemented by a [Provider]
// that executes [Package.Commands] itself (used by GitProvider so commands run
// inside a cloned checkout before temporary-directory cleanup). When
// HandlesCommands returns true for p, [Manager.Install] skips running
// p.Commands after [Provider.Install] returns.
type CommandRunnerProvider interface {
	// HandlesCommands reports whether this provider already executes p.Commands
	// during Install.
	HandlesCommands(p Package) bool
}

// Internal control-flow sentinels mapped by runOne and report to skipped or
// already-installed outcomes instead of treating them as errors.
var (
	// errNoProvider signals that a Package has an empty Provider and should be
	// reported as skipped (testable externally via [IsNoProvider]).
	errNoProvider = errors.New("no provider")
	// errAlreadyInstalled signals during Install that a Package is already
	// present (on PATH or in its provider) and should be skipped.
	errAlreadyInstalled = errors.New("already installed")
	// errNotInstalled signals during Upgrade that a Package is not installed
	// and should be skipped rather than failed.
	errNotInstalled = errors.New("not installed")
)

// Manager orchestrates package installation, upgrade, uninstallation, status
// queries, PATH inspection, and version lookups across configured [Provider]
// implementations.
//
// Role and lifecycle: constructed and configured by callers before invoking
// action methods. Holds internal mutexes (logMu, memoMu) and a read-only query
// memo cache (memos), so a Manager must not be copied after first use. Because
// [Manager.Install] does not clear memos on completion, create a fresh Manager
// when you need post-install status/version queries on the same process.
//
// Zero value: partially usable—Runner defaults to a capture-only [ExecRunner],
// LookPath defaults to [os/exec.LookPath], Workers defaults to
// [DefaultWorkers], and nil Log/Progress discard output—but Providers must be
// populated (typically with providers.All()) or every package with a non-empty
// Provider fails with an unsupported-provider error.
//
// Constraints: do not mutate exported configuration fields while an action
// method is running. All Progress, Log, OnProgress, and OnStatusProgress calls
// are serialized under logMu.
type Manager struct {
	// Runner executes external commands. When nil, defaults to a capture-only
	// [ExecRunner].
	Runner Runner
	// DryRun logs mutating commands via [Manager.Exec] and [Manager.ExecInDir]
	// without invoking Runner. Read-only commands via [Manager.Query] still
	// execute so version resolution and status checks remain accurate.
	DryRun bool
	// Log receives diagnostic lines from [Manager.Logf] (and fallback output
	// from [Manager.Infof] when Progress is nil). Nil discards diagnostic logs.
	Log io.Writer
	// Providers maps provider names from packages.yaml (such as "brew" or
	// "asdf") to their [Provider] implementations (typically providers.All()).
	// Injecting this map avoids an import cycle between envkit and
	// envkit/providers.
	Providers map[string]Provider
	// Progress receives the end-of-run summary for [Manager.Install], messages
	// from [Manager.Infof], and—only when Verbose is true—timestamped per-
	// package start and completion lines during Install, Upgrade, and
	// Uninstall. Nil suppresses progress output.
	Progress io.Writer
	// Verbose enables timestamped per-package start and finish lines on
	// Progress when true. When false, Progress receives only Install's final
	// summary (and Infof lines), suited for TUI or quiet batch runs.
	Verbose bool
	// Color enables ANSI escape codes on Progress and summary lines. Callers
	// typically enable this only when Progress is a TTY and NO_COLOR is unset.
	Color bool
	// Workers sets the concurrency limit for [Manager.Status],
	// [Manager.Inspect], [Manager.InstalledVersions], and non-serial provider
	// groups in [Manager.Install] and [Manager.Upgrade]. Values <= 0 use
	// [DefaultWorkers].
	Workers int
	// LookPath resolves a command name on PATH (matching [os/exec.LookPath]).
	// When nil, [os/exec.LookPath] is used. Tests override this to isolate
	// behavior from tools installed on the host machine.
	LookPath func(file string) (string, error)

	// logMu serializes writes to Log/Progress, OnProgress/OnStatusProgress
	// callbacks, and tracker mutations across concurrent goroutines.
	logMu sync.Mutex

	// memoMu guards memos so expensive read-only queries (like listing all
	// Homebrew formulae) execute once per Manager instance.
	memoMu sync.Mutex
	memos  map[string]memoResult

	// InstallPath overrides the default destination directory used by `curl`,
	// `github`, and saved `git` providers (unless overridden by
	// [Package.Target]). When empty, those providers default to "~/.local/bin".
	InstallPath string

	// ExtraCommands maps package labels to explicit post-install shell commands
	// passed on the CLI. During [Manager.Install], when a package is already
	// installed and not in Force, these commands still run instead of skipping
	// the package; when freshly installed or forced, [Package.Commands] run
	// instead.
	ExtraCommands map[string][]string

	// Force maps package labels that [Manager.Install] should reinstall (and
	// run [Package.Commands] for) even when already present on PATH or in their
	// provider.
	Force map[string]bool

	// OnProgress, when non-nil, receives structured per-package lifecycle
	// events ("start" and "done") during Install, Upgrade, and Uninstall.
	// Invocations are serialized under logMu so callbacks do not race.
	OnProgress func(ProgressEvent)

	// OnStatusProgress, when non-nil, receives per-package progress during
	// [Manager.Status] and [Manager.InstalledVersions]. Phase is "start" or
	// "done"; invocations are serialized under logMu so callbacks do not race.
	OnStatusProgress func(ProgressEvent)
}

// ProgressEvent describes a single package lifecycle transition emitted to
// [Manager.OnProgress] (during Install, Upgrade, Uninstall) or
// [Manager.OnStatusProgress] (during Status and InstalledVersions).
//
// Role and lifecycle: immutable value event passed synchronously under logMu;
// callbacks must return promptly and must not call back into methods that lock
// logMu (such as [Manager.Logf] or [Manager.Infof]).
type ProgressEvent struct {
	// Action is "install", "upgrade", or "uninstall" for OnProgress events,
	// and empty for OnStatusProgress events.
	Action string
	// Phase is "start" when processing begins or "done" when it finishes.
	Phase string // "start" or "done"
	// Package is the manifest entry associated with this event.
	Package Package
	// Status is populated on "done" events: "installed", "upgraded",
	// "uninstalled", "already installed", "not installed", "skipped", "failed",
	// or [StatusAlreadyLatest] (empty for InstalledVersions and errored Status).
	Status string
	// FromVersion and ToVersion are the installed versions before and after
	// an upgrade. Both are empty for other actions, for dry runs, and when
	// the version could not be detected.
	FromVersion string
	ToVersion   string
	// Err holds the raw error returned by the step (including internal
	// skip sentinels such as errAlreadyInstalled) on OnProgress "done" events.
	Err error
	// ProvDone and ProvTotal track completed and total packages for Package's
	// provider group (zero on OnStatusProgress events).
	ProvDone  int
	ProvTotal int
	// TotalDone and Total track overall completed and total packages across
	// the run (zero on OnStatusProgress events).
	TotalDone int
	Total     int
}

// StatusAlreadyLatest is the [ProgressEvent.Status] of an upgrade whose
// installed version was already current before and after the step.
const StatusAlreadyLatest = "already latest"

// resetMemos clears all cached [Manager.Memo] entries under memoMu so the next
// read-only query observes state changes (called by [Manager.Upgrade] after a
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

// Memo executes fn the first time key is requested on m and caches both its
// output and error for the lifetime of m (or until resetMemos clears the cache).
//
// Purpose: prevent N concurrent worker goroutines from running the same slow
// bulk package-manager query (such as `brew list --versions` or
// `brew outdated --json=v2`) N times.
//
// Value: subsequent callers with the same key return immediately in memory
// without spawning another subprocess.
//
// Impact: both successes and errors are cached. Only [Manager.Upgrade] clears
// the cache via resetMemos; [Manager.Install] does not.
//
// Arguments:
//   - key: unique cache identifier (typically the exact CLI command string).
//   - fn: read-only function invoked on cache miss; must be non-nil on miss.
//
// Returns the stdout string and error produced by fn (fresh or cached).
//
// Constraints: safe for concurrent calls, but memoMu is held across the
// execution of fn—fn MUST NOT call m.Memo recursively or it will deadlock, and
// unrelated keys block until an in-flight fn finishes.
//
// Examples:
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

// DefaultWorkers is the concurrency limit used by [Manager.Status],
// [Manager.Inspect], [Manager.InstalledVersions], and non-serial groups in
// [Manager.Install] and [Manager.Upgrade] when [Manager.Workers] is <= 0.
const DefaultWorkers = 10

// StatusResult pairs a [Package] with its installation status from
// [Manager.Status].
//
// Zero value represents a not-installed package with no lookup error.
type StatusResult struct {
	// Package is the manifest entry that was checked.
	Package Package
	// Installed is true when the package's executable was found on PATH or its
	// provider's Status method reported true.
	Installed bool
	// Err holds any error resolving the provider or querying status, including
	// the unexported no-provider sentinel testable via [IsNoProvider].
	Err error
}

// Install installs every package in pkgs that is not already installed (or is
// listed in [Manager.Force]).
//
// Purpose: install a set of packages as fast as safely possible while honoring
// inter-package dependencies, per-provider locking, and post-install commands.
//
// Value: callers pass a flat package slice and get automatic topological
// ordering, cross-provider parallelism, per-provider serialization, fast PATH
// pre-checks, and joined error reporting.
//
// Concurrency and dependency model:
//   - Packages are topologically sorted first so dependencies precede
//     dependents within every provider group (preventing deadlocks inside
//     single-worker serial providers).
//   - Packages are grouped by Provider (preserving first-seen provider order)
//     and each provider group runs concurrently in its own goroutine.
//   - Providers implementing [SerialProvider] returning true (brew, npm, pnpm,
//     pip, macports) use 1 worker; all others fan out up to
//     min(workers, len(group)).
//   - Each package waits on per-package completion gates for any in-run
//     dependencies; if a dependency fails, dependents fail immediately without
//     invoking their provider.
//   - Unless listed in [Manager.Force], already-installed packages are skipped
//     (running [Manager.ExtraCommands] if configured for that label); freshly
//     installed or forced packages run [Package.Commands] unless their provider
//     implements [CommandRunnerProvider] with HandlesCommands(p) == true.
//
// Impact: executes mutating provider commands and shell commands via `sh -c`
// (gated by [Manager.DryRun]). Writes an end-of-run summary line to
// [Manager.Progress] when non-nil. Does not clear [Manager.Memo] entries.
//
// Arguments:
//   - ctx: context propagated to status checks, provider installs, dependency
//     waits, and post-install commands; cancellation stops starting new packages.
//   - pkgs: packages to install; fails immediately if pkgs contains a
//     dependency cycle.
//
// Returns nil if all packages succeed or are skipped, a cycle error if
// dependency sorting fails, or an [errors.Join] multi-error containing every
// package failure.
//
// Examples:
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

// RunCommandsInDir executes each shell command in cmds sequentially via
// `sh -c` (or `sudo sh -c` when sudo is true) inside working directory dir
// through [Manager.ExecInDir].
//
// Purpose: run post-install setup commands (from [Package.Commands] or
// [Manager.ExtraCommands]) with the same dry-run, logging, and working-
// directory handling as provider commands.
//
// Value: both [Manager.Install] and [CommandRunnerProvider] backends (such as
// GitProvider) share one consistent shell-execution and error-wrapping path.
//
// Impact: passes each command string directly to `/bin/sh -c` (optionally with
// `sudo`), so commands come from trusted manifest entries and can mutate host
// state. Stops on the first failing command without running later ones.
//
// Arguments:
//   - ctx: context propagated to each [Manager.ExecInDir] call.
//   - dir: working directory for each command; empty inherits the current
//     process directory.
//   - cmds: ordered shell command strings; nil or empty is a no-op returning nil.
//   - sudo: when true, prefixes each invocation with `sudo`.
//
// Returns nil if all commands succeed (or in DryRun mode), or an error wrapped
// as `command "<cmd>": <err>` on the first failure.
//
// Examples:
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

// depGate is a one-shot completion barrier coordinating dependency packages
// across concurrent provider goroutines; dependents wait on done then read err.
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

// waitDeps blocks until every dependency of p present in gates has completed
// or ctx is cancelled, returning an error if any in-run dependency failed.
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

// Upgrade upgrades every installed package in pkgs concurrently by provider,
// reporting version transitions and skipping already-current or not-installed
// packages.
//
// Purpose: keep installed tools up to date while avoiding redundant upgrade
// runs and showing exact before/after version diffs.
//
// Value: parallelizes across providers, serializes [SerialProvider] groups,
// short-circuits already-current packages via [LatestProvider], and invalidates
// memoized queries after each upgrade so reported post-upgrade versions reflect
// what was actually installed.
//
// Impact: executes mutating provider upgrades. Unlike [Manager.Install],
// Upgrade does not topologically sort pkgs, does not enforce dependency gates,
// and does not print an end-of-run summary line. When [Manager.DryRun] is true,
// Upgrade skips the isInstalled and [LatestProvider] checks and invokes
// [Provider.Upgrade] directly so dry-run logs the commands that would run.
// After each successful upgrade, resetMemos clears all cached [Manager.Memo]
// entries across m.
//
// Arguments:
//   - ctx: context propagated to version lookups and provider upgrade commands;
//     cancellation prevents starting additional packages.
//   - pkgs: slice of packages to upgrade.
//
// Returns nil if all packages upgrade or are skipped (not installed / no
// provider), or an [errors.Join] multi-error collecting all failures.
//
// Examples:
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

// Uninstall removes each package in pkgs sequentially in input order via its
// [Provider.Uninstall] method.
//
// Impact: executes mutating provider removals (gated by [Manager.DryRun]).
// Does not run concurrently, does not check isInstalled beforehand, does not
// reorder dependencies, and does not write an end-of-run summary line. Stops
// starting new packages once ctx is cancelled.
//
// Arguments:
//   - ctx: context propagated to each [Provider.Uninstall] call.
//   - pkgs: packages to uninstall in order.
//
// Returns nil if all removals succeed or are skipped (no provider), or an
// [errors.Join] multi-error collecting every failure.
//
// Examples:
//
//	if err := mgr.Uninstall(ctx, pkgs); err != nil {
//		return err
//	}
func (m *Manager) Uninstall(ctx context.Context, pkgs []Package) error {
	return m.each(ctx, "uninstall", pkgs, func(ctx context.Context, prov Provider, p Package) error {
		return prov.Uninstall(ctx, m, p)
	}, newTracker(pkgs), nil)
}

// Status checks whether each package in pkgs is installed using a concurrent
// worker pool and returns a [StatusResult] slice in the exact order of pkgs.
//
// Purpose: resolve installation status across large manifests quickly by
// checking PATH in microseconds before falling back to memoized
// [Provider.Status] queries.
//
// Value: callers receive deterministic order-preserving results and optional
// live progress callbacks via [Manager.OnStatusProgress] without managing
// goroutines or synchronization.
//
// Impact: spawns [Manager.Workers] goroutines (defaulting to [DefaultWorkers]).
// Read-only; invokes [Manager.OnStatusProgress] ("start"/"done") under logMu.
// Individual lookup or provider errors are stored on [StatusResult.Err] rather
// than aborting other checks.
//
// Arguments:
//   - ctx: context propagated to [Provider.Status] fallback calls.
//   - pkgs: packages to inspect.
//
// Returns a slice of length len(pkgs) preserving input order.
//
// Examples:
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

// status checks PATH first (microseconds) before falling back to
// [Provider.Status], emitting "start"/"done" events to [Manager.OnStatusProgress]
// under logMu.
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

// isInstalled checks PATH first then prov.Status, treating provider status
// errors as not installed so Install/Upgrade can proceed and surface real
// failures.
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
// letting callers distinguish provider-less manifest entries from real errors
// in [StatusResult.Err].
func IsNoProvider(err error) bool {
	return errors.Is(err, errNoProvider)
}

// provider looks up p.Provider in m.Providers, returning errNoProvider when
// p.Provider is empty or an unsupported-provider error when missing.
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

type step func(ctx context.Context, prov Provider, p Package) error

// each executes fn sequentially via runOne, stopping before starting new
// packages once ctx is cancelled and returning all non-skip errors joined.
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

// runGroup executes fn across up to workers goroutines (delegating to each
// when workers <= 1), draining remaining jobs without starting them once ctx
// is cancelled and joining errors in input slice order.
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

// runOne awaits any in-run dependency gates, resolves p's provider, emits start
// progress, invokes fn, signals p's completion gate (passing nil for skip
// sentinels so dependents still unblock), emits done progress, and returns a
// wrapped error only for real failures.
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

type counter struct {
	total int
	done  int
}

// tracker accumulates timing, per-provider progress, outcome counts, and
// upgrade version pairs for a single run; all accesses must hold Manager.logMu.
type tracker struct {
	start     time.Time
	total     int
	done      int
	succeeded int
	already   int
	skipped   int
	failed    int
	byProv    map[string]*counter
	// versions records, per package label, the installed version before
	// and after an upgrade.
	versions map[string][2]string
}

// setVersions records p's before/after upgrade versions under m.logMu so
// report can include version transitions in progress events and output.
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

// reportStart emits a "start" [ProgressEvent] to [Manager.OnProgress] and,
// when [Manager.Progress] is non-nil and [Manager.Verbose] is true, writes a
// timestamped start line, all serialized under logMu.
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

// report updates tr's outcome and completion counters under logMu, emits a
// "done" [ProgressEvent] to [Manager.OnProgress], and writes one timestamped
// progress line to [Manager.Progress] when [Manager.Verbose] is true (showing
// "providerDone/providerTotal (totalDone/total)" when multiple providers run).
// Returns immediately without updating tr when both Progress and OnProgress
// are nil.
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

// printSummary writes a final single-line summary for [Manager.Install] to
// [Manager.Progress] (when non-nil, regardless of [Manager.Verbose]) under
// logMu.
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

// providerColor returns an ANSI SGR foreground color code for provider so
// concurrent progress lines are visually distinct (red is reserved for errors).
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

// ANSI SGR foreground color codes used for progress status text and summaries.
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

// Exec logs and executes a mutating external command through [Manager.Runner],
// skipping execution when [Manager.DryRun] is true.
//
// Purpose: give every [Provider] one dry-run-aware entry point for commands
// that modify host state (install, upgrade, uninstall).
//
// Value: guarantees every mutation is logged to [Manager.Log] and suppressed
// cleanly in `--dry-run` runs without per-provider conditionals.
//
// Impact: invokes [Manager.Logf] unconditionally, then calls [Runner.Run]
// unless [Manager.DryRun] is true (in which case it returns `"", nil`).
//
// Arguments:
//   - ctx: context controlling cancellation and deadlines.
//   - name: executable name or path.
//   - args: command-line arguments passed verbatim to name.
//
// Returns captured stdout and any error from [Runner.Run] (or `"", nil` on
// dry run). Safe for concurrent calls when [Manager.Runner] is safe.
//
// Examples:
//
//	_, err := m.Exec(ctx, "brew", "install", p.PkgName())
func (m *Manager) Exec(ctx context.Context, name string, args ...string) (string, error) {
	m.Logf("    $ %s %s", name, strings.Join(args, " "))
	if m.DryRun {
		return "", nil
	}
	return m.runner().Run(ctx, name, args...)
}

// ExecInDir behaves like [Manager.Exec] while running the command in working
// directory dir when [Manager.Runner] implements [DirRunner].
//
// Impact: if [Manager.Runner] does not implement [DirRunner], dir is silently
// ignored and [Runner.Run] is called instead. The logged command line omits
// dir. Returns `"", nil` without running when [Manager.DryRun] is true.
//
// Arguments:
//   - ctx: context controlling cancellation and deadlines.
//   - dir: working directory passed to [DirRunner.RunInDir]; empty inherits
//     the current process directory.
//   - name: executable name or path.
//   - args: command-line arguments passed verbatim to name.
//
// Returns captured stdout and any execution error.
//
// Examples:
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

// Query executes a read-only external command (such as `brew list --versions`
// or `asdf latest`), running even when [Manager.DryRun] is true.
//
// Purpose: let providers inspect installed state and resolve versions cleanly
// during status checks, version lookups, and dry-run previews without leaking
// raw command output to the user's terminal.
//
// Value: when [Manager.Runner] is an [ExecRunner] (or nil), Query runs a fresh
// capture-only `ExecRunner{}` (stripping Stdin, Stdout, Stderr, and Dir) so
// terminal streaming never shows internal probes, while custom [Runner]
// implementations (such as test fakes) are invoked directly so tests observe
// all queries.
//
// Impact: never skips on [Manager.DryRun] and does not log to [Manager.Log].
//
// Arguments:
//   - ctx: context controlling cancellation and deadlines.
//   - name: executable name or path.
//   - args: command-line arguments passed verbatim to name.
//
// Returns captured stdout and any error from execution. Safe for concurrent
// calls.
//
// Examples:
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

// Logf writes one formatted line (appending "\n") to [Manager.Log] when
// non-nil, serialized under logMu so concurrent providers do not interleave
// lines. Write errors are ignored; nil Log discards the message.
func (m *Manager) Logf(format string, a ...any) {
	if m.Log != nil {
		m.logMu.Lock()
		defer m.logMu.Unlock()
		fmt.Fprintf(m.Log, format+"\n", a...)
	}
}

// Infof writes one informational line (appending "\n") to [Manager.Progress]
// when non-nil, falling back to [Manager.Log], serialized under logMu. Write
// errors are ignored; if both writers are nil the message is discarded.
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
