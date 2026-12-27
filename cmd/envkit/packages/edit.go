package packages

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/mateothegreat/envkit/envkit"
	"github.com/mateothegreat/envkit/envkit/packages"
	"github.com/mateothegreat/envkit/envkit/providers"
	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
)

// newEditCmd builds the `packages edit [name]` (alias `e`) subcommand.
//
// Purpose: lets users modify any field of an existing package in opts.File
// interactively without hand-editing YAML.
//
// Value: supports both direct targeting (`edit <name>`) with tab completion
// and an interactive filterable picker (`edit`) when no name is supplied.
//
// Impact: loads opts.File, runs interactive Bubbletea TUI sessions via
// [runEditPicker] and [editPackageInteractive], and writes validated updates
// back to opts.File unless cancelled or opts.DryRun is true.
//
// Arguments:
//   - opts: non-nil shared root CLI options providing File and DryRun.
//
// Returns the configured `edit` *cobra.Command.
//
// Examples:
//
//	parent.AddCommand(newEditCmd(opts))
func newEditCmd(opts *Options) *cobra.Command {
	return &cobra.Command{
		Use:               "edit [name]",
		Aliases:           []string{"e"},
		Short:             "Interactively edit an existing package in the packages file",
		Args:              cobra.MaximumNArgs(1),
		ValidArgsFunction: completePackageNames(opts),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := envkit.Load(opts.File)
			if err != nil {
				return err
			}
			var target packages.Package
			if len(args) == 1 {
				selected, err := cfg.Select(args)
				if err != nil {
					return err
				}
				target = selected[0]
			} else {
				if len(cfg.Packages) == 0 {
					return fmt.Errorf("no packages found in %s", opts.File)
				}
				picked, err := runEditPicker(cmd, cfg.Packages)
				if errors.Is(err, ErrWizardCancelled) {
					fmt.Fprintln(cmd.OutOrStdout(), "cancelled")
					return nil
				}
				if err != nil {
					return err
				}
				target = picked
			}
			_, err = editPackageInteractive(cmd, opts, cfg, target)
			if errors.Is(err, ErrWizardCancelled) {
				fmt.Fprintln(cmd.OutOrStdout(), "cancelled")
				return nil
			}
			return err
		},
	}
}

// editPackageInteractive runs the Bubbletea field editor for target, validates
// the updated manifest against [providers.All], and persists changes to
// opts.File unless opts.DryRun is true.
//
// Purpose: provides the reusable interactive package editor invoked by both
// `packages edit` and the `e` keybinding in `packages browse`.
//
// Value: guarantees full-manifest validation (including dependency integrity
// after a rename) before modifying disk and normalizes default Executable and
// `uvx` Package fields.
//
// Impact: runs a raw-mode Bubbletea program on cmd's stdio streams and writes
// opts.File on save. When the package label changes (`origLabel != updated.Label()`),
// calls [envkit.RemovePackage] followed by [envkit.UpsertPackage]; this rename
// is two separate file writes (non-atomic if UpsertPackage fails).
//
// Arguments:
//   - cmd: non-nil Cobra command providing stdio streams.
//   - opts: non-nil shared root CLI options (File, DryRun).
//   - cfg: loaded manifest containing target and sibling packages for validation.
//   - target: existing package entry to edit.
//
// Returns the updated [packages.Package], [ErrWizardCancelled] if the user
// cancelled, or a Bubbletea, validation, or file-write error.
//
// Examples:
//
//	updated, err := editPackageInteractive(cmd, opts, cfg, target)
func editPackageInteractive(
	cmd *cobra.Command,
	opts *Options,
	cfg *envkit.Config,
	target packages.Package,
) (packages.Package, error) {
	origLabel := target.Label()
	em := newEditModel(cfg, target)
	prog := tea.NewProgram(em, tea.WithInput(cmd.InOrStdin()), tea.WithOutput(cmd.OutOrStdout()))
	finalModel, err := prog.Run()
	if err != nil {
		return packages.Package{}, err
	}
	fm, ok := finalModel.(editModel)
	if !ok || fm.cancelled || !fm.done {
		return packages.Package{}, ErrWizardCancelled
	}
	updated := fm.wiz.res.Package
	if updated.Executable == "" {
		updated.Executable = updated.Name
	}
	if updated.Provider == "uvx" && updated.Package == "" {
		updated.Package = updated.Name
	}

	// Validate candidate config before modifying disk.
	candidatePackages := slices.Clone(cfg.Packages)
	replaced := false
	for i := range candidatePackages {
		if candidatePackages[i].Label() == origLabel {
			candidatePackages[i] = updated
			replaced = true
			break
		}
	}
	if !replaced {
		candidatePackages = append(candidatePackages, updated)
	}
	candidate := &envkit.Config{InstallPath: cfg.InstallPath, Packages: candidatePackages}
	if err := candidate.Validate(providers.All()); err != nil {
		return packages.Package{}, err
	}

	if opts.DryRun {
		fmt.Fprintf(cmd.OutOrStdout(), "[dry-run] would update %s in %s\n", updated.Label(), opts.File)
		return updated, nil
	}
	if origLabel != updated.Label() {
		if err := envkit.RemovePackage(opts.File, origLabel); err != nil {
			return packages.Package{}, err
		}
	}
	if err := envkit.UpsertPackage(opts.File, updated); err != nil {
		return packages.Package{}, err
	}
	fmt.Fprintf(
		cmd.OutOrStdout(),
		"updated %s (%s, %s) in %s\n",
		updated.Label(),
		updated.Provider,
		updated.VersionOrLatest(),
		opts.File,
	)
	return updated, nil
}

