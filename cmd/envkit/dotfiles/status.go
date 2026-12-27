// File status.go implements the `envkit dotfiles status` subcommand.
package dotfiles

import (
	"fmt"
	"io"

	"github.com/charmbracelet/lipgloss"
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

// renderStatus prints one row per dotfile as a lipgloss table with colored
// status cells. Verbose adds the source and provider columns.
func renderStatus(w io.Writer, cmd *cobra.Command, dotfiles []*dfpkg.Dotfile, mgr *dfpkg.Manager, verbose bool) error {
	out := newPrinter(w)

	headers := []string{"NAME", "STATUS", "TARGET"}
	if verbose {
		headers = []string{"NAME", "STATUS", "TARGET", "SOURCE", "PROVIDER"}
	}

	statuses := make([]dfpkg.Status, len(dotfiles))
	rows := make([][]string, len(dotfiles))
	for i, d := range dotfiles {
		statuses[i] = mgr.Check(cmd.Context(), d).Status
		row := []string{d.Name, string(statuses[i]), d.Target}
		if verbose {
			row = append(row, d.SourceOrTarget(), d.ProviderOrDefault())
		}
		rows[i] = row
	}

	out.table(headers, rows, func(row, col int) lipgloss.Style {
		switch col {
		case 0:
			return styleName
		case 1:
			return statusStyle(statuses[row])
		case len(headers) - 1:
			if verbose {
				return styleProvide
			}
		}
		return lipgloss.NewStyle()
	})
	return nil
}
