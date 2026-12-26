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

// Provider is the contract implemented by every package manager backend
// (such as asdf, brew, go, npm, pnpm, curl, and helm).
//
// Implementations must execute external commands through [Manager.Exec] (for
// mutating actions) and [Manager.Query] (for read-only inspection) rather than
// calling os/exec directly so dry-run mode, logging, output capture, and test
// runners work uniformly across all providers.
type Provider interface {
	// Install installs package p using m. It is called only after [Manager]
	// has confirmed p is not already installed.
	Install(ctx context.Context, m *Manager, p Package) error
	// Upgrade updates package p to its configured version (or latest).
	Upgrade(ctx context.Context, m *Manager, p Package) error
	// Uninstall removes package p via the provider.
	Uninstall(ctx context.Context, m *Manager, p Package) error
	// Status reports whether package p is currently installed according to
	// the provider. It is called as a fallback when p's executable is not
	// found on PATH.
	Status(ctx context.Context, m *Manager, p Package) (bool, error)
}

// SerialProvider is an optional interface implemented by providers whose
// mutating operations cannot safely run concurrently for the same package
// manager (for example Homebrew acquires an internal lock, and npm/pnpm mutate
// a shared global cache and node_modules tree).
//
// When Serial returns true, [Manager.Install] limits that provider's group to
// 1 worker while still running different providers concurrently alongside it.
type SerialProvider interface {
	// Serial reports whether packages belonging to this provider must install
	// one at a time rather than fanning out across [Manager.Workers].
	Serial() bool
}

// CommandRunnerProvider is an optional interface implemented by a [Provider]
// that runs [Package.Commands] itself (for example inside a cloned repository
// or temporary checkout directory before cleanup). When HandlesCommands returns
// true for a package, [Manager.Install] does not run p.Commands again after
// Provider.Install returns.
type CommandRunnerProvider interface {
	// HandlesCommands reports whether this provider already executes p.Commands
	// during Install.
	HandlesCommands(p Package) bool
}

var (
	// errNoProvider signals that a Package entry has no Provider configured
	// and should be reported as skipped rather than treated as a failure.
	errNoProvider = errors.New("no provider")
	// errAlreadyInstalled signals during Install that a Package is already
	// present (on PATH or in its package manager) and should be skipped
	// without invoking Provider.Install.
	errAlreadyInstalled = errors.New("already installed")
	// errNotInstalled signals during Upgrade that a Package is not installed,
	// so the upgrade is skipped and reported as "not installed", not a failure.
	errNotInstalled = errors.New("not installed")
)

// Manager orchestrates package installation, upgrade, uninstallation, and
// status queries across configured [Provider] implementations.
//
// It centralizes concurrency (worker pools and per-provider serialization),
// dry-run handling, read-only query memoization, thread-safe progress/log
// output, and error collection so individual providers stay small and stateless.
//
// A Manager must not be copied after first use because it holds mutexes.
type Manager struct {
	// Runner executes external commands. When nil, [Manager.runner] defaults
	// to a capture-only [ExecRunner].
	Runner Runner
	// DryRun logs mutating commands via [Manager.Exec] without executing them.
	// Read-only commands via [Manager.Query] still run so version resolution
	// and status checks remain accurate.
	DryRun bool
	// Log receives diagnostic lines from [Manager.Logf] (for example dry-run
	// commands). When nil, diagnostic logs are discarded.
	Log io.Writer
	// Providers maps provider names from packages.yaml (such as "brew" or
	// "asdf") to their [Provider] implementations (typically providers.All()).
	// Injecting this map avoids an import cycle between envkit and
	// envkit/providers.
	Providers map[string]Provider
	// Progress receives one formatted line per finished package during
	// Install, Upgrade, and Uninstall, plus an end-of-run summary for Install.
	// When nil, progress output is suppressed.
	Progress io.Writer
	// Verbose enables timestamped progress lines on Progress when true.
	// When false, only the final summary is written (for TUI or non-verbose mode).
	Verbose bool
	// Color enables ANSI escape codes on Progress and summary lines. Callers
	// typically enable this only when Progress is a TTY and NO_COLOR is unset.
	Color bool
	// Workers sets the concurrency limit for [Manager.Status] and for
	// non-serial providers in [Manager.Install]. Values <= 0 use
	// [DefaultWorkers].
	Workers int
	// LookPath resolves a command name on PATH (matching exec.LookPath).
	// When nil, [os/exec.LookPath] is used. Tests override this to isolate
	// behavior from tools installed on the host machine.
	LookPath func(file string) (string, error)

	// logMu serializes writes to Log and Progress and protects tracker
	// counters so concurrent goroutines never interleave output lines.
	logMu sync.Mutex

	// memoMu guards memos so expensive read-only queries (like listing all
	// Homebrew formulae) execute once per Manager instance.
	memoMu sync.Mutex
	memos  map[string]memoResult

	// InstallPath overrides the target directory used by the curl provider.
	// When empty, curl defaults to "~/.local/bin".
	InstallPath string

	// ExtraCommands maps package labels to post-install shell commands passed
	// explicitly on the CLI. When non-empty for a package, those commands still
	// run during Install even if the package is already installed.
	ExtraCommands map[string][]string

	// Force maps package labels that Install should reinstall (and execute
	// post-install Commands for) even when already present on PATH or in their
	// provider.
	Force map[string]bool

	// OnProgress, when non-nil, receives structured per-package lifecycle
	// events ("start" and "done") during Install, Upgrade, and Uninstall.
	// Invocations are serialized under logMu so callbacks do not race.
	OnProgress func(ProgressEvent)

	// OnStatusProgress, when non-nil, receives per-package progress during
	// Status and InstalledVersions. Phase is "start" or "done".
	// Invocations are serialized under logMu so callbacks do not race.
	OnStatusProgress func(ProgressEvent)
}

