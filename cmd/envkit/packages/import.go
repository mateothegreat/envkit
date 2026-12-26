package packages

import (
	"context"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/mateothegreat/envkit/envkit"
	"github.com/spf13/cobra"
)

// newImportCmd builds the `packages import --provider brew|uvx|asdf`
// subcommand, which discovers tools installed locally via that provider that
// are not yet declared in opts.File and lets the user add them interactively
// (or non-interactively with `--all`).
func newImportCmd(opts *Options) *cobra.Command {
	var provider string
	var all bool
	cmd := &cobra.Command{
		Use:   "import",
		Short: "Discover locally installed tools missing from packages.yaml and import them",
		RunE: func(cmd *cobra.Command, args []string) error {
			if provider == "" {
				return fmt.Errorf(`required flag(s) "provider" not set (supported: brew, uvx, asdf)`)
			}
			cfg, err := envkit.Load(opts.File)
			if err != nil {
				return err
			}
			candidates, err := discoverImportCandidates(cmd.Context(), envkit.ExecRunner{}, provider, cfg.Plugins)
			if err != nil {
				return err
			}
			if len(candidates) == 0 {
				fmt.Fprintf(cmd.OutOrStdout(), "no new %s packages found to import\n", provider)
				return nil
			}

			selected := candidates
			if !all {
				var pickErr error
				selected, pickErr = runImportPicker(cmd, provider, candidates)
				if errors.Is(pickErr, ErrWizardCancelled) {
					fmt.Fprintln(cmd.OutOrStdout(), "cancelled")
					return nil
				}
				if pickErr != nil {
					return pickErr
				}
			}

			for _, p := range selected {
				if opts.DryRun {
					fmt.Fprintf(cmd.OutOrStdout(), "[dry-run] would import %s (%s)\n", p.Label(), p.Provider)
					continue
				}
				if err := envkit.AddPackage(opts.File, p); err != nil {
					return err
				}
				fmt.Fprintf(cmd.OutOrStdout(), "imported %s (%s) into %s\n", p.Label(), p.Provider, opts.File)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&provider, "provider", "", "provider to scan: brew, uvx, asdf (required)")
	cmd.Flags().BoolVarP(&all, "all", "a", false, "import all discovered packages without interactive prompt")
	_ = cmd.RegisterFlagCompletionFunc("provider", func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
		return []string{
			"brew\tHomebrew formulae (brew leaves) and casks",
			"uvx\tuv tool list entries",
			"asdf\tasdf plugin list entries",
		}, cobra.ShellCompDirectiveNoFileComp
	})
	return cmd
}

func discoverImportCandidates(ctx context.Context, runner envkit.Runner, provider string, existing []envkit.Package) ([]envkit.Package, error) {
	have := make(map[string]bool, len(existing)*2)
	for _, p := range existing {
		have[strings.ToLower(p.Label())] = true
		if p.Executable != "" {
			have[strings.ToLower(p.Executable)] = true
		}
		if base := path.Base(p.PkgName()); base != "" && base != "." {
			have[strings.ToLower(base)] = true
		}
	}

	var found []envkit.Package
	seen := make(map[string]bool)
	addCand := func(p envkit.Package) {
		key := strings.ToLower(p.Label())
		if key == "" || have[key] || seen[key] {
			return
		}
		seen[key] = true
		found = append(found, p)
	}

	switch provider {
	case "brew":
		if leavesOut, err := runner.Run(ctx, "brew", "leaves"); err == nil {
			for _, line := range strings.Split(leavesOut, "\n") {
				raw := strings.TrimSpace(line)
				if raw == "" {
					continue
				}
				name := path.Base(raw)
				pkg := envkit.Package{
					Name:       name,
					Executable: name,
					Provider:   "brew",
					Version:    "latest",
				}
				if parts := strings.Split(raw, "/"); len(parts) == 3 {
					pkg.Tap = parts[0] + "/" + parts[1]
					pkg.Package = raw
				}
				addCand(pkg)
			}
		} else {
			return nil, fmt.Errorf("brew leaves: %w", err)
		}
		if caskOut, err := runner.Run(ctx, "brew", "list", "--cask", "-1"); err == nil {
			for _, line := range strings.Split(caskOut, "\n") {
				name := strings.TrimSpace(line)
				if name == "" {
					continue
				}
				addCand(envkit.Package{
					Name:       name,
					Executable: name,
					Provider:   "brew",
					Version:    "latest",
					Cask:       true,
				})
			}
		}

	case "uvx":
		out, err := runner.Run(ctx, "uv", "tool", "list")
		if err != nil {
			return nil, fmt.Errorf("uv tool list: %w", err)
		}
		for _, line := range strings.Split(out, "\n") {
			if line == "" || strings.HasPrefix(line, "-") || strings.HasPrefix(line, " ") {
				continue
			}
			fields := strings.Fields(line)
			if len(fields) == 0 {
				continue
			}
			name := fields[0]
			addCand(envkit.Package{
				Name:       name,
				Executable: name,
				Provider:   "uvx",
				Package:    name,
				Version:    "latest",
			})
		}

	case "asdf":
		out, err := runner.Run(ctx, "asdf", "plugin", "list")
		if err != nil {
			return nil, fmt.Errorf("asdf plugin list: %w", err)
		}
		for _, line := range strings.Split(out, "\n") {
			name := strings.TrimSpace(line)
			if name == "" {
				continue
			}
			addCand(envkit.Package{
				Name:       name,
				Executable: name,
				Provider:   "asdf",
				Version:    "latest",
			})
		}

	default:
		return nil, fmt.Errorf("import not supported for provider %q (supported: brew, uvx, asdf)", provider)
	}

	slices.SortFunc(found, func(a, b envkit.Package) int {
		return strings.Compare(strings.ToLower(a.Label()), strings.ToLower(b.Label()))
	})
	return found, nil
}

type importPickerModel struct {
	provider  string
	all       []envkit.Package
	filtered  []int
	cursor    int
	selected  map[int]bool
	filter    textinput.Model
	filtering bool
	errMsg    string
	done      bool
	cancelled bool
}

func newImportPickerModel(provider string, pkgs []envkit.Package) importPickerModel {
	fi := textinput.New()
	fi.Placeholder = "filter discovered tools..."
	fi.Width = 40
	m := importPickerModel{
		provider: provider,
		all:      pkgs,
		selected: make(map[int]bool),
		filter:   fi,
	}
	m.rebuild()
	return m
}

func (m *importPickerModel) rebuild() {
	q := strings.ToLower(strings.TrimSpace(m.filter.Value()))
	m.filtered = m.filtered[:0]
	for i, p := range m.all {
		if q == "" || strings.Contains(strings.ToLower(p.Label()), q) || (p.Cask && q == "cask") {
			m.filtered = append(m.filtered, i)
		}
	}
	if m.cursor >= len(m.filtered) {
		m.cursor = max(0, len(m.filtered)-1)
	}
}

func (m importPickerModel) Init() tea.Cmd { return nil }

func (m importPickerModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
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
	if m.filtering {
		switch km.String() {
		case "esc", "enter":
			m.filtering = false
			m.filter.Blur()
			return m, nil
		}
		var cmd tea.Cmd
		m.filter, cmd = m.filter.Update(km)
		m.rebuild()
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
	case "a":
		if len(m.selected) == len(m.filtered) {
			m.selected = make(map[int]bool)
		} else {
			for _, idx := range m.filtered {
				m.selected[idx] = true
			}
		}
	case "enter":
		if len(m.selected) == 0 {
			m.errMsg = "Select at least one package with Space (or press a to select all)."
			return m, nil
		}
		m.done = true
		return m, tea.Quit
	}
	return m, nil
}

func (m importPickerModel) chosen() []envkit.Package {
	var out []envkit.Package
	for i, p := range m.all {
		if m.selected[i] {
			out = append(out, p)
		}
	}
	return out
}

func (m importPickerModel) View() string {
	var b strings.Builder
	b.WriteString(wizHeaderStyle.Render("envkit packages import"))
	b.WriteString("  " + wizBadgeStyle.Render("provider: "+m.provider) + "\n\n")
	b.WriteString(wizSubtitleStyle.Render(fmt.Sprintf("Discovered %d uninstalled-in-manifest %s package(s) (%d selected):", len(m.all), m.provider, len(m.selected))) + "\n")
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
			check = wizSelectedStyle.Render("[x]")
		}
		extra := ""
		if p.Cask {
			extra = " [cask]"
		}
		if p.Tap != "" {
			extra += " (" + p.Tap + ")"
		}
		label := p.Label() + extra
		if pos == m.cursor {
			cursor = wizSelectedStyle.Render("> ")
			label = wizSelectedStyle.Render(label)
		}
		b.WriteString(fmt.Sprintf("%s%s %s\n", cursor, check, label))
	}
	if m.errMsg != "" {
		b.WriteString("\n" + wizErrStyle.Render("✗ "+m.errMsg) + "\n")
	}
	b.WriteString("\n" + wizHelpStyle.Render("↑/↓: move • Space: toggle • a: toggle all • /: filter • Enter: import • q: cancel\n"))
	return b.String()
}

func runImportPicker(cmd *cobra.Command, provider string, pkgs []envkit.Package) ([]envkit.Package, error) {
	model := newImportPickerModel(provider, pkgs)
	prog := tea.NewProgram(model, tea.WithInput(cmd.InOrStdin()), tea.WithOutput(cmd.OutOrStdout()))
	finalModel, err := prog.Run()
	if err != nil {
		return nil, err
	}
	fm, ok := finalModel.(importPickerModel)
	if !ok || fm.cancelled || !fm.done {
		return nil, ErrWizardCancelled
	}
	return fm.chosen(), nil
}
