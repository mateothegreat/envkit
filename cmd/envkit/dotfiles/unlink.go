// File unlink.go implements the `envkit dotfiles unlink` subcommand.
package dotfiles

import (
	"fmt"

	dfpkg "github.com/mateothegreat/envkit/envkit/dotfiles"
	"github.com/spf13/cobra"
)

func newUnlinkCmd(opts *Options) *cobra.Command {
	var restoreBackup bool

	cmd := &cobra.Command{
		Use:   "unlink [name...]",
		Short: "Unlink dotfiles",
		RunE: func(cmd *cobra.Command, args []string) error {
			if opts.Config == nil {
				return fmt.Errorf("no dotfiles configuration found")
			}

			if err := opts.Config.Validate(); err != nil {
				return fmt.Errorf("invalid configuration: %w", err)
			}

			// Select dotfiles
			if len(args) == 0 {
				return fmt.Errorf("specify at least one dotfile name to unlink")
			}

			nameMap := make(map[string]bool)
			for _, name := range args {
				nameMap[name] = true
			}

			var selected []*dfpkg.Dotfile
			for _, d := range opts.Config.Dotfiles {
				if nameMap[d.Name] {
					selected = append(selected, d)
				}
			}

			// Unlink each dotfile
			mgr := dfpkg.NewManager(opts.DryRun, false)
			var failures []string
			for _, d := range selected {
				if err := mgr.Unlink(cmd.Context(), d); err != nil {
					fmt.Fprintf(cmd.OutOrStderr(), "✗ %s: %v\n", d.Name, err)
					failures = append(failures, d.Name)
				} else {
					fmt.Fprintf(cmd.OutOrStderr(), "✓ %s unlinked\n", d.Name)
				}
			}

			if len(failures) > 0 {
				return fmt.Errorf("failed to unlink %d dotfile(s): %v", len(failures), failures)
			}

			fmt.Fprintf(cmd.OutOrStderr(), "summary: unlinked %d dotfile(s)\n", len(selected))
			return nil
		},
	}

	cmd.Flags().BoolVar(&restoreBackup, "restore-backup", false, "restore from .bak files if present")
	return cmd
}
