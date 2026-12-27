// Package packages implements the `envkit packages` CLI subcommand group
// (`add`, `edit`, `remove`, `list`, `search`, `status`, `install`, `upgrade`,
// `uninstall`, `doctor`, `import`, and `browse`).
//
// Purpose: provides the Cobra command tree, interactive Bubbletea workflows,
// styled terminal tables, shell completions, and metadata autofill layered on
// top of package [envkit].
//
// Value: keeps manifest loading, provider validation, dry-run handling,
// color/TTY detection, and [envkit.Manager] construction consistent across
// every subcommand via [Options] and the shared helpers in options.go and
// action.go.
//
// Impact: subcommand names, aliases, flag bindings, and stdout/stderr output
// contracts are user-facing CLI interfaces relied upon by shell scripts and
// shell completion hooks.
package packages

import (
	"os"

	"github.com/charmbracelet/x/term"
	"github.com/spf13/cobra"
)

// NewCmd builds the `packages` parent Cobra command and attaches all 12
// package management subcommands to it.
//
// Purpose: composes the entire `envkit packages` command subtree behind a
// single shared [Options] instance bound by cmd/envkit/main.go.
//
// Value: ensures every subcommand resolves the active manifest via
// PersistentPreRun before running and gives interactive terminal users instant
// access to the `browse` TUI via `envkit packages browse`.
//
// Impact: registers a PersistentPreRun hook that mutates opts.File via
// [Options.Resolve] before any child subcommand executes. Changing subcommand
// names or the interactive fallback breaks scripts and user muscle memory.
//
// Why it exists: launching `browse` only when both stdin and stdout are TTYs
// lets interactive users open the dashboard directly while non-interactive
// pipes and tests safely print Cobra help instead of hanging on raw-mode TUI.
//
// Arguments:
//   - opts: non-nil shared root flag state (--config, --dry-run, --workers)
//     populated by the root command or test setup; its File field is resolved
//     in PersistentPreRun.
//
// Returns the configured parent *cobra.Command ready to attach to the root
// command or execute directly in tests.
//
// Examples:
//
//	opts := &packages.Options{File: "/tmp/packages.yaml", Workers: 4}
//	cmd := packages.NewCmd(opts)
//	cmd.SetArgs([]string{"list", "--missing"})
//	_ = cmd.Execute()
func NewCmd(opts *Options) *cobra.Command {
	var cmd *cobra.Command
	cmd = &cobra.Command{
		Use:   "packages",
		Short: "Manage packages listed in the packages file",
		PersistentPreRun: func(c *cobra.Command, args []string) {
			if parent := cmd.Parent(); parent != nil && parent.PersistentPreRun != nil {
				parent.PersistentPreRun(c, args)
			}
			opts.Resolve()
		},
		// Bare `envkit packages` prints help; use `envkit packages browse` for the TUI.
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cmd.Help()
		},
	}
	cmd.AddCommand(
		newAddCmd(opts),
		newEditCmd(opts),
		newRemoveCmd(opts),
		newListCmd(opts),
		newSearchCmd(opts),
		newStatusCmd(opts),
		newInstallCmd(opts),
		newUpgradeCmd(opts),
		newUninstallCmd(opts),
		newDoctorCmd(opts),
		newImportCmd(opts),
		newBrowseCmd(opts),
		newProvidersCmd(opts),
	)
	return cmd
}

// isTTY reports whether v is a non-nil *os.File connected to a terminal.
// Non-file io.Reader/io.Writer values (such as bytes.Buffer in tests) return false.
func isTTY(v any) bool {
	f, ok := v.(*os.File)
	if !ok || f == nil {
		return false
	}
	return term.IsTerminal(f.Fd())
}
