// File browse.go implements the `envkit dotfiles browse` subcommand (stub).
package dotfiles

import (
	"github.com/spf13/cobra"
)

func newBrowseCmd(opts *Options) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "browse",
		Short: "Interactive TUI dashboard for dotfiles",
		RunE: func(cmd *cobra.Command, _ []string) error {
			// TODO: implement interactive TUI using Bubbletea (similar to packages browse)
			newPrinter(cmd.OutOrStderr()).warn("TODO: implement dotfiles browse")
			return nil
		},
	}
	return cmd
}
