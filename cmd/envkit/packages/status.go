// File status.go implements the `envkit packages status` subcommand, which
// reports a compact three-column installation summary (NAME, PROVIDER, STATUS)
// without running version probes.
//
// Purpose: provides a fast check of which declared packages are installed or
// missing.
//
// Value: skips version resolution overhead compared to `packages list` while
// still supporting provider, tag, and missing-only filters and TTY-aware output.
//
// Impact: registered on `envkit packages` by [NewCmd]; plain-text formatting is
// consumed by scripts and tested by CLI integration tests.

package packages

import (
	"fmt"
	"unicode/utf8"

	"github.com/mateothegreat/envkit/envkit"
	"github.com/spf13/cobra"
)

// newStatusCmd builds the `packages status [package...]` subcommand (alias `st`).
//
// It loads selected packages (or all packages when no positional arguments are
// passed), filters by `--provider` and `--tags`, queries installation state
// concurrently via [envkit.Manager.Status], optionally filters to uninstalled
// entries with `--missing`, and prints a three-column table (NAME, PROVIDER,
// STATUS). On color-capable TTYs it delegates to [writeStyledTable] with
// flexCol=-1; otherwise it prints rune-width-aligned plain lines.
//
// Arguments:
//   - opts: shared root CLI options providing File and Workers; must be non-nil.
//
// Returns a configured [*cobra.Command] whose RunE returns manifest load,
// validation, selection, or styled-table write errors.
//
// Example:
//
//	cmd := newStatusCmd(opts)
//	cmd.SetArgs([]string{"--missing", "--provider", "brew"})
//	err := cmd.Execute()
func newStatusCmd(opts *Options) *cobra.Command {
	var provs []string
	var tags []string
	var missing bool
	var drift bool
	cmd := &cobra.Command{
		Use:               "status [package...]",
		Aliases:           []string{"st"},
		Short:             "Show whether packages are installed",
		ValidArgsFunction: completePackageNames(opts),
		RunE: func(cmd *cobra.Command, args []string) error {
			if drift {
				return runDrift(cmd, opts)
			}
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
	cmd.Flags().
		StringSliceVar(&provs, "provider", nil, "filter packages by provider(s) (e.g. --provider brew,uvx)")
	cmd.Flags().StringSliceVar(&tags, "tags", nil, "filter packages by tag(s) (e.g. --tags k8s,cli)")
	cmd.Flags().BoolVar(&missing, "missing", false, "show only packages that are not installed")
	cmd.Flags().BoolVar(&drift, "drift", false, "report manifest entries not installed and installed tools missing from the manifest")
	_ = cmd.RegisterFlagCompletionFunc("provider", completeProviders())
	_ = cmd.RegisterFlagCompletionFunc("tags", completeTags(opts))
	return cmd
}
