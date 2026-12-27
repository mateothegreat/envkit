// File uninstall.go implements the `envkit packages uninstall` subcommand and
// its interactive Bubble Tea multi-select confirmation picker.
//
// Purpose: provides safe package uninstallation that guards against accidental
// bulk removal and optionally deletes uninstalled entries from packages.yaml.
//
// Value: defaults bare invocations to an interactive two-stage picker (select
// then confirm) and rejects untargeted `--remove` so users cannot wipe their
// manifest by mistake.
//
// Impact: registered on `envkit packages` by [NewCmd]; uninstalls host tools
// via [envkit.Manager.Uninstall] and, when `--remove` is enabled without
// `--dry-run`, deletes entries from opts.File via [envkit.RemovePackage].

package packages

import (
	"errors"
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/mateothegreat/envkit/envkit"
	"github.com/mateothegreat/envkit/envkit/packages"
	"github.com/spf13/cobra"
)

// newUninstallCmd builds the `packages uninstall [package...]` subcommand
// (alias `un`).
//
// Safety gates:
//   - Combining `--all` (`-a`) with positional package names returns an error.
//   - Calling `packages uninstall` with no positional arguments and no local
//     flags (checked via [hasLocalFlags]) opens [runUninstallPicker]; aborting
//     prints "cancelled" and returns nil.
//   - Non-interactive invocations require positional names, `--provider`/`--tags`
//     filters, or `--all`. Passing `--remove` without at least one target
//     (names, `--provider`, or `--tags`) fails immediately — including
//     `--all --remove` — so the entire manifest cannot be wiped accidentally.
//
// When `--remove` is active and opts.DryRun is false, each deduplicated package
// label is deleted from opts.File via [envkit.RemovePackage] only after
// [runPackagesAction] succeeds; a failed uninstall leaves opts.File untouched.
//
// Arguments:
//   - opts: shared root CLI options providing File, DryRun, and Workers; must be
//     non-nil.
//
// Returns a configured [*cobra.Command] whose RunE returns flag-validation,
// manifest-load, picker, uninstall, or YAML-removal errors.
//
// Examples:
//
//	cmd := newUninstallCmd(opts)
//	cmd.SetArgs([]string{"ripgrep", "--remove"})
//	err := cmd.Execute()
//
//	cmd = newUninstallCmd(opts)
//	cmd.SetArgs([]string{"--provider", "uvx"})
//	err = cmd.Execute()
func newUninstallCmd(opts *Options) *cobra.Command {
	var all bool
	var remove bool
	var verbose bool
	var provs []string
	var tags []string
	cmd := &cobra.Command{
		Use:               "uninstall [package...]",
		Aliases:           []string{"un"},
		Short:             "Uninstall packages (interactive picker when no args/flags; --all for all)",
		ValidArgsFunction: completePackageNames(opts),
		RunE: func(cmd *cobra.Command, args []string) error {
			if all && len(args) > 0 {
				return fmt.Errorf("--all cannot be combined with package names")
			}

			var pkgs []packages.Package
			var err error
			if len(args) == 0 && !hasLocalFlags(cmd) {
				allPkgs, loadErr := loadPackages(opts, nil)
				if loadErr != nil {
					return loadErr
				}
				chosen, wantRemove, pickErr := runUninstallPicker(cmd, allPkgs)
				if errors.Is(pickErr, ErrWizardCancelled) {
					fmt.Fprintln(cmd.OutOrStdout(), "cancelled")
					return nil
				}
				if pickErr != nil {
					return pickErr
				}
				pkgs = chosen
				remove = wantRemove
			} else {
				if remove && len(args) == 0 && len(provs) == 0 && len(tags) == 0 {
					return fmt.Errorf("--remove requires at least one target package")
				}
				if !all && len(args) == 0 && len(provs) == 0 && len(tags) == 0 {
					return fmt.Errorf(
						"specify package names, --provider/--tags filters, or --all to uninstall everything",
					)
				}
				pkgs, err = loadPackages(opts, args)
				if err != nil {
					return err
				}
				pkgs = envkit.FilterByProviders(pkgs, provs)
				pkgs = envkit.FilterByTags(pkgs, tags)
				if len(pkgs) == 0 {
					fmt.Fprintln(cmd.OutOrStdout(), "no matching packages to uninstall")
					return nil
				}
			}

			stream := len(pkgs) == 1 && len(args) > 0
			if err := runPackagesAction(
				cmd,
				opts,
				pkgs,
				actionOpts{actionName: "uninstall", stream: stream, verbose: verbose},
				(*packages.Manager).Uninstall,
			); err != nil {
				return err
			}
			if !remove || opts.DryRun {
				return nil
			}
			seen := make(map[string]bool, len(pkgs))
			for _, p := range pkgs {
				label := p.Label()
				if seen[label] {
					continue
				}
				seen[label] = true
				if err := envkit.RemovePackage(opts.File, label); err != nil {
					return err
				}
				fmt.Fprintf(cmd.OutOrStdout(), "removed %s from %s\n", label, opts.File)
			}
			return nil
		},
	}
	cmd.Flags().BoolVarP(&all, "all", "a", false, "uninstall all packages in the packages file")
	cmd.Flags().
		BoolVar(&remove, "remove", false, "remove uninstalled package(s) from the packages file")
	cmd.Flags().
		BoolVarP(&verbose, "verbose", "v", false, "print timestamped progress lines for each package")
	cmd.Flags().
		StringSliceVar(&provs, "provider", nil, "filter packages by provider(s) (e.g. --provider brew,uvx)")
	cmd.Flags().StringSliceVar(&tags, "tags", nil, "filter packages by tag(s) (e.g. --tags k8s,cli)")
	_ = cmd.RegisterFlagCompletionFunc("provider", completeProviders())
	_ = cmd.RegisterFlagCompletionFunc("tags", completeTags(opts))
	return cmd
}

