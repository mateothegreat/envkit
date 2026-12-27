// File pull.go implements the `envkit dotfiles pull` subcommand.
//
// This is a thin CLI wrapper that calls library functions in envkit/dotfiles/pull.go.
package dotfiles

import (
	"fmt"

	dfpkg "github.com/mateothegreat/envkit/envkit/dotfiles"
	"strings"

	"github.com/spf13/cobra"
)

func newPullCmd(opts *Options) *cobra.Command {
	var branch string
	var profile string

	cmd := &cobra.Command{
		Use:   "pull [name...]",
		Short: "Pull dotfiles from remote git repositories",
		Long: `Pull changes from dotfiles with git-based providers.

Performs git pull operations on dotfiles repositories.

Supported providers: git, github (URL-based providers only)
Skip providers: local, curl (no git repository)`,
		RunE: func(cmd *cobra.Command, args []string) error {
			out := newPrinter(cmd.OutOrStderr())
			if opts.Config == nil {
				return fmt.Errorf("no dotfiles configuration found")
			}

			if err := opts.Config.Validate(); err != nil {
				return fmt.Errorf("invalid configuration: %w", err)
			}

			selected, err := selectDotfiles(opts.Config.Dotfiles, args, profile)
			if err != nil {
				return err
			}

			// Pull each dotfile
			out.heading("Pulling dotfiles...")
					var failures []string

			var up, pulled, cloned, skipped, failed int
			for _, d := range selected {
				res, err := dfpkg.PullDotfile(d, dfpkg.PullOptions{DryRun: opts.DryRun, Branch: branch})
				switch {
				case err != nil:
					out.fail("%s: %v", d.Name, err)
					failures = append(failures, d.Name)
					failed++
				case strings.HasPrefix(res.Status, dfpkg.PullSkippedPrefix):
					out.skip("%s: %s", d.Name, res.Status)
					skipped++
				case res.Status == dfpkg.PullUpToDate:
					out.note("%s: up to date at %s", d.Name, res.Head)
					up++
				case res.Status == dfpkg.PullCloned:
					out.ok("%s: cloned", d.Name)
					cloned++
				default:
					out.ok("%s: %s %d commit(s), HEAD now %s", d.Name, res.Status, len(res.Commits), res.Head)
					for _, c := range res.Commits {
						out.note("    %s", c)
					}
					pulled++
				}
			}

			// Print summary
			fmt.Fprintln(cmd.OutOrStderr())
			out.summary("Summary: %d pulled, %d cloned, %d up to date, %d skipped, %d failed",
				pulled, cloned, up, skipped, failed)

			if len(failures) > 0 {
				return fmt.Errorf("failed to pull %d dotfile(s): %v", len(failures), failures)
			}

			return nil
		},
	}

	cmd.Flags().StringVar(&profile, "profile", "", "pull only dotfiles that define this profile")
	cmd.Flags().StringVar(&branch, "branch", "", "pull from specific branch (optional, defaults to current branch)")

	return cmd
}
