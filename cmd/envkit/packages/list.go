package packages

import (
	"encoding/json"
	"fmt"
	"io"
	"sync"
	"text/tabwriter"
	"time"

	"github.com/mateothegreat/envkit/envkit"
	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
)

// listRow is the serialized row structure emitted by `packages list` across
// table, JSON, and YAML output formats.
type listRow struct {
	// Name is the package's canonical [envkit.Package.Label].
	Name string `json:"name" yaml:"name"`
	// Version is the detected installed version when available, falling back to
	// the configured version pin or "latest".
	Version string `json:"version" yaml:"version"`
	// InstalledVersion is the detected currently installed version (omitted
	// when unavailable).
	InstalledVersion string `json:"installed_version,omitempty" yaml:"installed_version,omitempty"`
	// Provider is the package manager name (such as "brew" or "asdf").
	Provider string `json:"provider" yaml:"provider"`
	// Executable is the binary name declared in packages.yaml.
	Executable string `json:"executable" yaml:"executable"`
	// URL is the install source URL/module path, if configured.
	URL string `json:"url" yaml:"url"`
	// Description is the optional human-readable package summary (included in
	// JSON/YAML when non-empty).
	Description string `json:"description,omitempty" yaml:"description,omitempty"`
	// Tags holds optional user-defined labels configured for the package.
	Tags []string `json:"tags,omitempty" yaml:"tags,omitempty"`
	// Dependencies lists names of packages that must be installed first.
	Dependencies []string `json:"dependencies,omitempty" yaml:"dependencies,omitempty"`
	// Commands lists post-install shell commands configured for the package.
	Commands []string `json:"commands,omitempty" yaml:"commands,omitempty"`
	// Status is the human-readable installation state produced by [statusText].
	Status string `json:"status" yaml:"status"`
}

// newListCmd builds the `packages list [package...]` subcommand, which checks
// installation status concurrently via [envkit.Manager.Status] and renders the
// results as a formatted table (default), JSON, or YAML (`--output` / `-o`).
//
// Parameters:
//   - opts: shared root CLI options providing File and Workers.
//

func newListCmd(opts *Options) *cobra.Command {
	var output string
	var provs []string
	var tags []string
	var missing bool
	cmd := &cobra.Command{
		Use:               "list [package...]",
		Short:             "List packages from the file",
		ValidArgsFunction: completePackageNames(opts),
		RunE: func(cmd *cobra.Command, args []string) error {
			pkgs, err := loadPackages(opts, args)
			if err != nil {
				return err
			}
			pkgs = envkit.FilterByProviders(pkgs, provs)
			pkgs = envkit.FilterByTags(pkgs, tags)

			mgr := newManager(cmd, opts)
			mgr.Color = useColor(cmd.OutOrStdout())

			// Show gathering spinner if TTY and color enabled
			if mgr.Color && len(pkgs) > 0 {
				results, versions, err := gatherVersionsWithUI(cmd, pkgs, mgr)
				if err != nil {
					return err
				}
				return renderList(cmd.OutOrStdout(), results, versions, mgr, missing, output)
			}

			// Plain mode: no UI
			results := mgr.Status(cmd.Context(), pkgs)
			installedPkgs := make([]envkit.Package, 0, len(results))
			for _, r := range results {
				if r.Installed {
					installedPkgs = append(installedPkgs, r.Package)
				}
			}
			versions := mgr.InstalledVersions(cmd.Context(), installedPkgs)
			return renderList(cmd.OutOrStdout(), results, versions, mgr, missing, output)
		},
	}
	cmd.Flags().StringVarP(&output, "output", "o", "table", "output format: table, json, yaml")
	cmd.Flags().
		StringSliceVar(&provs, "provider", nil, "filter packages by provider(s) (e.g. --provider brew,uvx)")
	cmd.Flags().StringSliceVar(&tags, "tags", nil, "filter packages by tag(s) (e.g. --tags a,b,c)")
	cmd.Flags().BoolVar(&missing, "missing", false, "show only packages that are not installed")
	_ = cmd.RegisterFlagCompletionFunc("provider", completeProviders())
	_ = cmd.RegisterFlagCompletionFunc("tags", completeTags(opts))
	return cmd
}

