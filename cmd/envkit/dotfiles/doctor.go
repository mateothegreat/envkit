// File doctor.go implements the `envkit dotfiles doctor` subcommand.
package dotfiles

import (
	"fmt"

	dfpkg "github.com/mateothegreat/envkit/envkit/dotfiles"
	"github.com/spf13/cobra"
)

func newDoctorCmd(opts *Options) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "doctor",
		Short: "Validate dotfiles manifest and check status",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if opts.Config == nil {
				return fmt.Errorf("no dotfiles configuration found")
			}

			// Validate config
			if err := opts.Config.Validate(); err != nil {
				fmt.Fprintf(cmd.OutOrStderr(), "✗ Configuration validation failed:\n%v\n", err)
				return err
			}
			fmt.Fprintf(cmd.OutOrStderr(), "✓ Configuration is valid\n")

			// Check each dotfile
			mgr := dfpkg.NewManager(opts.DryRun, false)
			var issues []string
			for _, d := range opts.Config.Dotfiles {
				result := mgr.Check(cmd.Context(), d)
				switch result.Status {
				case dfpkg.StatusLinked:
					fmt.Fprintf(cmd.OutOrStderr(), "✓ %s linked\n", d.Name)
				case dfpkg.StatusCopied:
					fmt.Fprintf(cmd.OutOrStderr(), "✓ %s copied\n", d.Name)
				case dfpkg.StatusUnlinked:
					fmt.Fprintf(cmd.OutOrStderr(), "⚠ %s not linked\n", d.Name)
					issues = append(issues, d.Name)
				case dfpkg.StatusMissing:
					fmt.Fprintf(cmd.OutOrStderr(), "✗ %s source not found\n", d.Name)
					issues = append(issues, d.Name)
				case dfpkg.StatusDrift:
					fmt.Fprintf(cmd.OutOrStderr(), "✗ %s has drift (source/target mismatch)\n", d.Name)
					issues = append(issues, d.Name)
				case dfpkg.StatusError:
					fmt.Fprintf(cmd.OutOrStderr(), "✗ %s error: %v\n", d.Name, result.Error)
					issues = append(issues, d.Name)
				}
			}

			if len(issues) > 0 {
				fmt.Fprintf(cmd.OutOrStderr(), "\n%d dotfile(s) need attention\n", len(issues))
				return fmt.Errorf("doctor found issues")
			}

			fmt.Fprintf(cmd.OutOrStderr(), "\nAll %d dotfile(s) OK\n", len(opts.Config.Dotfiles))
			return nil
		},
	}

	return cmd
}
