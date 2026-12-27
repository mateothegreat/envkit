// File edit.go implements the `envkit dotfiles edit` subcommand (stub).
package dotfiles

import (
	"fmt"

	"github.com/spf13/cobra"
)

func newEditCmd(opts *Options) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "edit [name]",
		Short: "Interactively edit a dotfile entry",
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				return fmt.Errorf("specify a dotfile name to edit")
			}
			// TODO: implement interactive edit UI using Bubbletea
			newPrinter(cmd.OutOrStderr()).warn("TODO: implement dotfiles edit %s", args[0])
			return nil
		},
	}
	return cmd
}
