package packages

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"

	"github.com/mateothegreat/envkit/envkit"
	"github.com/mateothegreat/envkit/envkit/packages"
	"github.com/spf13/cobra"
)

// newActionCmd builds a generic Cobra action subcommand (`use [package...]`)
// with a `-v`/`--verbose` flag that delegates execution to [runAction],
// enabling dependency resolution when use is "install".
func newActionCmd(opts *Options, use, short string,
	action func(*packages.Manager, context.Context, []packages.Package) error,
) *cobra.Command {
	var verbose bool
	cmd := &cobra.Command{
		Use:   use + " [package...]",
		Short: short,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runAction(cmd, opts, args, use == "install", action, verbose)
		},
	}
	cmd.Flags().
		BoolVarP(&verbose, "verbose", "v", false, "print timestamped progress lines for each package")
	return cmd
}

// runAction loads and validates the packages chosen by selected, selects
// single-package streaming vs batch capture mode, and executes action via
// [runPackagesAction].
//
// Purpose: connects manifest loading to [runPackagesAction] for commands that
// operate directly on positional package names.
//
// Value: automatically streams live command output only when the user named a
// single package and it resolved to one package, avoiding interleaved output
// when dependencies expand a single target into multiple installs.
//
// Impact: reads opts.File, mutates opts.installPath, and executes package
// provider commands via action.
//
// Arguments:
//   - cmd: non-nil Cobra command providing context and stdio streams.
//   - opts: non-nil shared root CLI options.
//   - selected: package labels to target; empty selects every entry in opts.File.
//   - withDeps: when true, includes transitive dependencies via
//     [loadPackagesWithDeps] (used by `install`).
//   - action: [envkit.Manager] method to execute on the resolved packages.
//   - verbose: when true, prints timestamped progress lines and disables the
//     Bubbletea batch progress UI.
//
// Returns any load/validation error, `"interrupted"` on cancellation, or a
// failure-count error after printing leaf errors via [printErrors].
//
// Examples:
//
//	err := runAction(cmd, opts, []string{"jq"}, true, (*packages.Manager).Install, false)
func runAction(cmd *cobra.Command, opts *Options, selected []string, withDeps bool,
	action func(*packages.Manager, context.Context, []packages.Package) error, verbose bool,
) error {
	var (
		pkgs []packages.Package
		err  error
	)
	if withDeps {
		pkgs, err = loadPackagesWithDeps(opts, selected)
	} else {
		pkgs, err = loadPackages(opts, selected)
	}
	if err != nil {
		return err
	}
	stream := len(pkgs) == 1 && len(selected) > 0
	return runPackagesAction(cmd, opts, pkgs, actionOpts{stream: stream, verbose: verbose}, action)
}

// actionOpts configures per-run output, streaming, and override behavior for
// [runPackagesAction].
type actionOpts struct {
	// actionName labels interrupt messages and the batch progress summary
	// (e.g. "install", "upgrade", "uninstall"); defaults to cmd.Name().
	actionName string
	// stream forwards subprocess stdio live to the terminal when true; when
	// false, subprocess output is captured quietly.
	stream bool
	// verbose enables timestamped per-package progress lines and bypasses the
	// Bubbletea progress UI.
	verbose bool
	// extraCmds maps package labels to CLI-supplied post-install shell commands.
	extraCmds map[string][]string
	// force maps package labels that should reinstall even if already installed.
	force map[string]bool
}