// ProgressEvent describes a single package lifecycle transition emitted to
// [Manager.OnProgress] during Install, Upgrade, or Uninstall.
type ProgressEvent struct {
	Action  string
	Phase   string // "start" or "done"
	Package Package
	// Status is "installed", "upgraded", "uninstalled", "already installed",
	// "not installed", "skipped", "failed" or [StatusAlreadyLatest].
	Status string
	// FromVersion and ToVersion are the installed versions before and after
	// an upgrade. Both are empty for other actions, for dry runs, and when
	// the version could not be detected.
	FromVersion string
	ToVersion   string
	Err         error
	ProvDone    int
	ProvTotal   int
	TotalDone   int
	Total       int
}

// StatusAlreadyLatest is the [ProgressEvent.Status] of an upgrade that left
// the installed version unchanged because it was already current.
const StatusAlreadyLatest = "already latest"

// resetMemos discards every cached [Manager.Memo] result so the next query
// runs again. Call it after a command that changes what is installed.
func (m *Manager) resetMemos() {
	m.memoMu.Lock()
	defer m.memoMu.Unlock()
	m.memos = nil
}

// memoResult caches the output and error of a memoized [Manager.Memo] call.
type memoResult struct {
	out string
	err error
}

// Memo executes fn the first time key is requested on m and caches its result
// for the lifetime of m. Subsequent calls with the same key return the cached
// output and error without re-running fn.
//
// Holding memoMu across fn guarantees that even when many worker goroutines
// request the same key simultaneously (for example `brew list --versions`),
// the underlying command runs only once while other workers wait for it.
//
// Parameters:
//   - key: unique cache identifier (typically the command string).
//   - fn: read-only function to invoke on cache miss.
//
// Returns the stdout string and error produced by fn.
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

// DefaultWorkers is the concurrency limit used by [Manager.Status] and
// parallel [Manager.Install] provider groups when [Manager.Workers] is <= 0.
const DefaultWorkers = 10

// StatusResult pairs a [Package] with the outcome of checking whether it is
// installed via [Manager.Status].
type StatusResult struct {
	// Package is the entry that was checked.
	Package Package
	// Installed is true when the package's command was found on PATH or its
	// provider reported it as installed.
	Installed bool
	// Err holds any error encountered while resolving the provider or querying
	// status (including [errNoProvider], testable via [IsNoProvider]).
	Err error
}

