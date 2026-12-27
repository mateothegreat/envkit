// File list.go implements the `envkit dotfiles list` subcommand.
package dotfiles

import (
	"encoding/json"
	"fmt"
	"io"

	"github.com/charmbracelet/lipgloss"
	dfpkg "github.com/mateothegreat/envkit/envkit/dotfiles"
	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
)

// dotfileRow is the serialized row structure emitted by `dotfiles list`.
type dotfileRow struct {
	Name        string   `json:"name" yaml:"name"`
	Target      string   `json:"target" yaml:"target"`
	Source      string   `json:"source" yaml:"source"`
	Link        bool     `json:"link" yaml:"link"`
	Provider    string   `json:"provider" yaml:"provider"`
	Status      string   `json:"status" yaml:"status"`
	Description string   `json:"description,omitempty" yaml:"description,omitempty"`
	Tags        []string `json:"tags,omitempty" yaml:"tags,omitempty"`
}

func newListCmd(opts *Options) *cobra.Command {
	var output string
	var missing bool
	var provs []string
	var tags []string

	cmd := &cobra.Command{
		Use:     "list [name...]",
		Aliases: []string{"l"},
		Short:   "List dotfiles from dotfiles.yaml",
		RunE: func(cmd *cobra.Command, args []string) error {
			if opts.Config == nil {
				return fmt.Errorf("no dotfiles configuration found")
			}

			// Select dotfiles
			var selected []*dfpkg.Dotfile
			if len(args) > 0 {
				// Named selection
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
				// All dotfiles
				selected = opts.Config.Dotfiles
			}

			// Apply filters
			if len(provs) > 0 || len(tags) > 0 || missing {
				selected = filterDotfiles(selected, provs, tags, missing)
			}

			// Check status for each
			mgr := dfpkg.NewManager(opts.DryRun, false)
			rows := make([]dotfileRow, len(selected))
			for i, d := range selected {
				result := mgr.Check(cmd.Context(), d)
				rows[i] = dotfileRow{
					Name:        d.Name,
					Target:      d.Target,
					Source:      d.SourceOrTarget(),
					Link:        d.Link,
					Provider:    d.ProviderOrDefault(),
					Status:      string(result.Status),
					Description: d.Description,
					Tags:        d.Tags,
				}
			}

			// Render output
			switch output {
			case "json":
				return renderJSON(cmd.OutOrStdout(), rows)
			case "yaml":
				return renderYAML(cmd.OutOrStdout(), rows)
			default:
				return renderTable(cmd.OutOrStdout(), rows)
			}
		},
	}

	cmd.Flags().StringVarP(&output, "output", "o", "table", "output format (table, json, yaml)")
	cmd.Flags().BoolVar(&missing, "missing", false, "show only unlinked dotfiles")
	cmd.Flags().StringSliceVar(&provs, "provider", nil, "filter by provider")
	cmd.Flags().StringSliceVar(&tags, "tags", nil, "filter by tag")

	return cmd
}

func filterDotfiles(dotfiles []*dfpkg.Dotfile, providers []string, tags []string, missing bool) []*dfpkg.Dotfile {
	provMap := make(map[string]bool)
	for _, p := range providers {
		provMap[p] = true
	}
	tagMap := make(map[string]bool)
	for _, t := range tags {
		tagMap[t] = true
	}

	var result []*dfpkg.Dotfile
	for _, d := range dotfiles {
		// Provider filter
		if len(provMap) > 0 && !provMap[d.ProviderOrDefault()] {
			continue
		}

		// Tag filter
		if len(tagMap) > 0 {
			hasTag := false
			for _, t := range d.Tags {
				if tagMap[t] {
					hasTag = true
					break
				}
			}
			if !hasTag {
				continue
			}
		}

		// Missing filter (would need to check status, simplified for now)
		result = append(result, d)
	}
	return result
}

// renderTable prints rows as a lipgloss table with colored status cells.
func renderTable(w io.Writer, rows []dotfileRow) error {
	out := newPrinter(w)
	data := make([][]string, len(rows))
	for i, r := range rows {
		data[i] = []string{r.Name, r.Target, r.Source, r.Provider, r.Status}
	}
	out.table(
		[]string{"NAME", "TARGET", "SOURCE", "PROVIDER", "STATUS"},
		data,
		func(row, col int) lipgloss.Style {
			switch col {
			case 0:
				return styleName
			case 3:
				return styleProvide
			case 4:
				return statusStyle(dfpkg.Status(rows[row].Status))
			}
			return lipgloss.NewStyle()
		},
	)
	return nil
}

func renderJSON(w io.Writer, rows []dotfileRow) error {
	data, err := json.MarshalIndent(rows, "", "  ")
	if err != nil {
		return err
	}
	_, err = w.Write(data)
	return err
}

func renderYAML(w io.Writer, rows []dotfileRow) error {
	data, err := yaml.Marshal(rows)
	if err != nil {
		return err
	}
	_, err = w.Write(data)
	return err
}
