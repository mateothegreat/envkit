// File pull.go implements the `envkit dotfiles pull` subcommand.
//
// This is a thin CLI wrapper that calls library functions in envkit/dotfiles/pull.go.
package dotfiles

import (
	"fmt"

	dfpkg "github.com/mateothegreat/envkit/envkit/dotfiles"
	"github.com/spf13/cobra"
)

func newPullCmd(opts *Options) *cobra.Command {
	var branch string

	cmd := &cobra.Command{
		Use:   "pull [name...]",
		Short: "Pull dotfiles from remote git repositories",
		Long: `Pull changes from dotfiles with git-based providers.

Performs git pull operations on dotfiles repositories.

Supported providers: git, github (URL-based providers only)
Skip providers: local, curl (no git repository)`,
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
				// If names given, pull only specified dotfiles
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
				// If no names given, pull all git-based dotfiles
				for _, d := range opts.Config.Dotfiles {
					provider := d.ProviderOrDefault()
					if provider == "git" || provider == "github" {
						selected = append(selected, d)
					}
				}
			}

			// Pull each dotfile
			fmt.Fprintf(cmd.OutOrStderr(), "Pulling dotfiles...\n")
			var pulled, skipped, failed int
			var failures []string

			for _, d := range selected {
				// Call library function
				pullOpts := dfpkg.PullOptions{
					DryRun: opts.DryRun,
					Branch: branch,
				}
				status, err := dfpkg.PullDotfile(d, pullOpts)
				if err != nil {
					fmt.Fprintf(cmd.OutOrStderr(), "✗ %s: %v\n", d.Name, err)
					failures = append(failures, d.Name)
					failed++
				} else {
					fmt.Fprintf(cmd.OutOrStderr(), "✓ %s: %s\n", d.Name, status)
					switch status {
					case "pulled":
						pulled++
					default:
						skipped++
					}
				}
			}

			// Print summary
			fmt.Fprintf(cmd.OutOrStderr(), "\nSummary: %d pulled, %d skipped, %d error\n",
				pulled, skipped, failed)

			if len(failures) > 0 {
				return fmt.Errorf("failed to pull %d dotfile(s): %v", len(failures), failures)
			}

			return nil
		},
	}

	cmd.Flags().StringVar(&branch, "branch", "", "pull from specific branch (optional, defaults to current branch)")

	return cmd
}