// editStage identifies the active screen in [editModel].
type editStage int

const (
	editStageMenu editStage = iota
	editStageField
	editStageProvider
)

// editMenuItem represents one selectable row in [editModel]'s menu. Special
// rows set action to "save" or "provider" with an empty stepKey; field rows
// leave action empty and reference a wizard step via stepKey.
type editMenuItem struct {
	label   string
	stepKey string
	action  string
}

// editModel is the Bubbletea [tea.Model] for interactively editing a single
// [packages.Package] with live YAML preview, provider switching, and async
// metadata autofill.
//
// Purpose: reuses [wizardModel]'s per-field validation and step widgets so
// `packages edit` stays in sync with `packages add` without duplicating forms.
//
// Value: lets users jump directly to any field, preview the resulting YAML
// live, switch providers while clearing incompatible fields, and save or cancel
// at any point.
//
// Impact: zero value is not usable; always construct via [newEditModel] so the
// embedded [wizardModel], provider cursor, and menuItems are initialized.
type editModel struct {
	stage      editStage
	origLabel  string
	wiz        wizardModel
	menuItems  []editMenuItem
	menuCursor int
	provCursor int
	metaNote   string
	done       bool
	cancelled  bool
}

// newEditModel initializes an [editModel] for p within cfg, defaulting empty
// p.Name to p.Label(), enabling pasteGuard, and building the provider menu.
func newEditModel(cfg *envkit.Config, p packages.Package) editModel {
	if p.Name == "" {
		p.Name = p.Label()
	}
	initRes := wizardResult{
		IsNewPackage: true,
		Package:      p,
		Force:        true,
		UseTap:       p.Tap != "",
	}
	wm := newWizardModel(wizardModeAdd, cfg, initRes)
	wm.pasteGuard = true
	wm.steps = wm.buildNewPackageSteps(p.Provider)

	provCursor := 0
	for i, opt := range wizardProviders {
		if opt.name == p.Provider {
			provCursor = i
			break
		}
	}

	em := editModel{
		stage:      editStageMenu,
		origLabel:  p.Label(),
		wiz:        wm,
		provCursor: provCursor,
	}
	em.rebuildMenu()
	return em
}

// rebuildMenu refreshes menuItems from [wizardModel.buildNewPackageSteps] for
// the current provider, omitting "install", keeping "tap" reachable for brew,
// and clamping menuCursor within bounds.
func (m *editModel) rebuildMenu() {
	m.wiz.steps = m.wiz.buildNewPackageSteps(m.wiz.res.Package.Provider)
	items := []editMenuItem{
		{label: "Save changes", action: "save"},
		{label: fmt.Sprintf("Provider (%s)", m.wiz.res.Package.Provider), action: "provider"},
	}
	for _, s := range m.wiz.steps {
		if s.key == "install" {
			continue
		}
		if s.showIf != nil && !s.showIf(&m.wiz.res) {
			// Still allow adding tap for brew via needs_tap or adding sudo when commands exist.
			if s.key != "tap" {
				continue
			}
		}
		items = append(items, editMenuItem{
			label:   s.title,
			stepKey: s.key,
		})
	}
	m.menuItems = items
	if m.menuCursor >= len(m.menuItems) {
		m.menuCursor = max(0, len(m.menuItems)-1)
	}
}

