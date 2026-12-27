// File upgrade.go implements the `envkit packages upgrade` subcommand for
// upgrading installed packages through their configured providers.
//
// Purpose: gives users a single command to upgrade all declared packages or a
// filtered subset without invoking each package manager separately.
//
// Value: reuses [runPackagesAction] for single-package live streaming, batch
// progress UI, sudo pre-authentication, and aggregated error reporting.
//
// Impact: registered on `envkit packages` by [NewCmd]; mutates installed tools
// on the host unless opts.DryRun is set, and never modifies opts.File.

package packages

import (
	"fmt"

	"github.com/mateothegreat/envkit/envkit"
	"github.com/mateothegreat/envkit/envkit/packages"
	"github.com/spf13/cobra"
)

// newUpgradeCmd builds the `packages upgrade [package...]` subcommand (alias `up`).
//
// It loads the named packages (or every package in opts.File when no positional
// arguments are passed) without expanding transitive dependencies, applies
// `--provider` and `--tags` filters, prints "no matching packages to upgrade"
// if none match, and runs `(*packages.Manager).Upgrade` via [runPackagesAction].
// Output streams directly to the terminal only when a single explicitly named
// package is upgraded.
//
// Arguments:
//   - opts: shared root CLI options providing File, DryRun, and Workers; must be
//     non-nil.
//
// Returns a configured [*cobra.Command] whose RunE returns manifest load,
// validation, selection, cancellation, or aggregated upgrade failure errors.
//
// Example:
//
//	cmd := newUpgradeCmd(opts)
//	cmd.SetArgs([]string{"--provider", "brew", "--verbose"})
//	err := cmd.Execute()
func newUpgradeCmd(opts *Options) *cobra.Command {
	var provs []string
	var tags []string
	var verbose bool
	cmd := &cobra.Command{
		Use:               "upgrade [package...]",
		Aliases:           []string{"up"},
		Short:             "Upgrade packages (all when none given; supports --provider and --tags)",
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
			return runPackagesAction(
				cmd,
				opts,
				pkgs,
				actionOpts{actionName: "upgrade", stream: stream, verbose: verbose},
				(*packages.Manager).Upgrade,
			)
		},
	}
	cmd.Flags().
		StringSliceVar(&provs, "provider", nil, "filter packages by provider(s) (e.g. --provider brew,uvx)")
	cmd.Flags().StringSliceVar(&tags, "tags", nil, "filter packages by tag(s) (e.g. --tags k8s,cli)")
	cmd.Flags().
		BoolVarP(&verbose, "verbose", "v", false, "print timestamped progress lines for each package")
	_ = cmd.RegisterFlagCompletionFunc("provider", completeProviders())
	_ = cmd.RegisterFlagCompletionFunc("tags", completeTags(opts))
	return cmd
}
