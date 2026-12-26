// File link.go implements the `envkit dotfiles link` subcommand.
package dotfiles

import (
	"fmt"

	dfpkg "github.com/mateothegreat/envkit/envkit/dotfiles"
	"github.com/spf13/cobra"
)

func newLinkCmd(opts *Options) *cobra.Command {
	var force bool
	var backup bool
	var all bool

	cmd := &cobra.Command{
		Use:   "link [name...]",
		Short: "Link dotfiles (or all if no names given)",
		RunE: func(cmd *cobra.Command, args []string) error {
			if opts.Config == nil {
				return fmt.Errorf("no dotfiles configuration found")
			}

			if err := opts.Config.Validate(); err != nil {
				return fmt.Errorf("invalid configuration: %w", err)
			}

			// Select dotfiles
			var selected []*dfpkg.Dotfile
			if len(args) > 0 {
				nameMap := make(map[string]bool)
				for _, name := range args {
					nameMap[name] = true
				}
				for _, d := range opts.Config.Dotfiles {
					if nameMap[d.Name] {
						selected = append(selected, d)
					}
				}
			} else if all {
				selected = opts.Config.Dotfiles
			} else if len(args) == 0 && len(opts.Config.Dotfiles) > 0 {
				// If no names given and not --all, link only missing
				mgr := dfpkg.NewManager(opts.DryRun, false)
				for _, d := range opts.Config.Dotfiles {
					result := mgr.Check(cmd.Context(), d)
					if result.Status == dfpkg.StatusUnlinked || result.Status == dfpkg.StatusMissing {
						selected = append(selected, d)
					}
				}
			}

			// Link each dotfile
			mgr := dfpkg.NewManager(opts.DryRun, false)
			var failures []string
			for _, d := range selected {
				// Check status unless force
				if !force {
					result := mgr.Check(cmd.Context(), d)
					if result.Status == dfpkg.StatusLinked {
						fmt.Fprintf(cmd.OutOrStderr(), "✓ %s already linked\n", d.Name)
						continue
					}
					if result.Status == dfpkg.StatusMissing {
						fmt.Fprintf(cmd.OutOrStderr(), "✗ %s source not found\n", d.Name)
						failures = append(failures, d.Name)
						continue
					}
				}

				if err := mgr.Link(cmd.Context(), d); err != nil {
					fmt.Fprintf(cmd.OutOrStderr(), "✗ %s: %v\n", d.Name, err)
					failures = append(failures, d.Name)
				} else {
					fmt.Fprintf(cmd.OutOrStderr(), "✓ %s linked\n", d.Name)
				}
			}

			if len(failures) > 0 {
				return fmt.Errorf("failed to link %d dotfile(s): %v", len(failures), failures)
			}

			fmt.Fprintf(cmd.OutOrStderr(), "summary: linked %d dotfile(s)\n", len(selected))
			return nil
		},
	}

	cmd.Flags().BoolVar(&force, "force", false, "re-link even if already linked")
	cmd.Flags().BoolVar(&backup, "backup", false, "backup existing targets to .bak")
	cmd.Flags().BoolVar(&all, "all", false, "link all dotfiles")

	return cmd
}
