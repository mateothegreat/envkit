// File browse.go implements the `envkit dotfiles browse` subcommand (stub).
package dotfiles

import (
	"fmt"

	"github.com/spf13/cobra"
)

func newBrowseCmd(opts *Options) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "browse",
		Short: "Interactive TUI dashboard for dotfiles",
		RunE: func(cmd *cobra.Command, _ []string) error {
			// TODO: implement interactive TUI using Bubbletea (similar to packages browse)
			fmt.Fprintf(cmd.OutOrStderr(), "TODO: implement dotfiles browse\n")
			return nil
		},
	}
	return cmd
}