// runPackagesAction executes action on pkgs with the configured streaming,
// sudo pre-authentication, progress UI, cancellation, and error-reporting policy.
//
// Purpose: provides one execution pipeline shared by `add`, `install`,
// `upgrade`, and `uninstall` so batch progress, Ctrl+C handling, sudo caching,
// and error formatting behave identically everywhere.
//
// Value: pre-authenticates sudo before raw-mode TUI or concurrent workers
// start, switches cleanly between live streaming, Bubbletea progress UI, and
// plain/verbose output, and flattens nested multi-errors into readable output.
//
// Impact: executes external provider/shell commands (unless opts.DryRun is
// true), may prompt for sudo on interactive TTYs via [ensureSudoAuth], writes
// progress and error summaries to cmd.OutOrStdout(), and suppresses m.Log
// outside dry-run mode. Multi-package non-dry-run color TTY runs without
// ao.stream or ao.verbose enter Bubbletea raw mode via [runBatchWithProgressUI].
//
// Why it exists: calling [envkit.Manager] methods directly would force every
// subcommand to reimplement sudo pre-auth, raw-mode Ctrl+C handling, single-vs-
// batch output capture, and nested error flattening.
//
// Arguments:
//   - cmd: non-nil Cobra command with a non-nil Context() and stdio streams.
//   - opts: non-nil shared root CLI options (DryRun, Workers, installPath).
//   - pkgs: pre-validated packages to act on.
//   - ao: per-run streaming, verbosity, extra commands, and force overrides.
//   - action: [envkit.Manager] method to invoke on pkgs.
//
// Returns nil on success, an error wrapping the sudo failure if pre-auth fails,
// errors.New("interrupted") on cancellation, or `"<N> package(s) failed"`
// after writing all flattened leaf errors to stdout.
//
// Constraints: cmd and cmd.Context() must be non-nil (Cobra sets a default
// context during Execute/ExecuteContext).
//
// Examples:
//
//	ao := actionOpts{actionName: "upgrade", stream: len(pkgs) == 1, verbose: verbose}
//	err := runPackagesAction(cmd, opts, pkgs, ao, (*packages.Manager).Upgrade)
func runPackagesAction(cmd *cobra.Command, opts *Options, pkgs []packages.Package, ao actionOpts,
	action func(*packages.Manager, context.Context, []packages.Package) error,
) error {
	m := newManager(cmd, opts)
	// Stream command output when targeting a single package; swallow it for batch runs.
	if !ao.stream {
		m.Runner = envkit.ExecRunner{}
	}
	m.Progress = cmd.OutOrStdout()
	m.Verbose = ao.verbose
	m.Color = useColor(cmd.OutOrStdout())
	m.ExtraCommands = ao.extraCmds
	m.Force = ao.force
	if !opts.DryRun {
		m.Log = nil // dry-run prints the commands it would run
	}
	actionName := ao.actionName
	if actionName == "" && cmd != nil {
		actionName = cmd.Name()
	}
	if !opts.DryRun && anyNeedsSudo(pkgs) && cmd != nil && isTTY(cmd.InOrStdin()) {
		if err := ensureSudoAuth(cmd); err != nil {
			return fmt.Errorf("sudo authentication failed: %w", err)
		}
	}
	var err error
	interrupted := false
	if !ao.stream && !opts.DryRun && len(pkgs) > 1 && m.Color && !ao.verbose {
		interrupted, err = runBatchWithProgressUI(cmd, m, actionName, pkgs, action)
	} else {
		err = action(m, cmd.Context(), pkgs)
	}
	if interrupted || cmd.Context().Err() != nil {
		fmt.Fprintf(
			cmd.OutOrStdout(),
			"\n%s interrupted; remaining packages were not processed\n",
			actionName,
		)
		return errors.New("interrupted")
	}
	if err != nil {
		printErrors(cmd.OutOrStdout(), err, m.Color)
		return fmt.Errorf("%d package(s) failed", countErrors(err))
	}
	return nil
}

// useColor reports whether ANSI escape sequences should be emitted to w.
//
// Purpose: prevents raw ANSI codes from polluting piped output, log files,
// tests, or environments where the user opted out via NO_COLOR.
//
// Value: centralizes the NO_COLOR convention and character-device check so
// every subcommand, table, and error formatter agrees on color enablement.
//
// Impact: reads the NO_COLOR environment variable and stats w when it is an
// *os.File. Also gates whether [runPackagesAction] uses the Bubbletea progress UI.
//
// Arguments:
//   - w: output writer (typically cmd.OutOrStdout() or cmd.ErrOrStderr()).
//
// Returns true only when NO_COLOR is unset/empty and w is an *os.File backed
// by a character device (os.ModeCharDevice).
//
// Examples:
//
//	if useColor(cmd.OutOrStdout()) {
//		// emit ANSI-styled table or colored status lines
//	}
func useColor(w io.Writer) bool {
	if os.Getenv("NO_COLOR") != "" {
		return false
	}
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	fi, err := f.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}

