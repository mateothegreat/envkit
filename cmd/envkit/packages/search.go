package packages

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"github.com/mateothegreat/envkit/envkit"
	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
)

// searchRow holds every field declared for a package in packages.yaml along
// with live PATH lookup and version detection results emitted by
// `packages search`.
type searchRow struct {
	Name             string   `json:"name" yaml:"name"`
	Executable       string   `json:"executable" yaml:"executable"`
	Provider         string   `json:"provider" yaml:"provider"`
	URL              string   `json:"url" yaml:"url"`
	Version          string   `json:"version" yaml:"version"`
	Package          string   `json:"package" yaml:"package"`
	Tap              string   `json:"tap" yaml:"tap"`
	Cask             bool     `json:"cask" yaml:"cask"`
	Target           string   `json:"target" yaml:"target"`
	Interpreter      string   `json:"interpreter" yaml:"interpreter"`
	Save             bool     `json:"save" yaml:"save"`
	Sudo             bool     `json:"sudo" yaml:"sudo"`
	Docs             string   `json:"docs" yaml:"docs"`
	Description      string   `json:"description" yaml:"description"`
	Tags             []string `json:"tags" yaml:"tags"`
	Dependencies     []string `json:"dependencies" yaml:"dependencies"`
	Commands         []string `json:"commands" yaml:"commands"`
	InPath           bool     `json:"in_path" yaml:"in_path"`
	Path             string   `json:"path" yaml:"path"`
	InstalledVersion string   `json:"installed_version" yaml:"installed_version"`
}

// newSearchCmd builds the `packages search [query...]` subcommand, which
// filters packages across all packages.yaml fields (including tags) and/or
// `--tags`, inspects whether each executable is present on PATH and probes its
// installed version via [envkit.Manager.Inspect], and renders a compact table
// by default or the full extended field view with `--verbose`.
//
// Parameters:
//   - opts: shared root CLI options providing File and Workers.
func newSearchCmd(opts *Options) *cobra.Command {
	var output string
	var provs []string
	var tags []string
	var missing bool
	var verbose bool
	cmd := &cobra.Command{
		Use:               "search [query...]",
		Short:             "Search packages and show PATH status and installed version",
		ValidArgsFunction: completePackageNames(opts),
		RunE: func(cmd *cobra.Command, args []string) error {
			pkgs, err := loadPackages(opts, nil)
			if err != nil {
				return err
			}
			pkgs = envkit.FilterByProviders(pkgs, provs)
			matched := envkit.SearchPackages(pkgs, args, tags)

			mgr := newManager(cmd, opts)
			mgr.Color = useColor(cmd.OutOrStdout())
			results := mgr.Inspect(cmd.Context(), matched)

			rows := make([]searchRow, 0, len(results))
			for _, r := range results {
				if missing && r.InPath {
					continue
				}
				p := r.Package
				depNames := make([]string, 0, len(p.Dependencies))
				for _, d := range p.Dependencies {
					depNames = append(depNames, d.Name)
				}
				rowTags := p.Tags
				if rowTags == nil {
					rowTags = []string{}
				}
				rowCmds := p.Commands
				if rowCmds == nil {
					rowCmds = []string{}
				}
				rows = append(rows, searchRow{
					Name:             p.Label(),
					Executable:       p.Executable,
					Provider:         p.Provider,
					URL:              p.URL,
					Version:          p.Version,
					Package:          p.Package,
					Tap:              p.Tap,
					Cask:             p.Cask,
					Target:           p.Target,
					Interpreter:      p.Interpreter,
					Save:             p.Save,
					Sudo:             p.Sudo,
					Docs:             p.Docs,
					Description:      p.Description,
					Tags:             rowTags,
					Dependencies:     depNames,
					Commands:         rowCmds,
					InPath:           r.InPath,
					Path:             r.Path,
					InstalledVersion: r.InstalledVersion,
				})
			}

			out := cmd.OutOrStdout()
			switch output {
			case "table":
				if verbose {
					return writeSearchVerbose(out, rows, mgr.Color)
				}
				return writeSearchTable(out, rows, mgr.Color)
			case "json":
				enc := json.NewEncoder(out)
				enc.SetIndent("", "  ")
				return enc.Encode(rows)
			case "yaml":
				data, err := yaml.Marshal(rows)
				if err != nil {
					return err
				}
				_, err = out.Write(data)
				return err
			default:
				return fmt.Errorf("unknown output %q (want table, json, or yaml)", output)
			}
		},
	}
	cmd.Flags().StringVarP(&output, "output", "o", "table", "output format: table, json, yaml")
	cmd.Flags().StringSliceVar(&provs, "provider", nil, "filter packages by provider(s) (e.g. --provider brew,uvx)")
	cmd.Flags().StringSliceVar(&tags, "tags", nil, "filter packages by tag(s) (e.g. --tags a,b,c)")
	cmd.Flags().BoolVar(&missing, "missing", false, "show only packages not found on PATH")
	cmd.Flags().BoolVarP(&verbose, "verbose", "v", false, "show all packages.yaml fields in extended detail view")
	_ = cmd.RegisterFlagCompletionFunc("provider", completeProviders())
	_ = cmd.RegisterFlagCompletionFunc("tags", completeTags(opts))
	return cmd
}