// Install installs every package in pkgs that is not already installed.
//
// Concurrency and dependency model:
//   - Packages are topologically sorted first so dependencies precede
//     dependents within every provider group (preventing deadlocks in
//     single-worker serial providers).
//   - Packages are grouped by Provider while preserving first-seen group order.
//   - Each provider group runs in its own goroutine, so different providers
//     install concurrently.
//   - Within a group, providers implementing [SerialProvider] (brew, npm, pnpm)
//     use 1 worker; all other providers fan out up to min(workers, len(group)).
//   - Each package waits on per-package completion gates for any dependencies
//     present in pkgs; if a dependency fails, dependents fail immediately
//     without running their provider.
//   - Before invoking Provider.Install, [Manager.isInstalled] checks PATH and
//     provider status so already-present tools are skipped quickly.
//
// When all groups finish, a summary line (counts and elapsed time) is written
// to [Manager.Progress]. Failures do not abort other packages; all errors are
// collected and returned together via [errors.Join].
//
// Parameters:
//   - ctx: context propagated to provider status checks and install commands.
//   - pkgs: slice of packages to install.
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
// `sh -c` (or `sudo sh -c` when sudo is true) in working directory dir (or the
// current directory when dir is empty) through [Manager.ExecInDir] so dry-run
// mode, logging, and output routing apply uniformly.
//
// Parameters:
//   - ctx: context propagated to each command execution.
//   - dir: working directory for each command; empty uses current directory.
//   - cmds: shell command strings to execute in order.
//   - sudo: when true, wraps each command invocation with `sudo`.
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

// depGate coordinates completion of a dependency package across concurrent
// provider goroutines. Dependents wait on done and inspect err afterward.
type depGate struct {
	once sync.Once
	done chan struct{}
	err  error
}

// finish records err (if non-nil) and closes done exactly once so waiting
// dependents unblock.
func (g *depGate) finish(err error) {
	g.once.Do(func() {
		g.err = err
		close(g.done)
	})
}

// waitDeps blocks until every dependency of p that is part of the current run
// has finished, returning an error if ctx is canceled or any dependency failed.
//
// Parameters:
//   - ctx: context controlling cancellation while waiting.
//   - p: package whose Dependencies are awaited.
//   - gates: map of package labels to their completion gates for this run.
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

// workers returns the effective positive worker count, substituting
// [DefaultWorkers] when m.Workers is unset or non-positive.
func (m *Manager) workers() int {
	if m.Workers <= 0 {
		return DefaultWorkers
	}
	return m.Workers
}

// isSerial reports whether the named provider opts into single-worker
// execution by implementing [SerialProvider] and returning true.
//
// Parameters:
//   - name: provider key from [Package.Provider].
func (m *Manager) isSerial(name string) bool {
	if prov, ok := m.Providers[name]; ok {
		if sp, ok := prov.(SerialProvider); ok {
			return sp.Serial()
		}
	}
	return false
}

// Upgrade upgrades each package in pkgs grouped by provider: every provider
// gets its own goroutine so providers run concurrently, while packages inside
// a [SerialProvider] group (such as brew, which holds a global lock) run one
// at a time. Providers implementing [LatestProvider] skip the upgrade command
// for packages that are already at the newest version. Pinned versions remain at their configured version while "latest"
// entries move to the newest available release. Packages not currently installed
// are skipped. Failures are collected and joined.
//
// Parameters:
//   - ctx: context propagated to provider upgrade commands.
//   - pkgs: slice of packages to upgrade.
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

// Uninstall removes each package in pkgs sequentially using its provider.
// Failures do not stop remaining removals and are returned joined together.
//
// Parameters:
//   - ctx: context propagated to provider uninstall commands.
//   - pkgs: slice of packages to uninstall.
func (m *Manager) Uninstall(ctx context.Context, pkgs []Package) error {
	return m.each(ctx, "uninstall", pkgs, func(ctx context.Context, prov Provider, p Package) error {
		return prov.Uninstall(ctx, m, p)
	}, newTracker(pkgs), nil)
}

// Status checks whether each package in pkgs is installed and returns a
// [StatusResult] slice in the exact same order as pkgs.
//
// Checks run concurrently across a worker pool of size [Manager.Workers]
// (defaulting to [DefaultWorkers]). Individual provider or lookup errors are
// recorded on the corresponding [StatusResult.Err] rather than failing the
// entire call.
//
// Parameters:
//   - ctx: context propagated to provider status queries.
//   - pkgs: packages to inspect.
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

// status determines whether a single package p is installed. It checks PATH
// first via [Manager.lookPath] because PATH resolution takes microseconds and
// avoids invoking slow package managers when the executable is already usable;
// if not on PATH, it falls back to the package's [Provider.Status].
//
// Parameters:
//   - ctx: context propagated to Provider.Status if needed.
//   - p: package entry to check.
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

