package packages

import (
	"fmt"

	"github.com/mateothegreat/envkit/envkit"
	"github.com/spf13/cobra"
)

// newStatusCmd builds the `packages status [package...]` subcommand, which
// checks whether each selected package (or all packages when none are named)
// is installed via [envkit.Manager.Status] and prints a compact three-column
// summary (name, provider, status). Supports `--provider`, `--tags`, and
// `--missing` filters.
//
// Parameters:
//   - opts: shared root CLI options providing File and Workers.
func newStatusCmd(opts *Options) *cobra.Command {
	var provs []string
	var tags []string
	var missing bool
	cmd := &cobra.Command{
		Use:               "status [package...]",
		Short:             "Show whether packages are installed",
		ValidArgsFunction: completePackageNames(opts),
		RunE: func(cmd *cobra.Command, args []string) error {
			pkgs, err := loadPackages(opts, args)
			if err != nil {
				return err
			}
			pkgs = envkit.FilterByProviders(pkgs, provs)
			pkgs = envkit.FilterByTags(pkgs, tags)
			for _, r := range newManager(cmd, opts).Status(cmd.Context(), pkgs) {
				if missing && r.Installed {
					continue
				}
				fmt.Fprintf(cmd.OutOrStdout(), "%-20s %-9s %s\n", r.Package.Label(), r.Package.Provider, statusText(r))
			}
			return nil
		},
	}
	cmd.Flags().StringSliceVar(&provs, "provider", nil, "filter packages by provider(s) (e.g. --provider brew,uvx)")
	cmd.Flags().StringSliceVar(&tags, "tags", nil, "filter packages by tag(s) (e.g. --tags k8s,cli)")
	cmd.Flags().BoolVar(&missing, "missing", false, "show only packages that are not installed")
	_ = cmd.RegisterFlagCompletionFunc("provider", completeProviders())
	_ = cmd.RegisterFlagCompletionFunc("tags", completeTags(opts))
	return cmd
}
