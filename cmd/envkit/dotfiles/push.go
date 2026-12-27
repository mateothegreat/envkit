// File push.go implements the `envkit dotfiles push` subcommand.
//
// This is a thin CLI wrapper that calls library functions in envkit/dotfiles/push.go.
package dotfiles

import (
	"fmt"
	"strings"

	dfpkg "github.com/mateothegreat/envkit/envkit/dotfiles"
	"github.com/spf13/cobra"
)

func newPushCmd(opts *Options) *cobra.Command {
	var message string
	var branch string
	var force bool

	cmd := &cobra.Command{
		Use:   "push [name...]",
		Short: "Push dotfiles to remote git repositories",
		Long: `Commit and push the changes in dotfiles repositories.

For each dotfile whose source is a git repository, every change is staged
and committed with --message, and the branch is pushed to the "origin" remote.
The push also runs when there is nothing to commit, so commits made by hand
are sent too.

The provider does not matter: a "provider: local" dotfile that points at a
git clone is pushed like a git or github one. A dotfile whose source is not a
git repository is skipped.

With names, only those dotfiles are pushed. Without names, all are.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			out := newPrinter(cmd.OutOrStderr())
			if opts.Config == nil {
				return fmt.Errorf("no dotfiles configuration found")
			}

			if err := opts.Config.Validate(); err != nil {
				return fmt.Errorf("invalid configuration: %w", err)
			}

			// Validate message flag is provided
			if message == "" {
				return fmt.Errorf("--message flag is required")
			}

			// Warn about force flag if used
			if force && !opts.DryRun {
				out.warn("WARNING: Using --force flag for git push (dangerous!)")
			}

			selected, err := selectForPush(opts.Config.Dotfiles, args)
			if err != nil {
				return err
			}

			// Push each dotfile
			out.heading("Pushing dotfiles...")
			if len(selected) == 0 {
				out.note("no dotfiles are configured")
			}
			var pushed, upToDate, skipped, failed int
			var failures []string

			for _, d := range selected {
				status, err := dfpkg.PushDotfile(d, dfpkg.PushOptions{
					DryRun:  opts.DryRun,
					Force:   force,
					Branch:  branch,
					Message: message,
				})
				switch {
				case err != nil:
					out.fail("%s: %v", d.Name, err)
					failures = append(failures, d.Name)
					failed++
				case strings.HasPrefix(status, dfpkg.PushSkippedPrefix):
					out.skip("%s: %s", d.Name, status)
					skipped++
				case opts.DryRun:
					// Nothing was inspected, so the real outcome is unknown.
					out.dryRun("[dry-run] %s: would commit and push", d.Name)
					pushed++
				case status == dfpkg.PushUpToDate:
					out.note("%s: %s", d.Name, status)
					upToDate++
				default:
					out.ok("%s: %s", d.Name, status)
					pushed++
				}
			}

			// Print summary
			fmt.Fprintln(cmd.OutOrStderr())
			out.summary("Summary: %d pushed, %d up to date, %d skipped, %d failed",
				pushed, upToDate, skipped, failed)

			if len(failures) > 0 {
				return fmt.Errorf("failed to push %d dotfile(s): %v", len(failures), failures)
			}

			return nil
		},
	}

	cmd.Flags().StringVarP(&message, "message", "m", "", "commit message (required)")
	cmd.Flags().StringVar(&branch, "branch", "", "push to specific branch (optional, defaults to current branch)")
	cmd.Flags().BoolVar(&force, "force", false, "force push with git push --force (dangerous!)")

	return cmd
}

// selectForPush returns the dotfiles to push: the named ones, or all of them
// when no names are given. A name that matches no dotfile is an error.
func selectForPush(dotfiles []*dfpkg.Dotfile, names []string) ([]*dfpkg.Dotfile, error) {
	if len(names) == 0 {
		return dotfiles, nil
	}

	byName := make(map[string]*dfpkg.Dotfile, len(dotfiles))
	for _, d := range dotfiles {
		byName[d.Name] = d
	}
	var selected []*dfpkg.Dotfile
	var unknown []string
	for _, name := range names {
		d, ok := byName[name]
		if !ok {
			unknown = append(unknown, name)
			continue
		}
		selected = append(selected, d)
	}
	if len(unknown) > 0 {
		return nil, fmt.Errorf("unknown dotfile(s): %s", strings.Join(unknown, ", "))
	}
	return selected, nil
}