// writeSearchTable renders matching packages as an aligned column table
// matching `packages list` formatting.
func writeSearchTable(w io.Writer, rows []searchRow, color bool) error {
	if len(rows) == 0 {
		_, err := fmt.Fprintln(w, "no matching packages found")
		return err
	}
	if !color {
		tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "NAME\tPROVIDER\tEXECUTABLE\tIN_PATH\tINSTALLED_VERSION\tPATH\tTAGS\tDOCS")
		for _, r := range rows {
			fmt.Fprintf(
				tw,
				"%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
				r.Name,
				dashIfEmpty(r.Provider),
				dashIfEmpty(r.Executable),
				yesNo(r.InPath),
				dashIfEmpty(r.InstalledVersion),
				dashIfEmpty(r.Path),
				joinOrDash(r.Tags),
				dashIfEmpty(r.Docs),
			)
		}
		return tw.Flush()
	}

	fmt.Fprintf(
		w,
		"NAME                  PROVIDER  EXECUTABLE     IN_PATH  INSTALLED_VERSION             PATH                            TAGS                  DOCS\n",
	)
	for _, r := range rows {
		line := fmt.Sprintf(
			"%-21s %-9s %-14s %-8s %-29s %-31s %-21s %s",
			truncateCell(r.Name, 21),
			truncateCell(dashIfEmpty(r.Provider), 9),
			truncateCell(dashIfEmpty(r.Executable), 14),
			yesNo(r.InPath),
			truncateCell(dashIfEmpty(r.InstalledVersion), 29),
			truncateCell(dashIfEmpty(r.Path), 31),
			truncateCell(joinOrDash(r.Tags), 21),
			dashIfEmpty(r.Docs),
		)
		fmt.Fprintf(w, "%s\n", colorizeText(r.Provider, line))
	}
	return nil
}

// writeSearchVerbose renders each matching package as a multi-line detail block
// displaying every packages.yaml field plus PATH lookup and version info.
func writeSearchVerbose(w io.Writer, rows []searchRow, color bool) error {
	if len(rows) == 0 {
		_, err := fmt.Fprintln(w, "no matching packages found")
		return err
	}
	for i, r := range rows {
		if i > 0 {
			fmt.Fprintln(w)
		}
		header := r.Name
		if color {
			header = colorizeText(r.Provider, header)
		}
		fmt.Fprintf(w, "%-18s %s\n", "name:", header)
		fmt.Fprintf(w, "%-18s %s\n", "executable:", dashIfEmpty(r.Executable))
		fmt.Fprintf(w, "%-18s %s\n", "provider:", dashIfEmpty(r.Provider))
		fmt.Fprintf(w, "%-18s %s\n", "version:", dashIfEmpty(r.Version))
		fmt.Fprintf(w, "%-18s %s\n", "url:", dashIfEmpty(r.URL))
		fmt.Fprintf(w, "%-18s %s\n", "package:", dashIfEmpty(r.Package))
		fmt.Fprintf(w, "%-18s %s\n", "tap:", dashIfEmpty(r.Tap))
		fmt.Fprintf(w, "%-18s %t\n", "cask:", r.Cask)
		fmt.Fprintf(w, "%-18s %s\n", "target:", dashIfEmpty(r.Target))
		fmt.Fprintf(w, "%-18s %s\n", "interpreter:", dashIfEmpty(r.Interpreter))
		fmt.Fprintf(w, "%-18s %t\n", "save:", r.Save)
		fmt.Fprintf(w, "%-18s %t\n", "sudo:", r.Sudo)
		fmt.Fprintf(w, "%-18s %s\n", "docs:", dashIfEmpty(r.Docs))
		fmt.Fprintf(w, "%-18s %s\n", "description:", dashIfEmpty(r.Description))
		fmt.Fprintf(w, "%-18s %s\n", "tags:", joinOrDash(r.Tags))
		fmt.Fprintf(w, "%-18s %s\n", "dependencies:", joinOrDash(r.Dependencies))
		if len(r.Commands) == 0 {
			fmt.Fprintf(w, "%-18s -\n", "commands:")
		} else {
			fmt.Fprintf(w, "%-18s %s\n", "commands:", r.Commands[0])
			for _, c := range r.Commands[1:] {
				fmt.Fprintf(w, "%-18s %s\n", "", c)
			}
		}

		inPathText := yesNo(r.InPath)
		if color {
			if r.InPath {
				inPathText = "\x1b[32m" + inPathText + "\x1b[0m"
			} else {
				inPathText = "\x1b[31m" + inPathText + "\x1b[0m"
			}
		}
		fmt.Fprintf(w, "%-18s %s\n", "in_path:", inPathText)
		fmt.Fprintf(w, "%-18s %s\n", "path:", dashIfEmpty(r.Path))
		fmt.Fprintf(w, "%-18s %s\n", "installed_version:", dashIfEmpty(r.InstalledVersion))
	}
	return nil
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

func dashIfEmpty(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func joinOrDash(items []string) string {
	if len(items) == 0 {
		return "-"
	}
	return strings.Join(items, ", ")
}

func truncateCell(s string, max int) string {
	if len(s) <= max || max <= 3 {
		return s
	}
	return s[:max-3] + "..."
}