// isInstalled reports whether p is already installed before running an install.
// Like [Manager.status], it checks PATH first and then asks prov.Status.
// Errors from prov.Status are treated as "not installed" so install can still
// proceed and surface any real failure.
//
// Parameters:
//   - ctx: context propagated to prov.Status.
//   - prov: resolved provider for p.
//   - p: package entry to check.
func (m *Manager) isInstalled(ctx context.Context, prov Provider, p Package) bool {
	if name := p.BinName(); name != "" && name != "." {
		if _, err := m.lookPath(name); err == nil {
			return true
		}
	}
	installed, err := prov.Status(ctx, m, p)
	return err == nil && installed
}

// lookPath resolves executable file on PATH, using [Manager.LookPath] when
// provided (such as in tests) and falling back to [os/exec.LookPath].
//
// Parameters:
//   - file: executable name to search for.
func (m *Manager) lookPath(file string) (string, error) {
	if m.LookPath != nil {
		return m.LookPath(file)
	}
	return exec.LookPath(file)
}

// IsNoProvider reports whether err indicates that a package has no provider
// configured (the unexported errNoProvider sentinel). Callers use this to
// distinguish "no provider" status entries from real errors.
//
// Parameters:
//   - err: error returned from status or action execution.
func IsNoProvider(err error) bool {
	return errors.Is(err, errNoProvider)
}

// provider looks up the [Provider] registered for p.Provider in m.Providers.
//
// Parameters:
//   - p: package whose Provider field is resolved.
//
// Returns errNoProvider when p.Provider is empty, or an error if the provider
// name is not present in m.Providers.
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

// step is the per-package callback executed by [Manager.each],
// [Manager.runGroup], and [Manager.runOne] for a given action.
type step func(ctx context.Context, prov Provider, p Package) error

// each executes fn sequentially for every package in pkgs, continuing past
// individual failures and returning all non-skip errors joined together.
//
// Parameters:
//   - ctx: context passed to each step.
//   - action: verb used in progress and error messages ("install", "upgrade", "uninstall").
//   - pkgs: packages to process in order.
//   - fn: provider operation to invoke per package.
//   - tr: shared progress tracker updated as each package completes.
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

// runGroup executes fn for every package in pkgs using up to workers
// goroutines. When workers <= 1 it delegates directly to [Manager.each] without
// spawning extra goroutines. Errors are collected in slice order and joined.
//
// Parameters:
//   - ctx: context passed to each step.
//   - action: verb used in progress and error messages.
//   - pkgs: packages belonging to a single provider group.
//   - workers: concurrency limit for this group.
//   - fn: provider operation to invoke per package.
//   - tr: shared progress tracker across all groups of the run.
//   - gates: optional per-package dependency gates (non-nil for Install).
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

// runOne awaits any in-run dependencies in gates, resolves p's provider,
// executes fn, signals p's completion gate, records the result in tr via
// [Manager.report], and returns a wrapped error for real failures (returning
// nil for skipped or already-installed packages).
//
// Parameters:
//   - ctx: context passed to fn.
//   - action: action verb for reporting and error wrapping.
//   - p: package to process.
//   - fn: provider operation to run.
//   - tr: progress tracker for the enclosing run.
//   - gates: optional per-package dependency gates (non-nil for Install).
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

// counter holds the completed and total package counts for a single provider.
type counter struct {
	total int
	done  int
}

// tracker accumulates timing, per-provider progress, and outcome counts across
// all goroutines participating in a single [Manager] action. All mutations
// happen under [Manager.logMu].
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

// setVersions records the installed version of p before and after an upgrade
// so [Manager.report] can describe the change.
func (tr *tracker) setVersions(m *Manager, p Package, before, after string) {
	m.logMu.Lock()
	defer m.logMu.Unlock()
	if tr.versions == nil {
		tr.versions = make(map[string][2]string)
	}
	tr.versions[p.Label()] = [2]string{before, after}
}

// newTracker initializes a [tracker] pre-populated with overall and
// per-provider totals derived from pkgs, capturing the run start time.
//
// Parameters:
//   - pkgs: full set of packages included in the run.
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

