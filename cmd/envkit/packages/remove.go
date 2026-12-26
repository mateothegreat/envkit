package packages

import (
	"fmt"

	"github.com/mateothegreat/envkit/envkit"
	"github.com/spf13/cobra"
)

// newRemoveCmd builds the `packages remove <name>` (alias `rm`) subcommand.
//
// Purpose: removes a single declared package entry from opts.File without
// uninstalling the corresponding tool from the local system.
//
// Value: supports `--dry-run`, tab-completes declared package labels via
// [completePackageNames], and preserves surrounding YAML comments and formatting
// via [envkit.RemovePackage].
//
// Impact: mutates opts.File on disk when opts.DryRun is false; leaves installed
// binaries untouched (use `packages uninstall --remove` to also uninstall).
//
// Arguments:
//   - opts: non-nil shared root CLI options providing File and DryRun.
//
// Returns the configured `remove` *cobra.Command.
//
// Examples:
//
//	parent.AddCommand(newRemoveCmd(opts))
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
