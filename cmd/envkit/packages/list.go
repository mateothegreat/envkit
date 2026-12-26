package packages

import (
	"encoding/json"
	"fmt"
	"io"
	"text/tabwriter"
	"time"

	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"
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
		Use:       "list [package...]",
		Aliases:   []string{"l"},
		Short:     "List packages from the file",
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
// gatheringModel is the Bubble Tea model for showing progress while gathering versions.
type gatheringModel struct {
	spin     spinner.Model
	finished bool
	progCh   <-chan envkit.ProgressEvent
	started  time.Time
}

type gatheringProgressMsg struct{ ev envkit.ProgressEvent }
type gatheringDoneMsg struct{}

func (m gatheringModel) Init() tea.Cmd {
	return tea.Batch(m.spin.Tick, readProgressCmd(m.progCh))
}

func (m gatheringModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case gatheringProgressMsg:
		return m, readProgressCmd(m.progCh)
	case gatheringDoneMsg:
		m.finished = true
		return m, tea.Quit
	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spin, cmd = m.spin.Update(msg)
		return m, cmd
	}
	return m, nil
}

func (m gatheringModel) View() string {
	if m.finished {
		return ""
	}
	elapsed := time.Since(m.started).Round(100 * time.Millisecond)
	return fmt.Sprintf("  %s Gathering versions... %s\n", m.spin.View(), elapsed)
}

func readProgressCmd(progCh <-chan envkit.ProgressEvent) tea.Cmd {
	return func() tea.Msg {
		ev, ok := <-progCh
		if !ok {
			return gatheringDoneMsg{}
		}
		return gatheringProgressMsg{ev}
	}
}

// gatherVersionsWithUI runs Status and InstalledVersions with a Bubble Tea spinner
// on stderr showing progress, returning results and versions or an error.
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
	progCh := make(chan envkit.ProgressEvent, 10)

	oldOnStatusProgress := mgr.OnStatusProgress
	mgr.OnStatusProgress = func(ev envkit.ProgressEvent) {
		select {
		case progCh <- ev:
		default:
		}
		if oldOnStatusProgress != nil {
			oldOnStatusProgress(ev)
		}
	}
	defer func() { mgr.OnStatusProgress = oldOnStatusProgress }()

	sp := spinner.New()
	sp.Spinner = spinner.Dot
	model := gatheringModel{spin: sp, progCh: progCh, started: time.Now()}
	prog := tea.NewProgram(model, tea.WithOutput(cmd.ErrOrStderr()))

	go func() {
		results := mgr.Status(cmd.Context(), pkgs)
		installedPkgs := make([]envkit.Package, 0, len(results))
		for _, r := range results {
			if r.Installed {
				installedPkgs = append(installedPkgs, r.Package)
			}
		}
		versions := mgr.InstalledVersions(cmd.Context(), installedPkgs)
		close(progCh)
		done <- result{results, versions, cmd.Context().Err()}
	}()

	_, _ = prog.Run()
	res := <-done
	return res.results, res.versions, res.err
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