func (m editModel) Init() tea.Cmd {
	return tea.Batch(textinput.Blink, m.fetchMissingMetadataCmd())
}

// fetchMissingMetadataCmd returns an async [tea.Cmd] that fetches description
// and docs via [metadataFetcher] when either is empty and [metadataLookupKey]
// yields an identifier, or nil when nothing needs fetching.
func (m editModel) fetchMissingMetadataCmd() tea.Cmd {
	p := m.wiz.res.Package
	if p.Description != "" && p.Docs != "" {
		return nil
	}
	prov := p.Provider
	key, tap := metadataLookupKey(p)
	if key == "" {
		return nil
	}
	return func() tea.Msg {
		meta, err := metadataFetcher(context.Background(), prov, key, tap)
		if err != nil {
			return nil
		}
		return metadataFetchedMsg{provider: prov, key: key, meta: meta}
	}
}

// applyMetadata populates empty Description and Docs fields from msg when
// msg.provider matches the current provider, sets metaNote, and updates the
// active text input if that field is currently open and blank.
func (m *editModel) applyMetadata(msg metadataFetchedMsg) {
	p := &m.wiz.res.Package
	if msg.provider != p.Provider {
		return
	}
	var filled []string
	if p.Description == "" && msg.meta.Description != "" {
		p.Description = msg.meta.Description
		filled = append(filled, "description")
	}
	if p.Docs == "" && msg.meta.Docs != "" {
		p.Docs = msg.meta.Docs
		filled = append(filled, "docs")
	}
	if len(filled) == 0 {
		return
	}
	m.metaNote = fmt.Sprintf(
		"auto-filled %s from %s (save to keep)",
		strings.Join(filled, " and "),
		msg.meta.Source,
	)
	// Show the fetched value when that field is open and still empty.
	if m.stage == editStageField && m.wiz.input.Value() == "" {
		switch m.wiz.currentStep().key {
		case "docs":
			m.wiz.input.SetValue(p.Docs)
			m.wiz.input.CursorEnd()
		case "description":
			m.wiz.input.SetValue(p.Description)
			m.wiz.input.CursorEnd()
		}
	}
}

// Update handles async [metadataFetchedMsg] responses and keyboard navigation
// across menu, provider-picker, and single-field wizard editing stages.
// Switching providers clears incompatible Tap/Cask, Interpreter, or Save fields.
func (m editModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if meta, isMeta := msg.(metadataFetchedMsg); isMeta {
		m.applyMetadata(meta)
		return m, nil
	}
	km, ok := msg.(tea.KeyMsg)
	if !ok {
		if m.stage == editStageField && m.wiz.currentStep().kind != stepConfirm &&
			m.wiz.currentStep().kind != stepChoice {
			var cmd tea.Cmd
			m.wiz.input, cmd = m.wiz.input.Update(msg)
			return m, cmd
		}
		return m, nil
	}
	if km.String() == "ctrl+c" {
		m.cancelled = true
		return m, tea.Quit
	}

	switch m.stage {
	case editStageMenu:
		switch km.String() {
		case "up", "k":
			if m.menuCursor > 0 {
				m.menuCursor--
			}
		case "down", "j":
			if m.menuCursor < len(m.menuItems)-1 {
				m.menuCursor++
			}
		case "q", "esc":
			m.cancelled = true
			return m, tea.Quit
		case "s":
			m.done = true
			return m, tea.Quit
		case "enter":
			item := m.menuItems[m.menuCursor]
			switch item.action {
			case "save":
				m.done = true
				return m, tea.Quit
			case "provider":
				m.stage = editStageProvider
				return m, nil
			default:
				for i, s := range m.wiz.steps {
					if s.key == item.stepKey {
						if s.key == "tap" {
							m.wiz.res.UseTap = true
						}
						m.wiz.stage = stageForm
						m.wiz.stepIdx = i
						m.wiz.errMsg = ""
						m.wiz.loadCurrentStep()
						m.stage = editStageField
						return m, m.wiz.input.Focus()
					}
				}
			}
		}
		return m, nil

	case editStageProvider:
		switch km.String() {
		case "up", "k":
			if m.provCursor > 0 {
				m.provCursor--
			}
		case "down", "j":
			if m.provCursor < len(wizardProviders)-1 {
				m.provCursor++
			}
		case "esc":
			m.stage = editStageMenu
		case "enter":
			chosen := wizardProviders[m.provCursor].name
			m.wiz.res.Package.Provider = chosen
			if chosen != "brew" {
				m.wiz.res.Package.Tap = ""
				m.wiz.res.Package.Cask = false
				m.wiz.res.UseTap = false
			}
			if chosen != "curl" {
				m.wiz.res.Package.Interpreter = ""
			}
			if chosen != "git" {
				m.wiz.res.Package.Save = false
			}
			m.rebuildMenu()
			m.stage = editStageMenu
		}
		return m, nil

	case editStageField:
		if km.String() == "esc" {
			m.wiz.errMsg = ""
			m.wiz.input.Blur()
			m.rebuildMenu()
			m.stage = editStageMenu
			return m, nil
		}
		prevIdx := m.wiz.stepIdx
		nextModel, cmd := m.wiz.updateForm(km)
		m.wiz = nextModel.(wizardModel)
		// When updateForm advances past the single edited step (or reaches confirm),
		// return cleanly to the edit menu with updated YAML preview.
		if m.wiz.stage == stageConfirm || m.wiz.stepIdx != prevIdx {
			m.wiz.input.Blur()
			m.rebuildMenu()
			m.stage = editStageMenu
			return m, nil
		}
		return m, cmd
	}
	return m, nil
}