// writeTable renders rows as an aligned column table to w.
//
// When mgr.Color is false (piped or redirected output), [text/tabwriter.Writer]
// writes plain aligned columns that stay easy to parse. When mgr.Color is
// true, [writeStyledTable] draws a bordered table colored by provider and
// truncates the DESCRIPTION column to fit the terminal width. The install URL
// is not shown in the table; it remains available in JSON and YAML output.
//
// Parameters:
//   - w: destination output writer.
//   - rows: package rows to render.
//   - mgr: manager consulted for mgr.Color.
//
// gatherVersionsWithUI runs Status and InstalledVersions with an animated
// spinner on stderr showing progress, returning results and versions or an error
// (including context cancellation). No Bubble Tea, so no TTY deadlock issues.
func gatherVersionsWithUI(
	cmd *cobra.Command,
	pkgs []envkit.Package,
	mgr *envkit.Manager,
) ([]envkit.StatusResult, map[string]string, error) {
	type result struct {
		results  []envkit.StatusResult
		versions map[string]string
		err      error
	}
	done := make(chan result, 1)

	var doneCnt int
	var totalCnt int
	var mu sync.Mutex
	oldOnStatusProgress := mgr.OnStatusProgress
	mgr.OnStatusProgress = func(ev envkit.ProgressEvent) {
		if ev.Phase == "done" {
			mu.Lock()
			doneCnt++
			mu.Unlock()
		}
		if oldOnStatusProgress != nil {
			oldOnStatusProgress(ev)
		}
	}
	defer func() { mgr.OnStatusProgress = oldOnStatusProgress }()

	go func() {
		mu.Lock()
		totalCnt = len(pkgs)
		mu.Unlock()
		results := mgr.Status(cmd.Context(), pkgs)
		mu.Lock()
		doneCnt = 0
		installedPkgs := make([]envkit.Package, 0, len(results))
		mu.Unlock()
		for _, r := range results {
			if r.Installed {
				installedPkgs = append(installedPkgs, r.Package)
			}
		}
		mu.Lock()
		totalCnt = len(installedPkgs)
		mu.Unlock()
		versions := mgr.InstalledVersions(cmd.Context(), installedPkgs)
		done <- result{results, versions, cmd.Context().Err()}
	}()

	// Show spinner on stderr while waiting (no Tea, avoid deadlock).
	chars := "⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏"
	tick := time.NewTicker(80 * time.Millisecond)
	defer tick.Stop()
	idx := 0
	for {
		select {
		case res := <-done:
			fmt.Fprintf(cmd.ErrOrStderr(), "\r                                     \r") // Clear line
			return res.results, res.versions, res.err
		case <-tick.C:
			mu.Lock()
			c := doneCnt
			t := totalCnt
			mu.Unlock()
			fmt.Fprintf(
				cmd.ErrOrStderr(),
				"\r  %c Gathering versions... %d/%d",
				chars[idx%len(chars)],
				c,
				t,
			)
			idx++
		}
	}
}

// renderList builds and renders the list output given status results and versions.
func renderList(
	w io.Writer,
	results []envkit.StatusResult,
	versions map[string]string,
	mgr *envkit.Manager,
	missing bool,
	output string,
) error {
	rows := make([]listRow, 0, len(results))
	for _, r := range results {
		if missing && r.Installed {
			continue
		}
		var depNames []string
		for _, d := range r.Package.Dependencies {
			depNames = append(depNames, d.Name)
		}
		installedVer := versions[r.Package.Label()]
		displayVer := r.Package.Version
		if installedVer != "" {
			displayVer = installedVer
		}
		rows = append(rows, listRow{
			Name:             r.Package.Label(),
			Version:          displayVer,
			InstalledVersion: installedVer,
			Provider:         r.Package.Provider,
			Executable:       r.Package.Executable,
			URL:              r.Package.URL,
			Description:      r.Package.Description,
			Tags:             r.Package.Tags,
			Dependencies:     depNames,
			Commands:         r.Package.Commands,
			Status:           statusText(r),
		})
	}
	switch output {
	case "table":
		return writeTable(w, rows, mgr)
	case "json":
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		return enc.Encode(rows)
	case "yaml":
		data, err := yaml.Marshal(rows)
		if err != nil {
			return err
		}
		_, err = w.Write(data)
		return err
	default:
		return fmt.Errorf("unknown output %q (want table, json, or yaml)", output)
	}
}

func writeTable(w io.Writer, rows []listRow, mgr *envkit.Manager) error {
	// Without color, use tabwriter for alignment.
	if !mgr.Color {
		tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "NAME\tVERSION\tPROVIDER\tEXECUTABLE\tDESCRIPTION\tSTATUS")
		for _, r := range rows {
			fmt.Fprintf(
				tw,
				"%s\t%s\t%s\t%s\t%s\t%s\n",
				r.Name,
				r.Version,
				r.Provider,
				r.Executable,
				r.Description,
				r.Status,
			)
		}
		return tw.Flush()
	}

	// With color, render a bordered table sized to the longest cell per column.
	cells := make([][]string, 0, len(rows))
	provs := make([]string, 0, len(rows))
	for _, r := range rows {
		cells = append(
			cells,
			[]string{r.Name, r.Version, r.Provider, r.Executable, r.Description, r.Status},
		)
		provs = append(provs, r.Provider)
	}
	// The description column (index 4) absorbs truncation on narrow terminals.
	return writeStyledTable(
		w,
		[]string{"NAME", "VERSION", "PROVIDER", "EXECUTABLE", "DESCRIPTION", "STATUS"},
		cells,
		provs,
		4,
	)
}

// colorizeText wraps text in the ANSI SGR foreground color assigned to
// provider by [providerColor].
//
// Parameters:
//   - provider: provider name used to select the color.
//   - text: line content to wrap in ANSI color escapes.
func colorizeText(provider, text string) string {
	code := providerColor(provider)
	return fmt.Sprintf("\x1b[%sm%s\x1b[0m", code, text)
}

// providerColor maps a provider name to an ANSI SGR foreground color code so
// rows from each package manager stand out visually in `packages list`.
//
// Parameters:
//   - provider: provider name from [envkit.Package.Provider].
func providerColor(provider string) string {
	switch provider {
	case "asdf":
		return "92" // bright green
	case "brew":
		return "33" // yellow
	case "go":
		return "34" // blue
	case "npm":
		return "96" // bright cyan
	case "pnpm":
		return "93" // bright yellow
	case "curl":
		return "94" // bright blue
	case "github":
		return "95" // bright magenta
	case "git":
		return "38;5;43" // teal (256-color); red is reserved for errors
	case "helm":
		return "36" // cyan
	case "macports":
		return "38;5;141" // lavender (256-color); red is reserved for errors
	case "uvx":
		return "35" // magenta
	case "pip":
		return "32" // green
	}
	return "37" // white
}
