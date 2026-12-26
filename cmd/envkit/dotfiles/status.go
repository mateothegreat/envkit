// File status.go implements the `envkit dotfiles status` subcommand.
package dotfiles

import (
	"fmt"
	"io"
	"text/tabwriter"

	dfpkg "github.com/mateothegreat/envkit/envkit/dotfiles"
	"github.com/spf13/cobra"
)

func newStatusCmd(opts *Options) *cobra.Command {
	var verbose bool

	cmd := &cobra.Command{
		Use:   "status [name...]",
		Short: "Check dotfile link status",
		RunE: func(cmd *cobra.Command, args []string) error {
			if opts.Config == nil {
				return fmt.Errorf("no dotfiles configuration found")
			}

			// Select dotfiles
			var selected []*dfpkg.Dotfile
			if len(args) > 0 {
				nameMap := make(map[string]bool)
				for _, name := range args {
					nameMap[name] = true
				}
				for _, d := range opts.Config.Dotfiles {
					if nameMap[d.Name] {
						selected = append(selected, d)
					}
				}
			} else {
				selected = opts.Config.Dotfiles
			}

			mgr := dfpkg.NewManager(opts.DryRun, false)
			return renderStatus(cmd.OutOrStdout(), cmd, selected, mgr, verbose)
		},
	}

	cmd.Flags().BoolVarP(&verbose, "verbose", "v", false, "show detailed status info")
	return cmd
}

func renderStatus(w io.Writer, cmd *cobra.Command, dotfiles []*dfpkg.Dotfile, mgr *dfpkg.Manager, verbose bool) error {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)

	if verbose {
		fmt.Fprintln(tw, "NAME\tSTATUS\tTARGET\tSOURCE\tPROVIDER")
	} else {
		fmt.Fprintln(tw, "NAME\tSTATUS\tTARGET")
	}

	for _, d := range dotfiles {
		result := mgr.Check(cmd.Context(), d)
		target := d.Target
		if verbose {
			source := d.Source
			provider := d.ProviderOrDefault()
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", d.Name, result.Status, target, source, provider)
		} else {
			fmt.Fprintf(tw, "%s\t%s\t%s\n", d.Name, result.Status, target)
		}
	}

	return tw.Flush()
}