// uninstallPickerModel is the two-stage Bubble Tea TUI model backing
// [runUninstallPicker]: stage 0 filters and multi-selects packages (toggling
// `--remove` with `r`), and stage 1 confirms the chosen set before quitting.
// Zero value is not usable; construct via [newUninstallPickerModel].
type uninstallPickerModel struct {
	all        []packages.Package
	filtered   []int
	cursor     int
	selected   map[int]bool
	filter     textinput.Model
	filtering  bool
	stage      int // 0=select, 1=confirm
	removeYAML bool
	confirmOK  bool
	errMsg     string
	done       bool
	cancelled  bool
}

// newUninstallPickerModel initializes an [uninstallPickerModel] over pkgs with
// default confirmation enabled (confirmOK: true) and all entries visible.
func newUninstallPickerModel(pkgs []packages.Package) uninstallPickerModel {
	fi := textinput.New()
	fi.Placeholder = "filter packages..."
	fi.Width = 40
	m := uninstallPickerModel{
		all:       pkgs,
		selected:  make(map[int]bool),
		filter:    fi,
		confirmOK: true,
	}
	m.rebuildFilter()
	return m
}

func (m *uninstallPickerModel) rebuildFilter() {
	q := strings.TrimSpace(m.filter.Value())
	m.filtered = m.filtered[:0]
	for i, p := range m.all {
		if q == "" || p.MatchesQuery(q) {
			m.filtered = append(m.filtered, i)
		}
	}
	if m.cursor >= len(m.filtered) {
		m.cursor = max(0, len(m.filtered)-1)
	}
}

func (m uninstallPickerModel) Init() tea.Cmd { return nil }

func (m uninstallPickerModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	km, ok := msg.(tea.KeyMsg)
	if !ok {
		if m.filtering {
			var cmd tea.Cmd
			m.filter, cmd = m.filter.Update(msg)
			return m, cmd
		}
		return m, nil
	}
	if km.String() == "ctrl+c" {
		m.cancelled = true
		return m, tea.Quit
	}

	if m.stage == 1 {
		switch km.String() {
		case "left", "right", "h", "l", "tab":
			m.confirmOK = !m.confirmOK
		case "r", "R":
			m.removeYAML = !m.removeYAML
		case "y", "Y":
			m.confirmOK = true
		case "n", "N":
			m.confirmOK = false
		case "esc":
			m.stage = 0
		case "enter":
			if !m.confirmOK {
				m.cancelled = true
			} else {
				m.done = true
			}
			return m, tea.Quit
		}
		return m, nil
	}

	if m.filtering {
		switch km.String() {
		case "esc", "enter":
			m.filtering = false
			m.filter.Blur()
			return m, nil
		}
		var cmd tea.Cmd
		m.filter, cmd = m.filter.Update(km)
		m.rebuildFilter()
		return m, cmd
	}

	m.errMsg = ""
	switch km.String() {
	case "q", "esc":
		m.cancelled = true
		return m, tea.Quit
	case "/":
		m.filtering = true
		return m, m.filter.Focus()
	case "up", "k":
		if m.cursor > 0 {
			m.cursor--
		}
	case "down", "j":
		if m.cursor < len(m.filtered)-1 {
			m.cursor++
		}
	case " ":
		if m.cursor >= 0 && m.cursor < len(m.filtered) {
			idx := m.filtered[m.cursor]
			m.selected[idx] = !m.selected[idx]
			if !m.selected[idx] {
				delete(m.selected, idx)
			}
		}
	case "r", "R":
		m.removeYAML = !m.removeYAML
	case "enter":
		if len(m.selected) == 0 {
			m.errMsg = "Select at least one package with Space."
			return m, nil
		}
		m.stage = 1
		m.confirmOK = true
	}
	return m, nil
}