// printErrors expands joined errors in err via [flatten] and writes each leaf
// error indented under an "\nerrors:" header to w, wrapping lines in ANSI red
// when color is true. Does nothing if err yields no leaf errors.
func printErrors(w io.Writer, err error, color bool) {
	msgs := flatten(err)
	if len(msgs) == 0 {
		return
	}
	fmt.Fprintln(w, "\nerrors:")
	for _, e := range msgs {
		line := "  " + e.Error()
		if color {
			line = "\x1b[31m" + line + "\x1b[0m"
		}
		fmt.Fprintln(w, line)
	}
}

// countErrors returns the number of leaf errors inside err after recursively
// expanding nested multi-errors via [flatten].
func countErrors(err error) int {
	return len(flatten(err))
}

// flatten recursively expands multi-errors implementing `Unwrap() []error`
// (such as [errors.Join]) into leaf errors. Required because [envkit.Manager]
// joins per-provider errors that themselves join per-package errors. Returns
// nil when err is nil.
func flatten(err error) []error {
	if err == nil {
		return nil
	}
	if multi, ok := err.(interface{ Unwrap() []error }); ok {
		var out []error
		for _, e := range multi.Unwrap() {
			out = append(out, flatten(e)...)
		}
		return out
	}
	return []error{err}
}

// sudoNeedsPromptFn reports whether cached sudo credentials are missing or
// expired (`sudo -n true` fails). Package-level seam overridden in tests; not
// safe for concurrent mutation across parallel tests.
var sudoNeedsPromptFn = func(ctx context.Context) bool {
	return exec.CommandContext(ctx, "sudo", "-n", "true").Run() != nil
}

// sudoPromptFn refreshes the caller's sudo timestamp interactively via
// `sudo -v` attached to cmd's stdio streams. Package-level seam overridden in
// tests; not safe for concurrent mutation across parallel tests.
var sudoPromptFn = func(cmd *cobra.Command) error {
	c := exec.CommandContext(cmd.Context(), "sudo", "-v")
	c.Stdin = cmd.InOrStdin()
	c.Stdout = cmd.OutOrStdout()
	c.Stderr = cmd.ErrOrStderr()
	return c.Run()
}

// packageNeedsSudo reports whether acting on p requires elevated privileges:
// either p.Sudo is explicitly set or p.Provider is "macports" (`port` always
// requires root).
func packageNeedsSudo(p packages.Package) bool {
	return p.Sudo || p.Provider == "macports"
}

func anyNeedsSudo(pkgs []packages.Package) bool {
	for _, p := range pkgs {
		if packageNeedsSudo(p) {
			return true
		}
	}
	return false
}

// ensureSudoAuth ensures a valid sudo credential timestamp exists before
// running privileged package actions.
//
// Purpose: triggers the interactive sudo password prompt once up front while
// the terminal is still in normal cooked mode.
//
// Value: avoids garbled or hanging password prompts inside Bubbletea raw-mode
// progress UIs or concurrent worker goroutines.
//
// Impact: executes `sudo -n true` via [sudoNeedsPromptFn] and, when credentials
// are not cached, prints a notice to cmd.ErrOrStderr() and runs `sudo -v`
// interactively via [sudoPromptFn].
//
// Arguments:
//   - cmd: non-nil Cobra command supplying Context() and stdio streams.
//
// Returns nil when credentials are already cached or `sudo -v` succeeds;
// otherwise returns the error from [sudoPromptFn].
//
// Examples:
//
//	if err := ensureSudoAuth(cmd); err != nil {
//		return fmt.Errorf("sudo authentication failed: %w", err)
//	}
func ensureSudoAuth(cmd *cobra.Command) error {
	if !sudoNeedsPromptFn(cmd.Context()) {
		return nil
	}
	fmt.Fprintln(cmd.ErrOrStderr(), "sudo authentication required:")
	return sudoPromptFn(cmd)
}
