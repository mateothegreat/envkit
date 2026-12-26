package packages

import (
	"fmt"

	"github.com/mateothegreat/envkit/envkit"
	"github.com/spf13/cobra"
)

// newRemoveCmd builds the `packages remove <name>` (alias `rm`) subcommand,
// which deletes the matching entry from opts.File via [envkit.RemovePackage]
// without uninstalling the tool from the system.
//
// Parameters:
//   - opts: shared root CLI options providing opts.File.
func newRemoveCmd(opts *Options) *cobra.Command {
	return &cobra.Command{
		Use:               "remove <name>",
		Aliases:           []string{"rm"},
		Short:             "Remove a package from the file",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: completePackageNames(opts),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := args[0]
			if opts.DryRun {
				fmt.Fprintf(cmd.OutOrStdout(), "[dry-run] would remove %s from %s\n", name, opts.File)
				return nil
			}
			if err := envkit.RemovePackage(opts.File, name); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "removed %s from %s\n", name, opts.File)
			return nil
		},
	}
}