// View renders the active [editStage]: YAML preview with a 12-row scrollable
// menu, provider selector, or single wizard field editor.
func (m editModel) View() string {
	var b strings.Builder
	b.WriteString(wizHeaderStyle.Render("envkit packages edit"))
	b.WriteString("  " + wizBadgeStyle.Render(m.wiz.res.Package.Label()))
	b.WriteString("\n\n")

	switch m.stage {
	case editStageMenu:
		data, err := yaml.Marshal(m.wiz.res.Package)
		if err == nil {
			b.WriteString(wizBoxStyle.Render(strings.TrimSpace(string(data))) + "\n\n")
		}
		if m.metaNote != "" {
			b.WriteString(wizSelectedStyle.Render("✓ "+m.metaNote) + "\n\n")
		}
		b.WriteString(wizSubtitleStyle.Render("Choose a field to edit (or Save changes):"))
		b.WriteString("\n\n")
		const maxVisible = 12
		start := 0
		if m.menuCursor >= maxVisible {
			start = m.menuCursor - maxVisible + 1
		}
		end := min(len(m.menuItems), start+maxVisible)
		for i := start; i < end; i++ {
			cursor := "  "
			line := m.menuItems[i].label
			if i == m.menuCursor {
				cursor = wizSelectedStyle.Render("> ")
				line = wizSelectedStyle.Render(line)
			}
			b.WriteString(fmt.Sprintf("%s%s\n", cursor, line))
		}
		b.WriteString(
			"\n" + wizHelpStyle.Render("↑/↓: move • Enter: edit/save • s: save • Esc/q: cancel\n"),
		)

	case editStageProvider:
		b.WriteString(wizSubtitleStyle.Render("Select new provider:"))
		b.WriteString("\n\n")
		for i, opt := range wizardProviders {
			cursor := "  "
			name := fmt.Sprintf("%-9s", opt.name)
			if i == m.provCursor {
				cursor = wizSelectedStyle.Render("> ")
				name = wizSelectedStyle.Render(name)
			}
			b.WriteString(fmt.Sprintf("%s%s %s\n", cursor, name, wizHelpStyle.Render(opt.desc)))
		}
		b.WriteString("\n" + wizHelpStyle.Render("↑/↓: move • Enter: select • Esc: back\n"))

	case editStageField:
		step := m.wiz.currentStep()
		b.WriteString(wizSubtitleStyle.Render(step.title) + "\n")
		if step.help != "" {
			b.WriteString(wizHelpStyle.Render(step.help) + "\n")
		}
		b.WriteString("\n")
		switch step.kind {
		case stepConfirm:
			yes, no := "  Yes  ", "  No  "
			if m.wiz.boolVal {
				yes = wizSelectedStyle.Render("[ Yes ]")
			} else {
				no = wizSelectedStyle.Render("[ No ]")
			}
			b.WriteString(fmt.Sprintf("%s   %s\n", yes, no))
		case stepChoice:
			parts := make([]string, len(step.options))
			for i, opt := range step.options {
				if i == m.wiz.choiceVal {
					parts[i] = wizSelectedStyle.Render("[ " + opt + " ]")
				} else {
					parts[i] = "  " + opt + "  "
				}
			}
			b.WriteString(strings.Join(parts, "   ") + "\n")
		case stepCommands:
			if len(m.wiz.res.Package.Commands) > 0 {
				for i, c := range m.wiz.res.Package.Commands {
					b.WriteString(fmt.Sprintf("  %d. %s\n", i+1, c))
				}
				b.WriteString("\n")
			}
			b.WriteString(m.wiz.input.View() + "\n")
		default:
			b.WriteString(m.wiz.input.View() + "\n")
		}
		if m.wiz.errMsg != "" {
			b.WriteString("\n" + wizErrStyle.Render("✗ "+m.wiz.errMsg) + "\n")
		}
		b.WriteString("\n" + wizHelpStyle.Render("Enter: apply • Esc: back to menu • Ctrl+C: cancel\n"))
	}
	return b.String()
}

