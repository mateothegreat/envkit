// File list.go implements the `envkit packages list` subcommand, including
// concurrent status and Tier 1 version gathering, optional Bubble Tea spinner
// progress on TTY stderr, and table/JSON/YAML rendering.
//
// Purpose: gives users and scripts an inspectable view of declared packages,
// their detected installed versions, and current installation state.
//
// Value: combines concurrent provider status checks, fast Tier 1 version
// resolution, filtering (--provider, --tags, --missing), and TTY-aware table
// formatting so callers do not stitch together status and version queries.
//
// Impact: registered on `envkit packages` by [NewCmd]; changes to [listRow]
// JSON/YAML field names or table column layout affect downstream scripts and
// CLI tests.

package packages

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/mateothegreat/envkit/envkit"
	"github.com/mateothegreat/envkit/envkit/packages"
	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
)

// listRow is the serialized row structure emitted by `packages list` across
// table, JSON, and YAML output formats.
//
// Zero value is valid for encoding, though callers normally populate it in
// [renderList]. Fields tagged with omitempty are omitted from JSON and YAML
// output when empty.
type listRow struct {
	// Name is the package's canonical [packages.Package.Label].
	Name string `json:"name" yaml:"name"`
	// Version is the detected installed version when non-empty, falling back
	// to the manifest's configured Version field (which may be empty if unset).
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

// newListCmd builds the `packages list [package...]` subcommand (alias `l`).
//
// It loads and validates selected packages (or all packages when no positional
// arguments are given), applies `--provider` and `--tags` filters, checks
// installation status via [envkit.Manager.Status] and Tier 1 versions via
// [envkit.Manager.InstalledVersions], and renders table, JSON, or YAML output
// via [renderList]. On color-capable TTYs with at least one package, gathering
// runs through [gatherVersionsWithUI] with a spinner on stderr.
//
// Arguments:
//   - opts: shared root CLI options providing File and Workers; must be non-nil.
//
// Returns a configured [*cobra.Command] whose RunE returns loading, validation,
// selection, context cancellation, output-format, or write errors.
//
// Example:
//
//	cmd := newListCmd(opts)
//	cmd.SetArgs([]string{"--missing", "--provider", "brew", "-o", "json"})
//	err := cmd.Execute()
func newListCmd(opts *Options) *cobra.Command {
	var output string
	var provs []string
	var tags []string
	var missing bool
	cmd := &cobra.Command{
		Use:               "list [package...]",
		Aliases:           []string{"l"},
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
			installedPkgs := make([]packages.Package, 0, len(results))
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

// gatheringModel is the Bubble Tea spinner model rendered on stderr while
// [gatherVersionsWithUI] runs status and version lookups. View returns "" once
// finished so the spinner clears cleanly before the list output is printed.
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

// gatherVersionsWithUI runs [envkit.Manager.Status] followed by
// [envkit.Manager.InstalledVersions] for installed packages while displaying a
// Bubble Tea spinner on cmd's stderr.
//
// Purpose: keeps interactive terminal users informed during multi-provider
// status and version queries without polluting stdout output.
//
// Impact: temporarily wraps and restores mgr.OnStatusProgress (via defer) and
// spawns a background goroutine that closes the internal progress channel upon
// completion. Drops progress events non-blockingly if the channel buffer (10)
// fills. Ignores any error returned by [tea.Program.Run].
//
// Arguments:
//   - cmd: Cobra command supplying context and stderr output stream.
//   - pkgs: packages whose status and installed versions are gathered.
//   - mgr: manager whose Status, InstalledVersions, and OnStatusProgress are used;
//     must not be mutated concurrently by another caller during this call.
//
// Returns the ordered status results, map of package label to detected version,
// and cmd.Context().Err() after gathering finishes.
//
// Constraints: not safe for concurrent calls sharing the same mgr instance.
//
// Example:
//
//	results, versions, err := gatherVersionsWithUI(cmd, pkgs, mgr)
func gatherVersionsWithUI(
	cmd *cobra.Command,
	pkgs []packages.Package,
	mgr *packages.Manager,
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
		installedPkgs := make([]packages.Package, 0, len(results))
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

// renderList converts status and version results into [listRow] entries and
// writes them to w in the requested output format.
//
// Arguments:
//   - w: destination writer for rendered output.
//   - results: ordered status results from [envkit.Manager.Status].
//   - versions: map from [packages.Package.Label] to detected installed version;
//     may be nil or partial, in which case Package.Version is displayed.
//   - mgr: manager passed to [writeTable] for color detection.
//   - missing: when true, omits rows whose status is Installed.
//   - output: format selector — "table", "json", or "yaml".
//
// Returns an error for unsupported output values or encoding/write failures.
//
// Example:
//
//	err := renderList(cmd.OutOrStdout(), results, versions, mgr, false, "table")
func renderList(
	w io.Writer,
	results []envkit.StatusResult,
	versions map[string]string,
	mgr *packages.Manager,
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

// writeTable renders rows as an aligned column table to w.
//
// When mgr.Color is false (piped or redirected output), [text/tabwriter.Writer]
// writes plain aligned columns that stay easy to parse. When mgr.Color is
// true, [writeStyledTable] draws a bordered table colored by provider and
// truncates the DESCRIPTION column (index 4) to fit the terminal width. TAGS
// (index 5) is shown comma-separated after DESCRIPTION. The
// install URL is omitted from table output; it remains in JSON and YAML output.
//
// Arguments:
//   - w: destination output writer.
//   - rows: package rows to render; an empty slice still prints the header row.
//   - mgr: manager consulted for mgr.Color; must be non-nil.
//
// Returns any flush or write error from the underlying writer or
// [writeStyledTable].
//
// Example:
//
//	err := writeTable(cmd.OutOrStdout(), rows, mgr)
func writeTable(w io.Writer, rows []listRow, mgr *packages.Manager) error {
	// Without color, use tabwriter for alignment.
	if !mgr.Color {
		tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "NAME\tVERSION\tPROVIDER\tEXECUTABLE\tDESCRIPTION\tTAGS\tSTATUS")
		for _, r := range rows {
			fmt.Fprintf(
				tw,
				"%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
				r.Name,
				r.Version,
				r.Provider,
				r.Executable,
				r.Description,
				strings.Join(r.Tags, ","),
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
			[]string{
				r.Name,
				r.Version,
				r.Provider,
				r.Executable,
				r.Description,
				strings.Join(r.Tags, ","),
				r.Status,
			},
		)
		provs = append(provs, r.Provider)
	}
	// The description column (index 4) absorbs truncation on narrow terminals.
	return writeStyledTable(
		w,
		[]string{"NAME", "VERSION", "PROVIDER", "EXECUTABLE", "DESCRIPTION", "TAGS", "STATUS"},
		cells,
		provs,
		4,
	)
}
