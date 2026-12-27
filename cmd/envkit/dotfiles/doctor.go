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
			out := newPrinter(cmd.OutOrStderr())

			// Validate config
			if err := opts.Config.Validate(); err != nil {
				out.fail("Configuration validation failed:")
				fmt.Fprintln(cmd.OutOrStderr(), err)
				return err
			}
			out.ok("Configuration is valid")

			// Check each dotfile
			mgr := dfpkg.NewManager(opts.DryRun, false)
			var issues []string
			for _, d := range opts.Config.Dotfiles {
				result := mgr.Check(cmd.Context(), d)
				switch result.Status {
				case dfpkg.StatusLinked:
					out.ok("%s linked", d.Name)
				case dfpkg.StatusCopied:
					out.ok("%s copied", d.Name)
				case dfpkg.StatusUnlinked:
					out.warn("%s not linked", d.Name)
					issues = append(issues, d.Name)
				case dfpkg.StatusMissing:
					out.fail("%s source not found", d.Name)
					issues = append(issues, d.Name)
				case dfpkg.StatusDrift:
					out.fail("%s has drift (source/target mismatch)", d.Name)
					issues = append(issues, d.Name)
				case dfpkg.StatusError:
					out.fail("%s error: %v", d.Name, result.Error)
					issues = append(issues, d.Name)
				}
			}

			fmt.Fprintln(cmd.OutOrStderr())
			if len(issues) > 0 {
				out.warn("%d dotfile(s) need attention", len(issues))
				return fmt.Errorf("doctor found issues")
			}

			out.summary("All %d dotfile(s) OK", len(opts.Config.Dotfiles))
			return nil
		},
	}

	return cmd
}
