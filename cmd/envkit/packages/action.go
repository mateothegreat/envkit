package packages

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"

	"github.com/mateothegreat/envkit/envkit"
	"github.com/spf13/cobra"
)

// newActionCmd builds a Cobra subcommand (`install`, `upgrade`, or `uninstall`)
// that runs action on either all configured packages or a subset chosen via
// positional arguments.
//
// Output policy:
//   - When targeting a single explicitly named package, command stdout/stderr
//     streams live to the terminal so the user can watch build/download output.
//   - When running in batch mode (no packages named, or multiple packages),
//     command output is captured quietly and one colorized progress line per
//     package is printed instead; any collected errors are printed together at
//     the end via [printErrors].
//
// Parameters:
//   - opts: shared root CLI options.
//   - use: Cobra subcommand name ("install", "upgrade", or "uninstall").
//   - short: one-line Cobra help description.
//   - action: [envkit.Manager] method to execute on the selected packages.
func newActionCmd(opts *Options, use, short string,
	action func(*envkit.Manager, context.Context, []envkit.Package) error,
) *cobra.Command {
	var verbose bool
	cmd := &cobra.Command{
		Use:   use + " [package...]",
		Short: short,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runAction(cmd, opts, args, use == "install", action, verbose)
		},
	}
	cmd.Flags().BoolVarP(&verbose, "verbose", "v", false, "print timestamped progress lines for each package")
	return cmd
}

// runAction loads and validates the packages chosen by selected (all packages
// when selected is empty), configures an [envkit.Manager] with the single-vs-
// batch output policy, runs action, and prints collected errors on failure.
//
// Parameters:
//   - cmd: Cobra command providing context and output streams.
//   - opts: shared root CLI options.
//   - selected: package labels to target; empty selects every package in opts.File.
//   - withDeps: when true, transitive dependencies of selected packages are
//     included via [loadPackagesWithDeps] (used by `install`).
//   - action: [envkit.Manager] method to execute on the resolved packages.
func runAction(cmd *cobra.Command, opts *Options, selected []string, withDeps bool,
	action func(*envkit.Manager, context.Context, []envkit.Package) error, verbose bool,
) error {
	var (
		pkgs []envkit.Package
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

// actionOpts configures per-run output and override behavior for
// [runPackagesAction].
type actionOpts struct {
	actionName string
	stream     bool
	verbose    bool
	extraCmds  map[string][]string
	force      map[string]bool
}

// runPackagesAction executes action on an already-resolved slice of packages,
// optionally streaming command stdout/stderr, rendering a live Bubbletea
// progress UI for multi-package interactive TTY runs, or writing timestamped
// progress lines, and printing collected errors on failure.
//
// Parameters:
//   - cmd: Cobra command providing context and output streams.
//   - opts: shared root CLI options.
//   - pkgs: packages to act on.
//   - ao: per-run streaming, explicit command, and force-reinstall settings.
//   - action: [envkit.Manager] method to execute on pkgs.
func runPackagesAction(cmd *cobra.Command, opts *Options, pkgs []envkit.Package, ao actionOpts,
	action func(*envkit.Manager, context.Context, []envkit.Package) error,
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
		fmt.Fprintf(cmd.OutOrStdout(), "\n%s interrupted; remaining packages were not processed\n", actionName)
		return errors.New("interrupted")
	}
	if err != nil {
		printErrors(cmd.OutOrStdout(), err, m.Color)
		return fmt.Errorf("%d package(s) failed", countErrors(err))
	}
	return nil
}

// useColor reports whether ANSI color output should be enabled for w: it
// returns true only when the NO_COLOR environment variable is unset/empty and
// w is an *os.File connected to a character device (TTY), so redirected or
// piped output stays plain text.
//
// Parameters:
//   - w: output writer (typically cmd.OutOrStdout()).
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

// printErrors expands joined errors from err and writes them under an
// "errors:" heading after progress output completes, coloring each line red
// when color is true.
//
// Parameters:
//   - w: destination writer.
//   - err: error (possibly multi-error from errors.Join) returned by an action.
//   - color: whether to wrap error lines in ANSI red escape sequences.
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

// countErrors returns the number of individual leaf errors inside err after
// recursively expanding any [errors.Join] multi-errors.
//
// Parameters:
//   - err: error returned by an action.
func countErrors(err error) int {
	return len(flatten(err))
}

// flatten recursively unwraps multi-errors implementing `Unwrap() []error`
// (such as those returned by [errors.Join]) into a flat slice of leaf errors.
// Because [envkit.Manager.Install] joins per-provider errors which themselves
// join per-package errors, recursion is required to list every failure cleanly.
//
// Parameters:
//   - err: nil, a single error, or a nested multi-error.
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

var sudoNeedsPromptFn = func(ctx context.Context) bool {
	return exec.CommandContext(ctx, "sudo", "-n", "true").Run() != nil
}

var sudoPromptFn = func(cmd *cobra.Command) error {
	c := exec.CommandContext(cmd.Context(), "sudo", "-v")
	c.Stdin = cmd.InOrStdin()
	c.Stdout = cmd.OutOrStdout()
	c.Stderr = cmd.ErrOrStderr()
	return c.Run()
}

func packageNeedsSudo(p envkit.Package) bool {
	return p.Sudo || p.Provider == "macports"
}

func anyNeedsSudo(pkgs []envkit.Package) bool {
	for _, p := range pkgs {
		if packageNeedsSudo(p) {
			return true
		}
	}
	return false
}

func ensureSudoAuth(cmd *cobra.Command) error {
	if !sudoNeedsPromptFn(cmd.Context()) {
		return nil
	}
	fmt.Fprintln(cmd.ErrOrStderr(), "sudo authentication required:")
	return sudoPromptFn(cmd)
}