// editPickerModel is the Bubbletea filterable list model used when
// `packages edit` is invoked without a positional package name.
type editPickerModel struct {
	all       []packages.Package
	filtered  []int
	cursor    int
	filter    textinput.Model
	done      bool
	cancelled bool
}

func newEditPickerModel(pkgs []packages.Package) editPickerModel {
	fi := textinput.New()
	fi.Placeholder = "type to filter packages..."
	fi.Width = 44
	fi.Focus()
	m := editPickerModel{all: pkgs, filter: fi}
	m.rebuild()
	return m
}

func (m *editPickerModel) rebuild() {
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

func (m editPickerModel) Init() tea.Cmd { return textinput.Blink }

func (m editPickerModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	km, ok := msg.(tea.KeyMsg)
	if !ok {
		var cmd tea.Cmd
		m.filter, cmd = m.filter.Update(msg)
		return m, cmd
	}
	switch km.String() {
	case "ctrl+c", "esc":
		m.cancelled = true
		return m, tea.Quit
	case "up":
		if m.cursor > 0 {
			m.cursor--
		}
		return m, nil
	case "down":
		if m.cursor < len(m.filtered)-1 {
			m.cursor++
		}
		return m, nil
	case "enter":
		if len(m.filtered) > 0 {
			m.done = true
			return m, tea.Quit
		}
		return m, nil
	}
	var cmd tea.Cmd
	m.filter, cmd = m.filter.Update(km)
	m.rebuild()
	return m, cmd
}

func (m editPickerModel) View() string {
	var b strings.Builder
	b.WriteString(wizTitleStyle.Render("envkit packages edit"))
	b.WriteString("\n")
	b.WriteString(wizSubtitleStyle.Render("Select a package to edit:") + "\n\n")
	b.WriteString("Filter: " + m.filter.View() + "\n\n")

	const maxVisible = 14
	start := 0
	if m.cursor >= maxVisible {
		start = m.cursor - maxVisible + 1
	}
	end := min(len(m.filtered), start+maxVisible)
	for pos := start; pos < end; pos++ {
		p := m.all[m.filtered[pos]]
		cursor := "  "
		label := fmt.Sprintf("%-22s %-9s", p.Label(), p.Provider)
		if pos == m.cursor {
			cursor = wizSelectedStyle.Render("> ")
			label = wizSelectedStyle.Render(label)
		}
		b.WriteString(fmt.Sprintf("%s%s %s\n", cursor, label, wizHelpStyle.Render(p.Description)))
	}
	if len(m.filtered) == 0 {
		b.WriteString(wizHelpStyle.Render("  (no matching packages)\n"))
	}
	b.WriteString("\n" + wizHelpStyle.Render("↑/↓: move • Enter: edit • Esc/Ctrl+C: cancel\n"))
	return b.String()
}

// runEditPicker runs [editPickerModel] on cmd's stdio streams and returns the
// selected [packages.Package] or [ErrWizardCancelled] on cancellation.
func runEditPicker(cmd *cobra.Command, pkgs []packages.Package) (packages.Package, error) {
	model := newEditPickerModel(pkgs)
	prog := tea.NewProgram(model, tea.WithInput(cmd.InOrStdin()), tea.WithOutput(cmd.OutOrStdout()))
	finalModel, err := prog.Run()
	if err != nil {
		return packages.Package{}, err
	}
	fm, ok := finalModel.(editPickerModel)
	if !ok || fm.cancelled || !fm.done || len(fm.filtered) == 0 {
		return packages.Package{}, ErrWizardCancelled
	}
	return fm.all[fm.filtered[fm.cursor]], nil
}
