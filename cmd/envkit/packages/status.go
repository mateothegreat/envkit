package packages

import (
	"fmt"
	"unicode/utf8"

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
		Use:       "status [package...]",
		Aliases:   []string{"st"},
		Short:     "Show whether packages are installed",
		ValidArgsFunction: completePackageNames(opts),
		RunE: func(cmd *cobra.Command, args []string) error {
			pkgs, err := loadPackages(opts, args)
			if err != nil {
				return err
			}
			pkgs = envkit.FilterByProviders(pkgs, provs)
			pkgs = envkit.FilterByTags(pkgs, tags)
			var rows []envkit.StatusResult
			nameW, provW := 0, 0
			for _, r := range newManager(cmd, opts).Status(cmd.Context(), pkgs) {
				if missing && r.Installed {
					continue
				}
				rows = append(rows, r)
				nameW = max(nameW, utf8.RuneCountInString(r.Package.Label()))
				provW = max(provW, utf8.RuneCountInString(r.Package.Provider))
			}
			out := cmd.OutOrStdout()
			if useColor(out) {
				cells := make([][]string, 0, len(rows))
				provNames := make([]string, 0, len(rows))
				for _, r := range rows {
					cells = append(cells, []string{r.Package.Label(), r.Package.Provider, statusText(r)})
					provNames = append(provNames, r.Package.Provider)
				}
				return writeStyledTable(out, []string{"NAME", "PROVIDER", "STATUS"}, cells, provNames, -1)
			}
			// Plain output: columns sized to the longest name and provider shown.
			for _, r := range rows {
				fmt.Fprintf(cmd.OutOrStdout(), "%-*s  %-*s  %s\n",
					nameW, r.Package.Label(), provW, r.Package.Provider, statusText(r))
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
