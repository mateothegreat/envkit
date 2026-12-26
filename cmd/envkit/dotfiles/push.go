// File push.go implements the `envkit dotfiles push` subcommand.
//
// This is a thin CLI wrapper that calls library functions in envkit/dotfiles/push.go.
package dotfiles

import (
	"fmt"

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
		Long: `Push changes to dotfiles with git-based providers.

Performs git add, commit, and push operations on dotfiles repositories.

Supported providers: git, github (URL-based providers only)
Skip providers: local, curl (no git repository)`,
		RunE: func(cmd *cobra.Command, args []string) error {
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
				fmt.Fprintf(cmd.OutOrStderr(), "⚠ WARNING: Using --force flag for git push (dangerous!)\n")
			}

			// Select dotfiles
			var selected []*dfpkg.Dotfile
			if len(args) > 0 {
				// If names given, push only specified dotfiles
				nameMap := make(map[string]bool)
				for _, name := range args {
					nameMap[name] = true
				}
				for _, d := range opts.Config.Dotfiles {
					if nameMap[d.Name] {
						selected = append(selected, d)
					}
				}
			} else {
				// If no names given, push all git-based dotfiles
				for _, d := range opts.Config.Dotfiles {
					provider := d.ProviderOrDefault()
					if provider == "git" || provider == "github" {
						selected = append(selected, d)
					}
				}
			}

			// Push each dotfile
			fmt.Fprintf(cmd.OutOrStderr(), "Pushing dotfiles...\n")
			var pushed, committed, skipped, failed int
			var failures []string

			for _, d := range selected {
				// Call library function
				pushOpts := dfpkg.PushOptions{
					DryRun:  opts.DryRun,
					Force:   force,
					Branch:  branch,
					Message: message,
				}
				status, err := dfpkg.PushDotfile(d, pushOpts)
				if err != nil {
					fmt.Fprintf(cmd.OutOrStderr(), "✗ %s: %v\n", d.Name, err)
					failures = append(failures, d.Name)
					failed++
				} else {
					fmt.Fprintf(cmd.OutOrStderr(), "✓ %s: %s\n", d.Name, status)
					switch status {
					case "committed and pushed":
						pushed++
					case "nothing to commit":
						committed++
					default:
						skipped++
					}
				}
			}

			// Print summary
			fmt.Fprintf(cmd.OutOrStderr(), "\nSummary: %d pushed, %d committed, %d skipped, %d error\n",
				pushed, committed, skipped, failed)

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
