package packages

import (
	"fmt"

	"github.com/mateothegreat/envkit/envkit"
	"github.com/spf13/cobra"
)

// newUpgradeCmd builds the `packages upgrade [package...]` subcommand,
// supporting positional package names as well as `--provider` and `--tags`
// filters. With no package names it upgrades every package in the manifest.
//
// Parameters:
//   - opts: shared root CLI options.
func newUpgradeCmd(opts *Options) *cobra.Command {
	var provs []string
	var tags []string
	var verbose bool
	cmd := &cobra.Command{
		Use:       "upgrade [package...]",
		Aliases:   []string{"up"},
		Short:     "Upgrade packages (all when none given; supports --provider and --tags)",
		ValidArgsFunction: completePackageNames(opts),
		RunE: func(cmd *cobra.Command, args []string) error {
			pkgs, err := loadPackages(opts, args)
			if err != nil {
				return err
			}
			pkgs = envkit.FilterByProviders(pkgs, provs)
			pkgs = envkit.FilterByTags(pkgs, tags)
			if len(pkgs) == 0 {
				fmt.Fprintln(cmd.OutOrStdout(), "no matching packages to upgrade")
				return nil
			}
			stream := len(pkgs) == 1 && len(args) > 0
			return runPackagesAction(cmd, opts, pkgs, actionOpts{actionName: "upgrade", stream: stream, verbose: verbose}, (*envkit.Manager).Upgrade)
		},
	}
	cmd.Flags().StringSliceVar(&provs, "provider", nil, "filter packages by provider(s) (e.g. --provider brew,uvx)")
	cmd.Flags().StringSliceVar(&tags, "tags", nil, "filter packages by tag(s) (e.g. --tags k8s,cli)")
	cmd.Flags().BoolVarP(&verbose, "verbose", "v", false, "print timestamped progress lines for each package")
	_ = cmd.RegisterFlagCompletionFunc("provider", completeProviders())
	_ = cmd.RegisterFlagCompletionFunc("tags", completeTags(opts))
	return cmd
}
