package packages

import (
	"fmt"

	"github.com/mateothegreat/envkit/envkit"
	"github.com/mateothegreat/envkit/envkit/packages"
	"github.com/mateothegreat/envkit/envkit/providers"
	"github.com/spf13/cobra"
)

// Options holds root persistent flags shared across all `envkit packages`
// subcommands along with manifest-derived state cached during loading.
//
// Purpose: decouples subcommands from global flag variables so tests and
// callers can construct isolated command trees with explicit manifest paths
// and concurrency limits.
//
// Value: passes resolved manifest path, dry-run mode, worker concurrency, and
// top-level `install_path` uniformly from Cobra flag parsing down to
// [envkit.Manager].
//
// Impact: mutated in place by [Options.Resolve] (sets File) and by
// [loadPackages], [loadPackagesWithDeps], and [executeAdd] (caches
// installPath). The zero value is usable once [Options.Resolve] is called;
// Workers <= 0 falls back to [envkit.DefaultWorkers] inside [envkit.Manager].
type Options struct {
	// Config is the base config directory or direct packages file path from
	// `--config` / `-c`. When non-empty, [Options.Resolve] always overrides
	// File, ENVKIT_PATH, and default directory search.
	Config string
	// File is the resolved path to the packages YAML manifest. Populated by
	// [Options.Resolve], or set directly by tests when Config is empty.
	File string
	// DryRun prints mutating commands without executing them or modifying
	// File (`--dry-run` / `-n`).
	DryRun bool
	// Workers sets concurrency for status checks and parallel provider
	// installs (`--workers` / `-w`). Values <= 0 use [envkit.DefaultWorkers].
	Workers int
	// Debug enables verbose debug/trace logging (`--debug` / `-d`).
	Debug bool

	// installPath caches the top-level `install_path` read from File by
	// [loadPackagesMode] or [executeAdd] so [newManager] can forward it to
	// [envkit.Manager.InstallPath].
	installPath string
}

// Resolve populates o.File using [envkit.ResolvePackagesFile] when o.Config is
// set or o.File is empty.
//
// Purpose: establishes a single manifest resolution precedence across all
// subcommands and shell completion callbacks.
//
// Value: lets tests and callers pin o.File directly (leaving o.Config empty)
// without PersistentPreRun overwriting it, while still honoring `--config`.
//
// Impact: performs read-only filesystem stat probes via
// [envkit.ResolvePackagesFile] (checking `--config`, `ENVKIT_PATH`, upward
// `.envkit/`, `~/.envkit/`, `~/.config/envkit/`, and `./packages.yaml`) and
// mutates o.File in place. Never creates files or directories.
//
// Examples:
//
//	opts := &packages.Options{Config: "/tmp/envkit"}
//	opts.Resolve() // sets opts.File to "/tmp/envkit/packages.yaml"
//
//	pinned := &packages.Options{File: "/tmp/custom.yaml"}
//	pinned.Resolve() // keeps "/tmp/custom.yaml" unchanged
func (o *Options) Resolve() {
	if o.Config != "" || o.File == "" {
		o.File = envkit.ResolvePackagesFile(envkit.DefaultPathOptions(o.Config))
	}
}

// loadPackages loads and validates opts.File, caches cfg.InstallPath on opts,
// and returns the packages matching names (or every package when names is empty).
//
// Purpose: centralizes manifest loading, schema/provider validation, and
// package selection so subcommands never execute against an invalid manifest.
//
// Value: callers receive validated [packages.Package] entries and get
// opts.installPath populated automatically for subsequent [newManager] calls.
//
// Impact: reads opts.File from disk and mutates opts.installPath as a side
// effect. Validation errors are wrapped with opts.File for user diagnostics.
//
// Arguments:
//   - opts: non-nil CLI options providing File and receiving installPath.
//   - names: package labels requested by the user; empty selects all entries.
//
// Returns the selected packages, or an error if reading, YAML parsing,
// validation against [providers.All], or selection fails.
//
// Examples:
//
//	pkgs, err := loadPackages(opts, []string{"jq", "ripgrep"})
//	all, err := loadPackages(opts, nil)
func loadPackages(opts *Options, names []string) ([]packages.Package, error) {
	return loadPackagesMode(opts, names, false)
}

// loadPackagesWithDeps behaves like [loadPackages] but also includes transitive
// dependencies via [envkit.Config.SelectWithDeps], ordered dependencies-first.
// Used by `install` so prerequisites are installed before dependents.
func loadPackagesWithDeps(opts *Options, names []string) ([]packages.Package, error) {
	return loadPackagesMode(opts, names, true)
}

func loadPackagesMode(opts *Options, names []string, withDeps bool) ([]packages.Package, error) {
	cfg, err := envkit.Load(opts.File)
	if err != nil {
		return nil, err
	}
	if err := cfg.Validate(providers.All()); err != nil {
		return nil, fmt.Errorf("%s: %w", opts.File, err)
	}
	opts.installPath = cfg.InstallPath
	if withDeps {
		return cfg.SelectWithDeps(names)
	}
	return cfg.Select(names)
}

// newManager constructs an [envkit.Manager] wired to cmd's stdio streams,
// [providers.All], and settings from opts.
//
// Purpose: provides a single place to wire Cobra I/O, worker limits, dry-run
// mode, install_path, and the built-in provider registry into [envkit.Manager].
//
// Value: guarantees every subcommand starts with consistent runner I/O and
// provider mappings before applying per-command overrides.
//
// Impact: initializes Runner with live stdin/stdout/stderr and Log with stderr;
// callers such as [runPackagesAction] override Runner, Progress, Color, or Log
// before running batch or non-dry-run actions. Relies on opts.installPath
// already having been populated by [loadPackages] or [executeAdd].
//
// Arguments:
//   - cmd: non-nil Cobra command supplying InOrStdin, OutOrStdout, ErrOrStderr.
//   - opts: non-nil CLI options providing DryRun, Workers, and installPath.
//
// Returns a newly allocated *packages.Manager.
//
// Examples:
//
//	mgr := newManager(cmd, opts)
//	mgr.Color = useColor(cmd.OutOrStdout())
//	statuses := mgr.Status(cmd.Context(), pkgs)
func newManager(cmd *cobra.Command, opts *Options) *packages.Manager {
	return &envkit.Manager{
		Runner: envkit.ExecRunner{
			Stdin:  cmd.InOrStdin(),
			Stdout: cmd.OutOrStdout(),
			Stderr: cmd.ErrOrStderr(),
		},
		DryRun:      opts.DryRun,
		Workers:     opts.Workers,
		InstallPath: opts.installPath,
		Log:         cmd.ErrOrStderr(),
		Providers:   providers.All(),
	}
}

// statusText converts r into the display label used by `list`, `status`, and
// `browse` ("no provider", "error", "installed", or "not installed").
func statusText(r envkit.StatusResult) string {
	switch {
	case envkit.IsNoProvider(r.Err):
		return "no provider"
	case r.Err != nil:
		return "error"
	case r.Installed:
		return "installed"
	default:
		return "not installed"
	}
}