// report updates tr's outcome and completion counters and writes one
// timestamped progress line to [Manager.Progress] (when non-nil).
//
// When multiple providers are present in the run, the counter displays both
// the provider-local count and the overall count (for example "2/15 (4/48)")
// so parallel provider progress is visually obvious. Detailed error text is
// omitted here and printed together at the end of the CLI command.
//
// Parameters:
//   - tr: shared tracker for the current run.
//   - action: action verb ("install", "upgrade", "uninstall").
//   - p: package that just finished.
//   - err: nil on success, errNoProvider or errAlreadyInstalled when skipped,
//     or the failure error.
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

// printSummary writes a final single-line summary to [Manager.Progress]
// showing total packages, elapsed duration, and counts of installed, already
// installed, skipped (when > 0), and failed packages.
//
// Parameters:
//   - tr: completed tracker from the finished Install run.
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
// interleaved lines from concurrent providers can be distinguished at a glance.
//
// Parameters:
//   - provider: provider name from [Package.Provider].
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

// paint wraps s in ANSI escape sequences for SGR code when [Manager.Color] is
// enabled; otherwise it returns s unchanged.
//
// Parameters:
//   - code: ANSI SGR parameter string (for example "31" for red).
//   - s: text to colorize.
func (m *Manager) paint(code, s string) string {
	if !m.Color {
		return s
	}
	return "\x1b[" + code + "m" + s + "\x1b[0m"
}

// pastTense converts an action verb into the past-tense label shown on
// successful progress lines ("install" -> "installed", etc.).
//
// Parameters:
//   - action: action verb passed to [Manager.report].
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

// Exec runs a mutating external command (such as installing or removing a
// package). It always logs the command via [Manager.Logf]; when [Manager.DryRun]
// is true, Exec returns ("", nil) without invoking [Manager.Runner].
//
// Parameters:
//   - ctx: context controlling cancellation of the command.
//   - name: executable name to run.
//   - args: arguments passed to name.
//
// Returns the command's captured stdout and any execution error.
func (m *Manager) Exec(ctx context.Context, name string, args ...string) (string, error) {
	m.Logf("    $ %s %s", name, strings.Join(args, " "))
	if m.DryRun {
		return "", nil
	}
	return m.runner().Run(ctx, name, args...)
}

// ExecInDir behaves like [Manager.Exec] while running the command in working
// directory dir when the underlying [Runner] implements [DirRunner].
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

// Query runs a read-only external command (such as `asdf latest` or
// `brew list --versions`) even when [Manager.DryRun] is true.
//
// When [Manager.Runner] is an [ExecRunner], Query strips any streaming Stdout
// or Stderr writers and runs a capture-only [ExecRunner] so internal inspection
// output never leaks to the user's terminal. Non-ExecRunner implementations
// (such as test fakes) are invoked directly so tests observe all queries.
//
// Parameters:
//   - ctx: context controlling cancellation of the command.
//   - name: executable name to run.
//   - args: arguments passed to name.
//
// Returns the command's captured stdout and any execution error.
func (m *Manager) Query(ctx context.Context, name string, args ...string) (string, error) {
	// Queries must not stream to the user's terminal, so use a capture-only runner.
	if _, ok := m.runner().(ExecRunner); ok {
		return ExecRunner{}.Run(ctx, name, args...)
	}
	return m.runner().Run(ctx, name, args...)
}

// runner returns [Manager.Runner], defaulting to a capture-only [ExecRunner]
// when Runner is nil.
func (m *Manager) runner() Runner {
	if m.Runner == nil {
		return ExecRunner{}
	}
	return m.Runner
}

// Logf writes a formatted line (with trailing newline) to [Manager.Log] when
// non-nil, guarded by logMu so concurrent providers do not interleave lines.
//
// Parameters:
//   - format: fmt.Fprintf format string (without trailing newline).
//   - a: format arguments.
func (m *Manager) Logf(format string, a ...any) {
	if m.Log != nil {
		m.logMu.Lock()
		defer m.logMu.Unlock()
		fmt.Fprintf(m.Log, format+"\n", a...)
	}
}

// Infof writes an informational message (with trailing newline) to
// [Manager.Progress] when non-nil, falling back to [Manager.Log]. Writes are
// guarded by logMu so concurrent providers do not interleave output.
//
// Parameters:
//   - format: fmt.Fprintf format string (without trailing newline).
//   - a: format arguments.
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
