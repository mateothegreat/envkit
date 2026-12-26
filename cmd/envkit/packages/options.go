package packages

import (
	"fmt"

	"github.com/mateothegreat/envkit/envkit"
	"github.com/mateothegreat/envkit/envkit/providers"
	"github.com/spf13/cobra"
)

// Options holds the root persistent flags shared across all `envkit packages`
// subcommands, plus config-derived values populated during [loadPackages].
type Options struct {
	// Config is the base config directory (or direct packages file path) from
	// `--config` / `-c`. Overrides ENVKIT_PATH and default directory search.
	Config string
	// File is the resolved path to the packages YAML file. Populated by
	// [Options.Resolve] from Config, ENVKIT_PATH, or default search (tests may
	// also set it directly).
	File string
	// DryRun prints mutating commands without executing them (--dry-run / -n).
	DryRun bool
	// Workers sets concurrency for status checks and parallel provider installs
	// (--workers / -w).
	Workers int

	// installPath caches the top-level `install_path` read from File by
	// loadPackages so newManager can pass it to [envkit.Manager.InstallPath].
	installPath string
}

// Resolve populates opts.File from `--config`, `ENVKIT_PATH`, recursive upward
// `.envkit/` discovery, `~/.envkit/`, `~/.config/envkit/`, and
// `./packages.yaml` when not already set directly.
func (o *Options) Resolve() {
	if o.Config != "" || o.File == "" {
		o.File = envkit.ResolvePackagesFile(envkit.DefaultPathOptions(o.Config))
	}
}

// loadPackages reads opts.File, validates every entry against all built-in
// providers via [envkit.Config.Validate], saves cfg.InstallPath onto opts, and
// returns the packages selected by names (or all packages when names is empty).
//
// Parameters:
//   - opts: shared CLI options providing File and receiving installPath.
//   - names: package labels requested by the user via positional args;
//     empty means select all entries in the file.
//
// Returns the selected packages, or an error if loading, validation, or
// selection fails.
func loadPackages(opts *Options, names []string) ([]envkit.Package, error) {
	return loadPackagesMode(opts, names, false)
}

// loadPackagesWithDeps behaves like [loadPackages] but also includes any
// transitive dependencies declared on the selected packages via
// [envkit.Config.SelectWithDeps], ordered so dependencies appear first.
//
// Parameters:
//   - opts: shared CLI options providing File and receiving installPath.
//   - names: package labels to select (empty selects all entries).
func loadPackagesWithDeps(opts *Options, names []string) ([]envkit.Package, error) {
	return loadPackagesMode(opts, names, true)
}

func loadPackagesMode(opts *Options, names []string, withDeps bool) ([]envkit.Package, error) {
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

// newManager constructs an [envkit.Manager] wired with Cobra's stdout/stderr
// streams, the built-in provider registry ([providers.All]), and settings from
// opts. Callers (such as [newActionCmd]) may override Runner, Progress, Color,
// or Log before invoking a manager method.
//
// Parameters:
//   - cmd: Cobra command supplying OutOrStdout and ErrOrStderr.
//   - opts: CLI options providing DryRun, Workers, and installPath.
func newManager(cmd *cobra.Command, opts *Options) *envkit.Manager {
	return &envkit.Manager{
		Runner:      envkit.ExecRunner{Stdin: cmd.InOrStdin(), Stdout: cmd.OutOrStdout(), Stderr: cmd.ErrOrStderr()},
		DryRun:      opts.DryRun,
		Workers:     opts.Workers,
		InstallPath: opts.installPath,
		Log:         cmd.ErrOrStderr(),
		Providers:   providers.All(),
	}
}

// statusText converts a [envkit.StatusResult] into the human-readable status
// string displayed by `packages list` and `packages status` ("installed",
// "not installed", "no provider", or "error").
//
// Parameters:
//   - r: status check outcome for a single package.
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
