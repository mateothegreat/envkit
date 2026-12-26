// File add.go implements the `envkit dotfiles add` subcommand (stub).
package dotfiles

import (
	"fmt"

	"github.com/spf13/cobra"
)

func newAddCmd(opts *Options) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "add [name]",
		Short: "Add a new dotfile with interactive wizard",
		RunE: func(cmd *cobra.Command, args []string) error {
			// TODO: implement interactive add wizard using Bubbletea
			fmt.Fprintf(cmd.OutOrStderr(), "TODO: implement dotfiles add\n")
			return nil
		},
	}
	return cmd
}