func (m uninstallPickerModel) chosenPackages() []packages.Package {
	var out []packages.Package
	for i, p := range m.all {
		if m.selected[i] {
			out = append(out, p)
		}
	}
	return out
}

func (m uninstallPickerModel) View() string {
	var b strings.Builder
	b.WriteString(wizTitleStyle.Render("envkit packages uninstall"))
	b.WriteString("\n")
	if m.stage == 1 {
		chosen := m.chosenPackages()
		names := make([]string, len(chosen))
		for i, p := range chosen {
			names[i] = p.Label()
		}
		b.WriteString(wizSubtitleStyle.Render("Confirm uninstall:"))
		b.WriteString("\n\n")
		removeStr := "No (keep in packages.yaml)"
		if m.removeYAML {
			removeStr = "Yes (--remove from packages.yaml)"
		}
		summary := fmt.Sprintf("Uninstall %d package(s): %s\nRemove from manifest: %s",
			len(chosen), strings.Join(names, ", "), removeStr)
		b.WriteString(wizBoxStyle.Render(summary) + "\n\n")
		okBtn, cancelBtn := "  Uninstall  ", "  Cancel  "
		if m.confirmOK {
			okBtn = wizErrStyle.Render("[ Uninstall ]")
		} else {
			cancelBtn = wizSelectedStyle.Render("[ Cancel ]")
		}
		b.WriteString(fmt.Sprintf("%s   %s\n\n", okBtn, cancelBtn))
		b.WriteString(
			wizHelpStyle.Render(
				"←/→ or y/n: toggle • r: toggle --remove • Enter: submit • Esc: back • Ctrl+C: cancel\n",
			),
		)
		return b.String()
	}

	b.WriteString(
		wizSubtitleStyle.Render(
			fmt.Sprintf("Select package(s) to uninstall (%d selected):", len(m.selected)),
		),
	)
	b.WriteString("\n")
	if m.filtering || m.filter.Value() != "" {
		b.WriteString("Filter: " + m.filter.View() + "\n")
	}
	b.WriteString("\n")

	const maxVisible = 14
	start := 0
	if m.cursor >= maxVisible {
		start = m.cursor - maxVisible + 1
	}
	end := min(len(m.filtered), start+maxVisible)
	for pos := start; pos < end; pos++ {
		idx := m.filtered[pos]
		p := m.all[idx]
		cursor := "  "
		check := "[ ]"
		if m.selected[idx] {
			check = wizErrStyle.Render("[x]")
		}
		label := fmt.Sprintf("%-22s %-9s", p.Label(), p.Provider)
		if pos == m.cursor {
			cursor = wizSelectedStyle.Render("> ")
			label = wizSelectedStyle.Render(label)
		}
		b.WriteString(
			fmt.Sprintf("%s%s %s %s\n", cursor, check, label, wizHelpStyle.Render(p.Description)),
		)
	}
	if len(m.filtered) == 0 {
		b.WriteString(wizHelpStyle.Render("  (no matching packages)\n"))
	}
	if m.errMsg != "" {
		b.WriteString("\n" + wizErrStyle.Render("✗ "+m.errMsg) + "\n")
	}
	rmBadge := "off"
	if m.removeYAML {
		rmBadge = "ON"
	}
	b.WriteString(
		"\n" + wizHelpStyle.Render(
			fmt.Sprintf(
				"↑/↓: move • Space: toggle • /: filter • r: --remove (%s) • Enter: continue • q: cancel\n",
				rmBadge,
			),
		),
	)
	return b.String()
}

// runUninstallPicker launches the interactive Bubble Tea multi-select and
// confirmation flow on cmd's stdin and stdout streams.
//
// Arguments:
//   - cmd: Cobra command supplying InOrStdin and OutOrStdout; must be non-nil.
//   - pkgs: candidate packages displayed for selection.
//
// Returns the chosen packages in their original pkgs order, whether the user
// enabled manifest removal (`--remove`), and an error — specifically
// [ErrWizardCancelled] if the user cancelled or quit without confirming, or
// any error returned by [tea.Program.Run].
//
// Example:
//
//	chosen, wantRemove, err := runUninstallPicker(cmd, allPkgs)
//	if errors.Is(err, ErrWizardCancelled) {
//		return nil
//	}
func runUninstallPicker(cmd *cobra.Command, pkgs []packages.Package) ([]packages.Package, bool, error) {
	model := newUninstallPickerModel(pkgs)
	prog := tea.NewProgram(model, tea.WithInput(cmd.InOrStdin()), tea.WithOutput(cmd.OutOrStdout()))
	finalModel, err := prog.Run()
	if err != nil {
		return nil, false, err
	}
	fm, ok := finalModel.(uninstallPickerModel)
	if !ok || fm.cancelled || !fm.done {
		return nil, false, ErrWizardCancelled
	}
	return fm.chosenPackages(), fm.removeYAML, nil
}
