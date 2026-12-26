// Package packages implements the `envkit packages` CLI subcommand group
// (`add`, `remove`, `list`, `search`, `status`, `install`, `upgrade`, and
// `uninstall`).
//
// Each subcommand lives in its own file and shares common flag state,
// config loading/validation, and [envkit.Manager] construction via [Options]
// and the helpers in options.go and action.go.
package packages

import (
	"os"

	"github.com/charmbracelet/x/term"
	"github.com/spf13/cobra"
)

// NewCmd builds the `packages` parent command and registers all package
// management subcommands on it.
//
// When invoked with no subcommand on an interactive terminal (`envkit packages`),
// it launches the interactive TUI dashboard (`browse`); otherwise it prints help.
//
// Parameters:
//   - opts: shared root flag values bound by cmd/envkit/main.go (--config,
//     --dry-run, --workers).
func NewCmd(opts *Options) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "packages",
		Short: "Manage packages listed in the packages file (opens TUI when run interactively)",
		PersistentPreRun: func(*cobra.Command, []string) {
			opts.Resolve()
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			if isTTY(cmd.InOrStdin()) && isTTY(cmd.OutOrStdout()) {
				return runBrowse(cmd, opts)
			}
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
	)
	return cmd
}

func isTTY(v any) bool {
	f, ok := v.(*os.File)
	if !ok || f == nil {
		return false
	}
	return term.IsTerminal(f.Fd())
}
