// File wizard.go implements the interactive Bubble Tea package wizard, shared
// TUI lipgloss styles (`wiz*Style`), the exported [ErrWizardCancelled] sentinel,
// and shared CLI helpers ([hasLocalFlags], [parseCommaTags]).
//
// Purpose: guides users step-by-step through adding provider-specific package
// entries with inline validation, autocomplete suggestions, async metadata
// autofill, and paste-newline protection.
//
// Value: centralizes provider-specific field prompts, URL/tap/dependency
// validation, and consistent TUI styling so `add`, `edit`, `browse`,
// `uninstall`, and `import` share one source of truth.
//
// Impact: embedded by [browseModel] (modal add dialog) and [editModel] (field
// editing in edit.go), launched directly by `packages add` (add.go), and shared
// via [ErrWizardCancelled], [hasLocalFlags], [parseCommaTags], and `wiz*Style`
// across the package.

package packages

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/mateothegreat/envkit/envkit"
	"github.com/mateothegreat/envkit/envkit/packages"
	"github.com/mateothegreat/envkit/envkit/providers"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"gopkg.in/yaml.v3"
)

// ErrWizardCancelled is the sentinel error returned when a user aborts an
// interactive TUI flow without confirming (such as Ctrl+C, Esc/q on a top-level
// selector, or selecting Cancel on a confirmation screen).
//
// Purpose: lets CLI subcommands distinguish intentional user cancellation from
// real runtime or I/O failures.
//
// Value: callers check `errors.Is(err, ErrWizardCancelled)` to print a clean
// "cancelled" message and exit 0 instead of reporting an error.
//
// Impact: returned by [runWizard], [runUninstallPicker], [runImportPicker], and
// [editPackageInteractive] and checked by `add`, `edit`, `uninstall`, `import`,
// and `browse`. Changing its identity breaks `errors.Is` callers.
//
// Example:
//
//	res, err := runWizard(cmd, wizardModeAdd, cfg, wizardResult{IsNewPackage: true})
//	if errors.Is(err, ErrWizardCancelled) {
//		fmt.Fprintln(cmd.OutOrStdout(), "cancelled")
//		return nil
//	}
var ErrWizardCancelled = errors.New("wizard cancelled")

// wizardMode selects whether [wizardModel] runs the add-package flow or the
// install-existing-or-new flow.
type wizardMode int

const (
	wizardModeAdd wizardMode = iota
	wizardModeInstall
)

// wizardStage identifies the active screen in the [wizardModel] state machine.
type wizardStage int

const (
	stageProvider wizardStage = iota
	stageInstallChoice
	stageSelectPackages
	stageForm
	stageConfirm
)

// stepKind selects the input widget rendered for a [wizardStep].
type stepKind int

const (
	stepText stepKind = iota
	stepConfirm
	stepChoice
	stepCommands
)

type providerOption struct {
	name string
	desc string
}

// wizardProviders lists all 13 supported providers shown in `stageProvider` and
// in `edit.go`'s provider selector. Must stay in sync with [providers.All]
// (enforced by TestWizardAllProvidersAskOptionalTagsAndIgnorePastedEnter).
var wizardProviders = []providerOption{
	{name: "asdf", desc: "Version-managed tools via asdf plugins"},
	{name: "brew", desc: "Homebrew formulae, casks, and taps"},
	{name: "curl", desc: "Direct binary download or interpreter script"},
	{name: "docker", desc: "Containers from a docker run command"},
	{name: "git", desc: "Git repository build checkout or saved clone"},
	{name: "github", desc: "Prebuilt binaries from GitHub Releases"},
	{name: "go", desc: "Go CLI tools via go install"},
	{name: "helm", desc: "Helm CLI plugins"},
	{name: "macports", desc: "macOS ports via MacPorts (sudo port)"},
	{name: "npm", desc: "Global Node.js CLIs via npm"},
	{name: "pip", desc: "Python packages via pip3"},
	{name: "pnpm", desc: "Global Node.js CLIs via pnpm"},
	{name: "uvx", desc: "Isolated Python CLI tools via uv tool"},
}

// wizardResult holds the outcome collected by [wizardModel] for either adding
// a new package (IsNewPackage == true) or installing existing packages
// (IsNewPackage == false).
//
// Zero value is usable as an empty initial seed passed to [newWizardModel] or
// [runWizard]; [newWizardModel] defaults Install to true and sets UseTap when
// Package.Tap is non-empty.
type wizardResult struct {
	// IsNewPackage is true when creating (and optionally installing) a new
	// package entry; false when installing existing packages from packages.yaml.
	IsNewPackage bool

	// Fields for new package creation (interactive `packages add` and the modal
	// add dialog in `packages browse`).
	Package packages.Package
	Install bool
	Force   bool
	UseTap  bool

	// Fields for installing existing packages (`wizardModeInstall`).
	SelectedNames []string
	ExtraTags     []string
	ExtraDeps     []string
	ExtraCommands []string
	ExtraSudo     bool
}

// wizardStep declaratively defines one prompt in [wizardModel]'s dynamic form,
// including optional conditional visibility (showIf) and typed load/apply hooks.
type wizardStep struct {
	key         string
	title       string
	help        string
	placeholder string
	kind        stepKind
	required    bool
	options     []string
	showIf      func(*wizardResult) bool
	load        func(*wizardResult) string
	loadBool    func(*wizardResult) bool
	loadChoice  func(*wizardResult) int
	apply       func(string, *wizardResult) error
	applyBool   func(bool, *wizardResult)
	applyChoice func(int, *wizardResult)
}

// wizardModel is the Bubble Tea state machine powering [runWizard], the modal
// add dialog in [browseModel], and individual field editing in [editModel].
//
// Zero value is not usable; construct via [newWizardModel]. pasteGuard and
// fetchMeta default to false so unit tests run deterministically without clock
// sensitivity or network calls, and are enabled by [runWizard] and
// [browseModel.openAddWizard].
type wizardModel struct {
	mode      wizardMode
	stage     wizardStage
	cfg       *envkit.Config
	existing  map[string]bool
	provProvs map[string]packages.Provider
	provCount map[string]int

	// Provider selector state.
	provCursor int

	// Install-mode choice state (0 = install existing, 1 = add & install new).
	choiceCursor int

	// Multi-select state for existing packages of the chosen provider.
	provPkgs      []packages.Package
	pkgCursor     int
	selectedPkgs  map[int]bool
	selectFocused bool

	// Dynamic form steps.
	steps     []wizardStep
	stepIdx   int
	input     textinput.Model
	boolVal   bool
	choiceVal int
	confirmOK bool

	// Accumulated result and status.
	res         wizardResult
	errMsg      string
	metaNote    string
	caskTouched bool
	fetchMeta   bool
	done        bool
	cancelled   bool

	// Raw-paste trailing-Enter guard (enabled in interactive runWizard).
	pasteGuard  bool
	nowFn       func() time.Time
	lastRuneAt  time.Time
	burstCount  int
	lastPasteAt time.Time
}

// Shared lipgloss styles reused across wizard.go, browse.go, edit.go,
// import.go, and uninstall.go for consistent TUI headings, selections, badges,
// errors, help footers, and rounded dialog borders.
var (
	wizHeaderStyle = lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("63"))
	wizTitleStyle = lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("63")).
			MarginBottom(1)
	wizSubtitleStyle = lipgloss.NewStyle().
				Bold(true).
				Foreground(lipgloss.Color("212"))
	wizHelpStyle = lipgloss.NewStyle().
			Foreground(lipgloss.Color("241"))
	wizSelectedStyle = lipgloss.NewStyle().
				Bold(true).
				Foreground(lipgloss.Color("86"))
	wizErrStyle = lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("196"))
	wizBoxStyle = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.Color("63")).
			Padding(0, 1)
	wizBadgeStyle = lipgloss.NewStyle().
			Foreground(lipgloss.Color("229")).
			Background(lipgloss.Color("57")).
			Padding(0, 1)
)

// newWizardModel constructs a [wizardModel] starting at stageProvider from cfg
// and an optional initial [wizardResult].
//
// Populates existing package labels and per-provider manifest counts from
// cfg.Packages, aligns provCursor with initial.Package.Provider if set, sets
// initial.UseTap when initial.Package.Tap is non-empty, and always initializes
// initial.Install to true for both wizardModeAdd and wizardModeInstall.
//
// Arguments:
//   - mode: [wizardModeAdd] or [wizardModeInstall].
//   - cfg: loaded manifest used for duplicate/dependency validation and
//     autocomplete suggestions; must be non-nil.
//   - initial: starting result values (e.g. `wizardResult{IsNewPackage: true}`).
//
// Returns a ready-to-run [wizardModel] with pasteGuard and fetchMeta disabled.
//
// Example:
//
//	m := newWizardModel(wizardModeAdd, cfg, wizardResult{IsNewPackage: true})
func newWizardModel(mode wizardMode, cfg *envkit.Config, initial wizardResult) wizardModel {
	existing := make(map[string]bool, len(cfg.Packages))
	provCount := make(map[string]int)
	for _, p := range cfg.Packages {
		existing[p.Label()] = true
		if p.Provider != "" {
			provCount[p.Provider]++
		}
	}

	ti := textinput.New()
	ti.CharLimit = 512
	ti.Width = 64

	provCursor := 0
	if initial.Package.Provider != "" {
		for i, opt := range wizardProviders {
			if opt.name == initial.Package.Provider {
				provCursor = i
				break
			}
		}
	}

	if mode == wizardModeInstall || mode == wizardModeAdd {
		initial.Install = true
	}
	if initial.Package.Tap != "" {
		initial.UseTap = true
	}

	return wizardModel{
		mode:         mode,
		stage:        stageProvider,
		cfg:          cfg,
		existing:     existing,
		provProvs:    providers.All(),
		provCount:    provCount,
		provCursor:   provCursor,
		selectedPkgs: make(map[int]bool),
		input:        ti,
		confirmOK:    true,
		res:          initial,
		nowFn:        time.Now,
	}
}

func (m *wizardModel) now() time.Time {
	if m.nowFn != nil {
		return m.nowFn()
	}
	return time.Now()
}

// recordTextInput tracks multi-rune or rapid-burst key events characteristic of
// clipboard pastes (including terminals without bracketed paste where msg.Paste
// is false).
//
// Why it exists: terminals without bracketed paste deliver pasted text as rapid
// KeyRunes events followed immediately by KeyEnter; recording bursts of >= 4
// runes arriving < 15ms apart lets [wizardModel.isPastedEnter] ignore the
// trailing Enter instead of silently skipping optional steps such as tags.
//
// Arguments:
//   - msg: key event received in `stepText` or `stepCommands`.
//
// No-op when m.pasteGuard is false.
//
// Example:
//
//	m.recordTextInput(msg)
func (m *wizardModel) recordTextInput(msg tea.KeyMsg) {
	if !m.pasteGuard {
		return
	}
	t := m.now()
	if msg.Paste || len(msg.Runes) > 1 {
		m.lastPasteAt = t
		m.lastRuneAt = t
		m.burstCount += max(len(msg.Runes), 1)
		return
	}
	if msg.Type == tea.KeyRunes || msg.Type == tea.KeySpace {
		if !m.lastRuneAt.IsZero() && t.Sub(m.lastRuneAt) < 15*time.Millisecond {
			m.burstCount++
			if m.burstCount >= 4 {
				m.lastPasteAt = t
			}
		} else {
			m.burstCount = 1
		}
		m.lastRuneAt = t
	}
}

// isPastedEnter reports whether an Enter key event is a trailing newline from
// a bracketed (`msg.Paste == true`) or raw clipboard paste (within 50ms of
// m.lastPasteAt when m.pasteGuard is enabled) rather than an intentional user
// submit.
//
// Arguments:
//   - msg: Enter key event to classify.
//
// Returns true when the caller should ignore the Enter event.
//
// Example:
//
//	if msg.String() == "enter" && m.isPastedEnter(msg) {
//		return m, nil
//	}
func (m *wizardModel) isPastedEnter(msg tea.KeyMsg) bool {
	if msg.Paste {
		return true
	}
	if !m.pasteGuard || m.lastPasteAt.IsZero() {
		return false
	}
	return m.now().Sub(m.lastPasteAt) < 50*time.Millisecond
}

func (m wizardModel) Init() tea.Cmd {
	return textinput.Blink
}

// Update processes Bubble Tea messages for [wizardModel]: applies matching
// asynchronous [metadataFetchedMsg] values into empty Description/Docs fields
// (and Cask unless m.caskTouched is true) without overwriting user input,
// aborts on Ctrl+C, dispatches keys to the active stage handler, and forwards
// remaining messages (such as cursor blink) to the text input during form steps.
//
// Arguments:
//   - msg: incoming [tea.Msg].
//
// Returns the updated model and next [tea.Cmd].
//
// Example:
//
//	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
func (m wizardModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case metadataFetchedMsg:
		if msg.provider == m.res.Package.Provider {
			applied := false
			if m.res.Package.Description == "" && msg.meta.Description != "" {
				m.res.Package.Description = msg.meta.Description
				applied = true
			}
			if m.res.Package.Docs == "" && msg.meta.Docs != "" {
				m.res.Package.Docs = msg.meta.Docs
				applied = true
			}
			if msg.meta.HasCask && !m.caskTouched {
				m.res.Package.Cask = msg.meta.IsCask
				applied = true
				if m.stage == stageForm && m.currentStep().key == "cask" {
					if msg.meta.IsCask {
						m.choiceVal = 1
					} else {
						m.choiceVal = 0
					}
				}
			}
			if m.stage == stageForm {
				switch m.currentStep().key {
				case "docs":
					if m.input.Value() == "" && m.res.Package.Docs != "" {
						m.input.SetValue(m.res.Package.Docs)
						m.input.CursorEnd()
					}
				case "description":
					if m.input.Value() == "" && m.res.Package.Description != "" {
						m.input.SetValue(m.res.Package.Description)
						m.input.CursorEnd()
					}
				}
			}
			if applied {
				kind := ""
				if msg.meta.HasCask {
					if msg.meta.IsCask {
						kind = " (detected Cask)"
					} else {
						kind = " (detected Formula)"
					}
				}
				m.metaNote = fmt.Sprintf("auto-filled metadata from %s%s", msg.meta.Source, kind)
			}
		}
		return m, nil

	case tea.KeyMsg:
		switch msg.String() {
		case "ctrl+c":
			m.cancelled = true
			return m, tea.Quit
		}

		switch m.stage {
		case stageProvider:
			return m.updateProvider(msg)
		case stageInstallChoice:
			return m.updateInstallChoice(msg)
		case stageSelectPackages:
			return m.updateSelectPackages(msg)
		case stageForm:
			return m.updateForm(msg)
		case stageConfirm:
			return m.updateConfirm(msg)
		}
	}
	if m.stage == stageForm && m.currentStep().kind != stepConfirm &&
		m.currentStep().kind != stepChoice {
		var cmd tea.Cmd
		m.input, cmd = m.input.Update(msg)
		return m, cmd
	}
	return m, nil
}

// updateProvider handles navigation and provider selection on stageProvider,
// transitioning to stageInstallChoice (when existing entries exist in
// wizardModeInstall) or directly into the new-package form.
func (m wizardModel) updateProvider(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	m.errMsg = ""
	switch msg.String() {
	case "up", "k":
		if m.provCursor > 0 {
			m.provCursor--
		}
	case "down", "j":
		if m.provCursor < len(wizardProviders)-1 {
			m.provCursor++
		}
	case "q", "esc":
		m.cancelled = true
		return m, tea.Quit
	case "enter":
		chosen := wizardProviders[m.provCursor].name
		m.res.Package.Provider = chosen
		if m.mode == wizardModeInstall {
			m.provPkgs = m.packagesForProvider(chosen)
			if len(m.provPkgs) > 0 {
				m.choiceCursor = 0
				m.stage = stageInstallChoice
				return m, nil
			}
			// No existing packages for this provider: jump straight to adding & installing a new one.
			m.res.IsNewPackage = true
			m.res.Install = true
			m.startNewPackageForm(chosen)
			return m, m.input.Focus()
		}
		m.res.IsNewPackage = true
		m.startNewPackageForm(chosen)
		return m, m.input.Focus()
	}
	return m, nil
}

// updateInstallChoice handles the two-option menu on stageInstallChoice
// (install existing packages vs add and install a new package).
func (m wizardModel) updateInstallChoice(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	m.errMsg = ""
	switch msg.String() {
	case "up", "k":
		if m.choiceCursor > 0 {
			m.choiceCursor--
		}
	case "down", "j":
		if m.choiceCursor < 1 {
			m.choiceCursor++
		}
	case "esc", "shift+tab":
		m.stage = stageProvider
		return m, nil
	case "enter":
		if m.choiceCursor == 0 {
			m.res.IsNewPackage = false
			m.pkgCursor = 0
			m.selectedPkgs = make(map[int]bool)
			m.stage = stageSelectPackages
			return m, nil
		}
		m.res.IsNewPackage = true
		m.res.Install = true
		m.startNewPackageForm(m.res.Package.Provider)
		return m, m.input.Focus()
	}
	return m, nil
}

// updateSelectPackages handles multi-selection (Space, `a` toggle-all, Enter)
// on stageSelectPackages before starting the existing-install follow-up form.
func (m wizardModel) updateSelectPackages(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	m.errMsg = ""
	switch msg.String() {
	case "up", "k":
		if m.pkgCursor > 0 {
			m.pkgCursor--
		}
	case "down", "j":
		if m.pkgCursor < len(m.provPkgs)-1 {
			m.pkgCursor++
		}
	case " ":
		m.selectedPkgs[m.pkgCursor] = !m.selectedPkgs[m.pkgCursor]
		if !m.selectedPkgs[m.pkgCursor] {
			delete(m.selectedPkgs, m.pkgCursor)
		}
	case "a":
		if len(m.selectedPkgs) == len(m.provPkgs) {
			m.selectedPkgs = make(map[int]bool)
		} else {
			for i := range m.provPkgs {
				m.selectedPkgs[i] = true
			}
		}
	case "esc", "shift+tab":
		m.stage = stageInstallChoice
		return m, nil
	case "enter":
		var names []string
		for i, p := range m.provPkgs {
			if m.selectedPkgs[i] {
				names = append(names, p.Label())
			}
		}
		if len(names) == 0 {
			m.errMsg = "Select at least one package with Space (or press a to select all)."
			return m, nil
		}
		m.res.SelectedNames = names
		m.startExistingInstallForm(m.res.Package.Provider)
		return m, m.input.Focus()
	}
	return m, nil
}

// updateForm handles input for the current [wizardStep] across stepConfirm,
// stepChoice (supporting single-letter option shortcuts and setting caskTouched),
// stepCommands (Enter adds or advances on empty; Backspace on empty removes the
// last command), and stepText (with paste-newline guards and async metadata fetch).
func (m wizardModel) updateForm(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	step := m.currentStep()
	switch msg.String() {
	case "esc", "shift+tab":
		m.errMsg = ""
		return m.prevStep()
	}

	switch step.kind {
	case stepConfirm:
		switch msg.String() {
		case "left", "right", "h", "l", "tab", " ":
			m.boolVal = !m.boolVal
		case "y", "Y":
			m.boolVal = true
		case "n", "N":
			m.boolVal = false
		case "enter":
			if step.applyBool != nil {
				step.applyBool(m.boolVal, &m.res)
			}
			m.errMsg = ""
			return m.nextStep()
		}
		return m, nil

	case stepChoice:
		n := len(step.options)
		switch k := msg.String(); k {
		case "left", "h", "up", "k":
			if m.choiceVal > 0 {
				m.choiceVal--
			}
		case "right", "l", "down", "j":
			if m.choiceVal < n-1 {
				m.choiceVal++
			}
		case "tab", " ":
			if n > 0 {
				m.choiceVal = (m.choiceVal + 1) % n
			}
		case "enter":
			if step.applyChoice != nil {
				step.applyChoice(m.choiceVal, &m.res)
			}
			if step.key == "cask" {
				m.caskTouched = true
			}
			m.errMsg = ""
			return m.nextStep()
		default:
			if len(k) == 1 {
				lk := strings.ToLower(k)
				for i, opt := range step.options {
					if strings.HasPrefix(strings.ToLower(opt), lk) {
						m.choiceVal = i
						break
					}
				}
			}
		}
		return m, nil

	case stepCommands:
		// A paste's trailing Enter is ignored only when nothing is typed yet;
		// with text in the input the Enter submits the command.
		if msg.String() == "enter" && m.input.Value() == "" && m.isPastedEnter(msg) {
			return m, nil
		}
		if msg.Paste && len(msg.Runes) > 0 {
			msg = stripPasteNewlines(msg)
		}
		switch msg.String() {
		case "enter":
			val := strings.TrimSpace(m.input.Value())
			if val == "" {
				m.errMsg = ""
				return m.nextStep()
			}
			if err := step.apply(val, &m.res); err != nil {
				m.errMsg = err.Error()
				return m, nil
			}
			m.input.SetValue("")
			m.errMsg = ""
			return m, nil
		case "backspace":
			if m.input.Value() == "" {
				if m.res.IsNewPackage && len(m.res.Package.Commands) > 0 {
					m.res.Package.Commands = m.res.Package.Commands[:len(m.res.Package.Commands)-1]
					return m, nil
				}
				if !m.res.IsNewPackage && len(m.res.ExtraCommands) > 0 {
					m.res.ExtraCommands = m.res.ExtraCommands[:len(m.res.ExtraCommands)-1]
					return m, nil
				}
			}
		}
		m.recordTextInput(msg)
		var cmd tea.Cmd
		m.input, cmd = m.input.Update(msg)
		return m, cmd

	default: // stepText
		if msg.String() == "enter" && m.isPastedEnter(msg) {
			return m, nil
		}
		if msg.Paste && len(msg.Runes) > 0 {
			msg = stripPasteNewlines(msg)
		}
		if msg.String() == "enter" {
			val := strings.TrimSpace(m.input.Value())
			if step.required && val == "" {
				m.errMsg = "This field is required."
				return m, nil
			}
			if step.apply != nil {
				if err := step.apply(val, &m.res); err != nil {
					m.errMsg = err.Error()
					return m, nil
				}
			}
			m.errMsg = ""
			fetchCmd := m.maybeFetchMetadataCmd(step.key)
			nextModel, nextCmd := m.nextStep()
			if fetchCmd != nil {
				return nextModel, tea.Batch(nextCmd, fetchCmd)
			}
			return nextModel, nextCmd
		}
		m.recordTextInput(msg)
		var cmd tea.Cmd
		m.input, cmd = m.input.Update(msg)
		return m, cmd
	}
}

// updateConfirm handles the review screen: toggles Confirm/Cancel, jumps back
// to the tags step on `t`/`T`, steps back on Esc/Shift+Tab, or finishes on
// Enter/q.
func (m wizardModel) updateConfirm(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "left", "right", "h", "l", "tab", " ":
		m.confirmOK = !m.confirmOK
	case "y", "Y":
		m.confirmOK = true
	case "n", "N":
		m.confirmOK = false
	case "t", "T":
		for i, s := range m.steps {
			if s.key == "tags" || s.key == "extra_tags" {
				m.stage = stageForm
				m.stepIdx = i
				m.errMsg = ""
				m.loadCurrentStep()
				return m, m.input.Focus()
			}
		}
	case "esc", "shift+tab":
		m.stage = stageForm
		m.stepIdx = len(m.steps) - 1
		for m.stepIdx > 0 && m.steps[m.stepIdx].showIf != nil && !m.steps[m.stepIdx].showIf(&m.res) {
			m.stepIdx--
		}
		m.loadCurrentStep()
		return m, m.input.Focus()
	case "q":
		m.cancelled = true
		return m, tea.Quit
	case "enter":
		if !m.confirmOK {
			m.cancelled = true
			return m, tea.Quit
		}
		m.done = true
		return m, tea.Quit
	}
	return m, nil
}

func (m *wizardModel) startNewPackageForm(provider string) {
	m.steps = m.buildNewPackageSteps(provider)
	m.stepIdx = 0
	m.stage = stageForm
	m.errMsg = ""
	for m.stepIdx < len(m.steps) && m.steps[m.stepIdx].showIf != nil && !m.steps[m.stepIdx].showIf(&m.res) {
		m.stepIdx++
	}
	if m.stepIdx >= len(m.steps) {
		m.stage = stageConfirm
		m.confirmOK = true
		return
	}
	m.loadCurrentStep()
}

func (m *wizardModel) startExistingInstallForm(provider string) {
	m.steps = m.buildExistingInstallSteps(provider)
	m.stepIdx = 0
	m.stage = stageForm
	m.errMsg = ""
	for m.stepIdx < len(m.steps) && m.steps[m.stepIdx].showIf != nil && !m.steps[m.stepIdx].showIf(&m.res) {
		m.stepIdx++
	}
	if m.stepIdx >= len(m.steps) {
		m.stage = stageConfirm
		m.confirmOK = true
		return
	}
	m.loadCurrentStep()
}

func (m wizardModel) nextStep() (tea.Model, tea.Cmd) {
	m.stepIdx++
	for m.stepIdx < len(m.steps) {
		if m.steps[m.stepIdx].showIf == nil || m.steps[m.stepIdx].showIf(&m.res) {
			m.loadCurrentStep()
			return m, m.input.Focus()
		}
		m.stepIdx++
	}
	m.stage = stageConfirm
	m.confirmOK = true
	m.input.Blur()
	return m, nil
}

func (m wizardModel) prevStep() (tea.Model, tea.Cmd) {
	for i := m.stepIdx - 1; i >= 0; i-- {
		if m.steps[i].showIf == nil || m.steps[i].showIf(&m.res) {
			m.stepIdx = i
			m.loadCurrentStep()
			return m, m.input.Focus()
		}
	}
	m.input.Blur()
	if m.mode == wizardModeInstall {
		if !m.res.IsNewPackage {
			m.stage = stageSelectPackages
			return m, nil
		}
		if len(m.provPkgs) > 0 {
			m.stage = stageInstallChoice
			return m, nil
		}
	}
	m.stage = stageProvider
	return m, nil
}

func (m wizardModel) currentStep() wizardStep {
	if m.stepIdx >= 0 && m.stepIdx < len(m.steps) {
		return m.steps[m.stepIdx]
	}
	return wizardStep{}
}

// loadCurrentStep synchronizes m.input, m.boolVal, or m.choiceVal with the
// active [wizardStep] and populates autocomplete suggestions from cfg.Packages
// for dependency and tag fields.
func (m *wizardModel) loadCurrentStep() {
	step := m.currentStep()
	m.input.SetSuggestions(nil)
	m.input.ShowSuggestions = false
	switch step.kind {
	case stepConfirm:
		m.input.Blur()
		if step.loadBool != nil {
			m.boolVal = step.loadBool(&m.res)
		} else {
			m.boolVal = false
		}
	case stepChoice:
		m.input.Blur()
		if step.loadChoice != nil {
			m.choiceVal = step.loadChoice(&m.res)
		} else {
			m.choiceVal = 0
		}
	case stepCommands:
		m.input.Placeholder = step.placeholder
		m.input.SetValue("")
		m.input.CursorEnd()
	default:
		m.input.Placeholder = step.placeholder
		if step.key == "dependencies" || step.key == "extra_deps" {
			var names []string
			for _, p := range m.cfg.Packages {
				names = append(names, p.Label())
			}
			m.input.SetSuggestions(names)
			m.input.ShowSuggestions = true
		} else if step.key == "tags" || step.key == "extra_tags" {
			seen := make(map[string]bool)
			var tagSugg []string
			for _, p := range m.cfg.Packages {
				for _, t := range p.Tags {
					lt := strings.ToLower(t)
					if !seen[lt] {
						seen[lt] = true
						tagSugg = append(tagSugg, t)
					}
				}
			}
			m.input.SetSuggestions(tagSugg)
			m.input.ShowSuggestions = true
		}
		val := ""
		if step.load != nil {
			val = step.load(&m.res)
		}
		m.input.SetValue(val)
		m.input.CursorEnd()
	}
}

func (m wizardModel) packagesForProvider(provider string) []packages.Package {
	var out []packages.Package
	for _, p := range m.cfg.Packages {
		if p.Provider == provider {
			out = append(out, p)
		}
	}
	return out
}

// buildNewPackageSteps constructs the provider-tailored sequence of wizard
// questions for adding (and optionally installing) a new package.
//
// Also called by [editModel] in edit.go to derive the editable field list for a
// package's provider. Validates URLs via [envkit.URLChecker] when supported by
// the provider, validates Homebrew taps via [providers.ValidateBrewTap], always
// includes an unconditional optional "tags" step, dynamically reveals "tap"
// when UseTap is true and "sudo" for non-curl providers only when post-install
// commands are present, and appends the "install" confirmation in wizardModeAdd.
//
// Arguments:
//   - provider: provider name (e.g. "brew", "github", "uvx", "curl").
//
// Returns the ordered slice of [wizardStep] definitions for provider.
//
// Example:
//
//	steps := m.buildNewPackageSteps("brew")
func (m wizardModel) buildNewPackageSteps(provider string) []wizardStep {
	checkURL := func(url string, r *wizardResult) error {
		tmp := r.Package
		tmp.URL = url
		if prov, ok := m.provProvs[provider]; ok {
			if checker, ok := prov.(envkit.URLChecker); ok {
				return checker.CheckURL(tmp)
			}
		}
		return nil
	}

	steps := []wizardStep{
		{
			key:         "name",
			title:       "Package name",
			help:        "Canonical CLI label used in packages.yaml (e.g. ripgrep, httptap, fzf-tab)",
			placeholder: "my-tool",
			kind:        stepText,
			required:    true,
			load:        func(r *wizardResult) string { return r.Package.Name },
			apply: func(val string, r *wizardResult) error {
				if !r.Force && m.existing[val] {
					return fmt.Errorf(
						"package %q already exists in packages.yaml (use --force to overwrite)",
						val,
					)
				}
				r.Package.Name = val
				return nil
			},
		},
		{
			key:         "executable",
			title:       "Executable name (optional)",
			help:        "Binary name checked on PATH; leave blank to default to the package name",
			placeholder: "defaults to package name",
			kind:        stepText,
			load: func(r *wizardResult) string {
				if r.Package.Executable != "" && r.Package.Executable != r.Package.Name {
					return r.Package.Executable
				}
				return ""
			},
			apply: func(val string, r *wizardResult) error {
				if val == "" {
					r.Package.Executable = r.Package.Name
				} else {
					r.Package.Executable = val
				}
				return nil
			},
		},
	}

	switch provider {
	case "asdf":
		steps = append(steps,
			wizardStep{
				key:         "url",
				title:       "asdf plugin repository URL (optional)",
				help:        "Custom git plugin repo; leave blank to use asdf's built-in plugin index",
				placeholder: "https://github.com/owner/asdf-plugin.git",
				kind:        stepText,
				load:        func(r *wizardResult) string { return r.Package.URL },
				apply: func(val string, r *wizardResult) error {
					r.Package.URL = val
					return nil
				},
			},
			versionStep("latest", "Version pin (e.g. 3.1.1) or latest"),
		)

	case "brew":
		steps = append(
			steps,
			wizardStep{
				key:     "cask",
				title:   "Homebrew package type",
				help:    "Formula is default (`brew install <pkg>`); Cask installs macOS apps/binaries (`brew install --cask <pkg>`). Use ←/→ or f/c.",
				kind:    stepChoice,
				options: []string{"Formula", "Cask"},
				loadChoice: func(r *wizardResult) int {
					if r.Package.Cask {
						return 1
					}
					return 0
				},
				applyChoice: func(idx int, r *wizardResult) {
					r.Package.Cask = idx == 1
				},
			},
			wizardStep{
				key:      "needs_tap",
				title:    "Requires a custom Homebrew tap?",
				help:     "No for standard Homebrew formulae/casks (e.g. procs, jq); Yes only for third-party owner/tap repositories",
				kind:     stepConfirm,
				loadBool: func(r *wizardResult) bool { return r.UseTap || r.Package.Tap != "" },
				applyBool: func(v bool, r *wizardResult) {
					r.UseTap = v
					if !v {
						r.Package.Tap = ""
					}
				},
			},
			wizardStep{
				key:         "tap",
				title:       "Homebrew tap (owner/repo)",
				help:        "Third-party tap passed to `brew tap` before installing (e.g. robscott/tap)",
				placeholder: "owner/tap",
				kind:        stepText,
				required:    true,
				showIf:      func(r *wizardResult) bool { return r.UseTap },
				load:        func(r *wizardResult) string { return r.Package.Tap },
				apply: func(val string, r *wizardResult) error {
					val = strings.TrimSpace(strings.TrimPrefix(val, "brew tap "))
					if err := providers.ValidateBrewTap(val); err != nil {
						return err
					}
					r.Package.Tap = val
					return nil
				},
			},
			wizardStep{
				key:         "package",
				title:       "Homebrew formula/cask override (optional)",
				help:        "Formula or cask name if different from package name (e.g. robscott/tap/kube-capacity); blank uses package name",
				placeholder: "defaults to package name",
				kind:        stepText,
				load:        func(r *wizardResult) string { return r.Package.Package },
				apply: func(val string, r *wizardResult) error {
					r.Package.Package = val
					return nil
				},
			},
			versionStep(
				"latest",
				"Version label (Homebrew installs formula/cask default; usually latest)",
			),
		)

	case "go":
		steps = append(steps,
			wizardStep{
				key:         "url",
				title:       "Go module path (required)",
				help:        "Import path without https:// scheme (e.g. github.com/air-verse/air)",
				placeholder: "github.com/owner/tool",
				kind:        stepText,
				required:    true,
				load:        func(r *wizardResult) string { return r.Package.URL },
				apply: func(val string, r *wizardResult) error {
					if err := checkURL(val, r); err != nil {
						return err
					}
					r.Package.URL = val
					return nil
				},
			},
			versionStep("latest", "Go module version tag (e.g. v1.61.0) or latest"),
		)

	case "docker":
		steps = append(steps,
			wizardStep{
				key:         "package",
				title:       "Docker run command (required)",
				help:        "Full docker run line. -p sets the URL to localhost; --name identifies the container for uninstall",
				placeholder: "docker run -d -p 8080:80 --name app image:tag",
				kind:        stepText,
				required:    true,
				load:        func(r *wizardResult) string { return r.Package.Package },
				apply: func(val string, r *wizardResult) error {
					tmp := r.Package
					tmp.Package = val
					if err := (providers.DockerProvider{}).CheckURL(tmp); err != nil {
						return err
					}
					r.Package.Package = val
					return applyDockerURL(&r.Package)
				},
			},
		)

	case "macports":
		steps = append(steps,
			wizardStep{
				key:         "package",
				title:       "MacPorts port name / variants override (optional)",
				help:        "Port name and optional +variants if different from package name (e.g. ffmpeg +gpl2 +nonfree)",
				placeholder: "defaults to package name",
				kind:        stepText,
				load:        func(r *wizardResult) string { return r.Package.Package },
				apply: func(val string, r *wizardResult) error {
					r.Package.Package = val
					return nil
				},
			},
			versionStep("latest", "Version label (MacPorts installs portfile default; usually latest)"),
		)

	case "npm", "pnpm":
		steps = append(steps,
			wizardStep{
				key:         "package",
				title:       provider + " package name override (optional)",
				help:        "Scoped or registry package name if different from label (e.g. @opencode/cli)",
				placeholder: "defaults to package name",
				kind:        stepText,
				load:        func(r *wizardResult) string { return r.Package.Package },
				apply: func(val string, r *wizardResult) error {
					r.Package.Package = val
					return nil
				},
			},
			versionStep("latest", "Package version (e.g. 2.1.0) or latest"),
		)

	case "curl":
		steps = append(steps,
			wizardStep{
				key:         "url",
				title:       "Download URL (required)",
				help:        "HTTP(S) URL to a standalone binary or installer script",
				placeholder: "https://example.com/install.sh",
				kind:        stepText,
				required:    true,
				load:        func(r *wizardResult) string { return r.Package.URL },
				apply: func(val string, r *wizardResult) error {
					if err := checkURL(val, r); err != nil {
						return err
					}
					r.Package.URL = val
					return nil
				},
			},
			wizardStep{
				key:         "interpreter",
				title:       "Script interpreter (optional)",
				help:        "Run downloaded URL via interpreter (e.g. sh, bash -e, python3); leave blank for raw binary",
				placeholder: "sh (leave empty for direct binary)",
				kind:        stepText,
				load:        func(r *wizardResult) string { return r.Package.Interpreter },
				apply: func(val string, r *wizardResult) error {
					r.Package.Interpreter = val
					return nil
				},
			},
			targetStep("Destination directory override (e.g. /usr/local/bin); blank uses install_path"),
			sudoStep("Run curl download / installer script with sudo?"),
		)

	case "github":
		steps = append(steps,
			wizardStep{
				key:         "url",
				title:       "GitHub repository (required)",
				help:        "owner/repo or full GitHub URL (e.g. junegunn/fzf)",
				placeholder: "owner/repo",
				kind:        stepText,
				required:    true,
				load:        func(r *wizardResult) string { return r.Package.URL },
				apply: func(val string, r *wizardResult) error {
					if err := checkURL(val, r); err != nil {
						return err
					}
					r.Package.URL = val
					return nil
				},
			},
			versionStep("latest", "Release tag (e.g. v0.60.0) or latest"),
			targetStep("Destination directory override (e.g. /usr/local/bin); blank uses install_path"),
		)

	case "git":
		steps = append(
			steps,
			wizardStep{
				key:         "url",
				title:       "Git repository URL (required)",
				help:        "Repository URL starting with https://, http://, ssh://, git://, or git@",
				placeholder: "https://github.com/owner/repo.git",
				kind:        stepText,
				required:    true,
				load:        func(r *wizardResult) string { return r.Package.URL },
				apply: func(val string, r *wizardResult) error {
					if err := checkURL(val, r); err != nil {
						return err
					}
					r.Package.URL = val
					return nil
				},
			},
			versionStep("latest", "Branch or tag pin, or latest for default branch"),
			wizardStep{
				key:      "save",
				title:    "Keep cloned repository on disk (--save)?",
				help:     "Yes keeps the checkout at target; No clones to a temp directory and deletes it after commands run",
				kind:     stepConfirm,
				loadBool: func(r *wizardResult) bool { return r.Package.Save },
				applyBool: func(v bool, r *wizardResult) {
					r.Package.Save = v
				},
			},
			targetStep(
				"Target directory (clone destination when saved, or binary location e.g. /usr/local/bin)",
			),
		)

	case "helm":
		steps = append(steps,
			wizardStep{
				key:         "url",
				title:       "Helm plugin URL (required)",
				help:        "Repository URL passed to `helm plugin install` (e.g. https://github.com/databus23/helm-diff)",
				placeholder: "https://github.com/owner/helm-plugin",
				kind:        stepText,
				required:    true,
				load:        func(r *wizardResult) string { return r.Package.URL },
				apply: func(val string, r *wizardResult) error {
					if err := checkURL(val, r); err != nil {
						return err
					}
					r.Package.URL = val
					return nil
				},
			},
			versionStep("latest", "Helm plugin version tag (e.g. 3.9.14) or latest"),
		)

	case "pip", "uvx":
		pkgHelp := "PyPI package spec with optional extras (e.g. httpie or httptap[completion]); leave blank to use package name"
		steps = append(steps,
			wizardStep{
				key:         "package",
				title:       "Python package spec",
				help:        pkgHelp,
				placeholder: "package or package[extra]",
				kind:        stepText,
				load: func(r *wizardResult) string {
					if r.Package.Package != "" {
						return r.Package.Package
					}
					if provider == "uvx" {
						return r.Package.Name
					}
					return ""
				},
				apply: func(val string, r *wizardResult) error {
					if val == "" && provider == "uvx" {
						r.Package.Package = r.Package.Name
					} else {
						r.Package.Package = val
					}
					return nil
				},
			},
			wizardStep{
				key:         "url",
				title:       "Custom VCS / archive URL (optional)",
				help:        "Optional git+https://... or https://... source; leave blank to install from PyPI",
				placeholder: "git+https://github.com/owner/repo",
				kind:        stepText,
				load:        func(r *wizardResult) string { return r.Package.URL },
				apply: func(val string, r *wizardResult) error {
					if err := checkURL(val, r); err != nil {
						return err
					}
					r.Package.URL = val
					return nil
				},
			},
			versionStep("latest", "Exact version (e.g. 1.13.0), PEP 440 range (>=0.3,<0.4), or latest"),
		)
	}

	// Common metadata, tags, dependencies, and post-install commands.
	steps = append(steps,
		wizardStep{
			key:         "docs",
			title:       "Documentation URL (optional)",
			help:        "Homepage or docs link shown in `packages search`",
			placeholder: "https://example.com/docs",
			kind:        stepText,
			load:        func(r *wizardResult) string { return r.Package.Docs },
			apply: func(val string, r *wizardResult) error {
				r.Package.Docs = val
				return nil
			},
		},
		wizardStep{
			key:         "description",
			title:       "Description (optional)",
			help:        "Short human-readable summary of the tool",
			placeholder: "What this tool does",
			kind:        stepText,
			load:        func(r *wizardResult) string { return r.Package.Description },
			apply: func(val string, r *wizardResult) error {
				r.Package.Description = val
				return nil
			},
		},
		wizardStep{
			key:         "tags",
			title:       "Tags (optional)",
			help:        "Comma-separated tags for filtering with --tags (e.g. k8s,cli,monitoring)",
			placeholder: "tag1,tag2,tag3",
			kind:        stepText,
			load:        func(r *wizardResult) string { return strings.Join(r.Package.Tags, ",") },
			apply: func(val string, r *wizardResult) error {
				if val == "" {
					r.Package.Tags = nil
					return nil
				}
				tags, err := parseCommaTags(strings.Split(val, ","))
				if err != nil {
					return err
				}
				r.Package.Tags = tags
				return nil
			},
		},
		wizardStep{
			key:         "dependencies",
			title:       "Dependencies (optional)",
			help:        "Comma-separated existing package labels in packages.yaml that must install first",
			placeholder: "git-lfs,uv",
			kind:        stepText,
			load: func(r *wizardResult) string {
				var names []string
				for _, d := range r.Package.Dependencies {
					names = append(names, d.Name)
				}
				return strings.Join(names, ",")
			},
			apply: func(val string, r *wizardResult) error {
				if val == "" {
					r.Package.Dependencies = nil
					return nil
				}
				var deps []envkit.Dependency
				seen := make(map[string]bool)
				for _, part := range strings.Split(val, ",") {
					d := strings.TrimSpace(part)
					if d == "" {
						return fmt.Errorf("dependency cannot be empty")
					}
					if d == r.Package.Label() {
						return fmt.Errorf("package %q cannot depend on itself", d)
					}
					if !m.existing[d] {
						return fmt.Errorf("unknown dependency %q (must exist in packages.yaml)", d)
					}
					if seen[d] {
						continue
					}
					seen[d] = true
					deps = append(deps, envkit.Dependency{Name: d})
				}
				r.Package.Dependencies = deps
				return nil
			},
		},
		wizardStep{
			key:         "commands",
			title:       "Post-install shell commands (optional)",
			help:        "Type a command and press Enter to add it; press Enter on empty input to continue (Backspace removes last)",
			placeholder: "./install or git config ...",
			kind:        stepCommands,
			apply: func(val string, r *wizardResult) error {
				if !slices.Contains(r.Package.Commands, val) {
					r.Package.Commands = append(r.Package.Commands, val)
				}
				return nil
			},
		},
	)

	// Ask sudo for non-curl providers only when post-install commands were added
	// (curl already asked above because sudo also wraps curl downloads/scripts).
	if provider != "curl" {
		s := sudoStep("Run post-install commands with sudo?")
		s.showIf = func(r *wizardResult) bool { return len(r.Package.Commands) > 0 }
		steps = append(steps, s)
	}

	if m.mode == wizardModeAdd {
		steps = append(steps, wizardStep{
			key:      "install",
			title:    "Install package now?",
			help:     "Yes installs before saving to packages.yaml; No only writes the YAML entry",
			kind:     stepConfirm,
			loadBool: func(r *wizardResult) bool { return r.Install || r.Force },
			applyBool: func(v bool, r *wizardResult) {
				r.Install = v
			},
		})
	}

	return steps
}

// buildExistingInstallSteps builds the follow-up questions after selecting one
// or more existing packages of a provider in the `packages install` wizard.
func (m wizardModel) buildExistingInstallSteps(provider string) []wizardStep {
	selectedSet := make(map[string]bool, len(m.res.SelectedNames))
	for _, s := range m.res.SelectedNames {
		selectedSet[s] = true
	}
	steps := []wizardStep{
		{
			key:         "extra_tags",
			title:       "Attach tags (optional)",
			help:        "Comma-separated tags to attach and save onto selected package(s) (e.g. k8s,cli,monitoring)",
			placeholder: "tag1,tag2,tag3",
			kind:        stepText,
			load:        func(r *wizardResult) string { return strings.Join(r.ExtraTags, ",") },
			apply: func(val string, r *wizardResult) error {
				if val == "" {
					r.ExtraTags = nil
					return nil
				}
				tags, err := parseCommaTags(strings.Split(val, ","))
				if err != nil {
					return err
				}
				r.ExtraTags = tags
				return nil
			},
		},
		{
			key:         "extra_deps",
			title:       "Attach extra dependencies (optional)",
			help:        "Comma-separated existing package labels to install first and save onto selected package(s)",
			placeholder: "leave blank for none",
			kind:        stepText,
			load:        func(r *wizardResult) string { return strings.Join(r.ExtraDeps, ",") },
			apply: func(val string, r *wizardResult) error {
				if val == "" {
					r.ExtraDeps = nil
					return nil
				}
				var out []string
				seen := make(map[string]bool)
				for _, part := range strings.Split(val, ",") {
					d := strings.TrimSpace(part)
					if d == "" {
						return fmt.Errorf("dependency cannot be empty")
					}
					if !m.existing[d] {
						return fmt.Errorf("unknown dependency %q (must exist in packages.yaml)", d)
					}
					if selectedSet[d] {
						return fmt.Errorf("package %q cannot depend on itself", d)
					}
					if seen[d] {
						continue
					}
					seen[d] = true
					out = append(out, d)
				}
				r.ExtraDeps = out
				return nil
			},
		},
		{
			key:         "extra_commands",
			title:       "Run & save extra post-install commands (optional)",
			help:        "Type a command and press Enter to add it; press Enter on empty input to continue (Backspace removes last)",
			placeholder: "leave blank for none",
			kind:        stepCommands,
			apply: func(val string, r *wizardResult) error {
				if !slices.Contains(r.ExtraCommands, val) {
					r.ExtraCommands = append(r.ExtraCommands, val)
				}
				return nil
			},
		},
		{
			key:   "extra_sudo",
			title: "Run with sudo (and save sudo: true)?",
			help:  "Wraps post-install commands (and curl downloads/scripts) with sudo",
			kind:  stepConfirm,
			showIf: func(r *wizardResult) bool {
				return provider == "curl" || provider == "git" || len(r.ExtraCommands) > 0
			},
			loadBool: func(r *wizardResult) bool { return r.ExtraSudo },
			applyBool: func(v bool, r *wizardResult) {
				r.ExtraSudo = v
			},
		},
	}
	return steps
}

func versionStep(defaultVer, help string) wizardStep {
	return wizardStep{
		key:         "version",
		title:       "Version",
		help:        help,
		placeholder: defaultVer,
		kind:        stepText,
		load: func(r *wizardResult) string {
			if r.Package.Version == "" {
				return defaultVer
			}
			return r.Package.Version
		},
		apply: func(val string, r *wizardResult) error {
			if val == "" {
				r.Package.Version = defaultVer
			} else {
				r.Package.Version = val
			}
			return nil
		},
	}
}

func targetStep(help string) wizardStep {
	return wizardStep{
		key:         "target",
		title:       "Target directory (optional)",
		help:        help,
		placeholder: "/usr/local/bin",
		kind:        stepText,
		load:        func(r *wizardResult) string { return r.Package.Target },
		apply: func(val string, r *wizardResult) error {
			r.Package.Target = val
			return nil
		},
	}
}

func sudoStep(title string) wizardStep {
	return wizardStep{
		key:      "sudo",
		title:    title,
		help:     "Use ←/→ or y/n to toggle, Enter to confirm",
		kind:     stepConfirm,
		loadBool: func(r *wizardResult) bool { return r.Package.Sudo },
		applyBool: func(v bool, r *wizardResult) {
			r.Package.Sudo = v
		},
	}
}

// View renders the wizard header, active provider badge, metadata auto-fill
// note, and the current stage's interactive controls.
func (m wizardModel) View() string {
	var b strings.Builder

	header := "envkit packages add wizard"
	if m.mode == wizardModeInstall {
		header = "envkit packages install wizard"
	}
	b.WriteString(wizTitleStyle.Render(header))
	if m.res.Package.Provider != "" && m.stage != stageProvider {
		b.WriteString("  " + wizBadgeStyle.Render("provider: "+m.res.Package.Provider))
	}
	if m.metaNote != "" && m.stage == stageForm {
		b.WriteString("  " + wizSelectedStyle.Render("✓ "+m.metaNote))
	}
	b.WriteString("\n")

	switch m.stage {
	case stageProvider:
		b.WriteString(wizSubtitleStyle.Render("Select a provider:"))
		b.WriteString("\n\n")
		for i, opt := range wizardProviders {
			cursor := "  "
			name := fmt.Sprintf("%-9s", opt.name)
			if i == m.provCursor {
				cursor = wizSelectedStyle.Render("> ")
				name = wizSelectedStyle.Render(name)
			}
			countNote := ""
			if m.mode == wizardModeInstall {
				if n := m.provCount[opt.name]; n > 0 {
					countNote = fmt.Sprintf(" (%d in manifest)", n)
				}
			}
			b.WriteString(
				fmt.Sprintf(
					"%s%s %s%s\n",
					cursor,
					name,
					wizHelpStyle.Render(opt.desc),
					wizHelpStyle.Render(countNote),
				),
			)
		}
		b.WriteString("\n")
		b.WriteString(wizHelpStyle.Render("↑/↓ or j/k: move • Enter: select • Esc/Ctrl+C: cancel"))

	case stageInstallChoice:
		b.WriteString(
			wizSubtitleStyle.Render(
				fmt.Sprintf("What would you like to do for %s?", m.res.Package.Provider),
			),
		)
		b.WriteString("\n\n")
		choices := []string{
			fmt.Sprintf(
				"Install existing %s package(s) from packages.yaml (%d available)",
				m.res.Package.Provider,
				len(m.provPkgs),
			),
			fmt.Sprintf("Add & install a new %s package", m.res.Package.Provider),
		}
		for i, c := range choices {
			cursor := "  "
			line := c
			if i == m.choiceCursor {
				cursor = wizSelectedStyle.Render("> ")
				line = wizSelectedStyle.Render(c)
			}
			b.WriteString(fmt.Sprintf("%s%s\n", cursor, line))
		}
		b.WriteString("\n")
		b.WriteString(wizHelpStyle.Render("↑/↓: move • Enter: continue • Esc: back • Ctrl+C: cancel"))

	case stageSelectPackages:
		b.WriteString(
			wizSubtitleStyle.Render(
				fmt.Sprintf("Select %s package(s) to install:", m.res.Package.Provider),
			),
		)
		b.WriteString("\n\n")
		for i, p := range m.provPkgs {
			cursor := "  "
			check := "[ ]"
			if m.selectedPkgs[i] {
				check = wizSelectedStyle.Render("[x]")
			}
			label := p.Label()
			if i == m.pkgCursor {
				cursor = wizSelectedStyle.Render("> ")
				label = wizSelectedStyle.Render(label)
			}
			desc := ""
			if p.Description != "" {
				desc = "  " + wizHelpStyle.Render(p.Description)
			}
			b.WriteString(fmt.Sprintf("%s%s %s%s\n", cursor, check, label, desc))
		}
		if m.errMsg != "" {
			b.WriteString("\n" + wizErrStyle.Render("✗ "+m.errMsg) + "\n")
		}
		b.WriteString("\n")
		b.WriteString(
			wizHelpStyle.Render(
				"↑/↓: move • Space: toggle • a: toggle all • Enter: continue • Esc: back • Ctrl+C: cancel",
			),
		)

	case stageForm:
		step := m.currentStep()
		if trail := m.answeredStepsView(); trail != "" {
			b.WriteString(trail)
			b.WriteString("\n")
		}
		visiblePos, visibleTotal := m.visibleStepProgress()
		b.WriteString(wizHelpStyle.Render(fmt.Sprintf("Step %d/%d", visiblePos, visibleTotal)))
		b.WriteString("\n")
		b.WriteString(wizSubtitleStyle.Render(step.title))
		b.WriteString("\n")
		if step.help != "" {
			b.WriteString(wizHelpStyle.Render(step.help))
			b.WriteString("\n")
		}
		b.WriteString("\n")

		switch step.kind {
		case stepConfirm:
			yes, no := "  Yes  ", "  No  "
			if m.boolVal {
				yes = wizSelectedStyle.Render("[ Yes ]")
			} else {
				no = wizSelectedStyle.Render("[ No ]")
			}
			b.WriteString(fmt.Sprintf("%s   %s\n", yes, no))
		case stepChoice:
			parts := make([]string, len(step.options))
			for i, opt := range step.options {
				if i == m.choiceVal {
					parts[i] = wizSelectedStyle.Render("[ " + opt + " ]")
				} else {
					parts[i] = "  " + opt + "  "
				}
			}
			b.WriteString(strings.Join(parts, "   ") + "\n")
		case stepCommands:
			cmds := m.res.Package.Commands
			if !m.res.IsNewPackage {
				cmds = m.res.ExtraCommands
			}
			if len(cmds) > 0 {
				for i, c := range cmds {
					b.WriteString(fmt.Sprintf("  %d. %s\n", i+1, c))
				}
				b.WriteString("\n")
			}
			b.WriteString(m.input.View() + "\n")
		default:
			b.WriteString(m.input.View() + "\n")
		}

		if m.errMsg != "" {
			b.WriteString("\n" + wizErrStyle.Render("✗ "+m.errMsg) + "\n")
		}
		b.WriteString("\n")
		b.WriteString(wizHelpStyle.Render("Enter: next • Esc/Shift+Tab: back • Ctrl+C: cancel"))

	case stageConfirm:
		b.WriteString(wizSubtitleStyle.Render("Review & confirm:"))
		b.WriteString("\n\n")
		b.WriteString(wizBoxStyle.Render(m.summaryText()))
		b.WriteString("\n")
		hasTags := (m.res.IsNewPackage && len(m.res.Package.Tags) > 0) ||
			(!m.res.IsNewPackage && len(m.res.ExtraTags) > 0)
		if !hasTags {
			b.WriteString(wizHelpStyle.Render("No tags set — press t to add tags.") + "\n")
		}
		b.WriteString("\n")
		okBtn, cancelBtn := "  Confirm  ", "  Cancel  "
		if m.confirmOK {
			okBtn = wizSelectedStyle.Render("[ Confirm ]")
		} else {
			cancelBtn = wizErrStyle.Render("[ Cancel ]")
		}
		b.WriteString(fmt.Sprintf("%s   %s\n\n", okBtn, cancelBtn))
		b.WriteString(
			wizHelpStyle.Render(
				"←/→ or y/n: toggle • t: edit tags • Enter: submit • Esc: back • Ctrl+C: cancel",
			),
		)
	}

	return b.String() + "\n"
}

func (m wizardModel) visibleStepProgress() (int, int) {
	pos, total := 0, 0
	for i, s := range m.steps {
		if s.showIf != nil && !s.showIf(&m.res) {
			continue
		}
		total++
		if i <= m.stepIdx {
			pos++
		}
	}
	if pos == 0 && total > 0 {
		pos = 1
	}
	return pos, total
}

// stripPasteNewlines removes CR/LF characters from pasted rune batches so
// copying text with a trailing newline never auto-submits or skips steps.
func stripPasteNewlines(msg tea.KeyMsg) tea.KeyMsg {
	s := strings.ReplaceAll(string(msg.Runes), "\r\n", " ")
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.TrimRight(s, " ")
	msg.Runes = []rune(s)
	return msg
}

// answeredStepsView renders a compact dim breadcrumb of previously answered
// steps so skipped optional steps (such as tags) are immediately visible.
func (m wizardModel) answeredStepsView() string {
	var b strings.Builder
	for i := 0; i < m.stepIdx && i < len(m.steps); i++ {
		s := m.steps[i]
		if s.showIf != nil && !s.showIf(&m.res) {
			continue
		}
		var val string
		switch s.kind {
		case stepConfirm:
			if s.loadBool != nil && s.loadBool(&m.res) {
				val = "Yes"
			} else {
				val = "No"
			}
		case stepChoice:
			idx := 0
			if s.loadChoice != nil {
				idx = s.loadChoice(&m.res)
			}
			if idx >= 0 && idx < len(s.options) {
				val = s.options[idx]
			}
		case stepCommands:
			cmds := m.res.Package.Commands
			if !m.res.IsNewPackage {
				cmds = m.res.ExtraCommands
			}
			if len(cmds) > 0 {
				val = fmt.Sprintf("%d command(s)", len(cmds))
			}
		default:
			if s.load != nil {
				val = s.load(&m.res)
			}
			if s.key == "executable" && val == "" && m.res.Package.Executable != "" {
				val = m.res.Package.Executable
			}
		}
		if val == "" {
			b.WriteString(wizHelpStyle.Render(fmt.Sprintf("  · %s: (skipped)", s.key)) + "\n")
		} else {
			b.WriteString(wizHelpStyle.Render(fmt.Sprintf("  ✓ %s: %s", s.key, val)) + "\n")
		}
	}
	return b.String()
}

// summaryText formats the review preview shown on stageConfirm: marshaled YAML
// with normalized Executable and uvx Package defaults for new packages, or a
// plain-text action summary for existing-package installs.
func (m wizardModel) summaryText() string {
	if m.res.IsNewPackage {
		p := m.res.Package
		if p.Executable == "" {
			p.Executable = p.Name
		}
		if p.Provider == "uvx" && p.Package == "" {
			p.Package = p.Name
		}
		data, err := yaml.Marshal(p)
		if err != nil {
			return fmt.Sprintf("%+v", p)
		}
		action := "Add to packages.yaml"
		if m.res.Force {
			action = "Install & upsert in packages.yaml (--force)"
		} else if m.res.Install {
			action = "Install & add to packages.yaml"
		}
		return fmt.Sprintf("Action: %s\n\n%s", action, strings.TrimSpace(string(data)))
	}

	var b strings.Builder
	fmt.Fprintf(
		&b,
		"Action: Install %d existing %s package(s)\n",
		len(m.res.SelectedNames),
		m.res.Package.Provider,
	)
	fmt.Fprintf(&b, "Packages: %s", strings.Join(m.res.SelectedNames, ", "))
	if len(m.res.ExtraTags) > 0 {
		fmt.Fprintf(&b, "\nTags: %s", strings.Join(m.res.ExtraTags, ", "))
	}
	if len(m.res.ExtraDeps) > 0 {
		fmt.Fprintf(&b, "\nDependencies: %s", strings.Join(m.res.ExtraDeps, ", "))
	}
	if len(m.res.ExtraCommands) > 0 {
		fmt.Fprintf(&b, "\nCommands:\n")
		for _, c := range m.res.ExtraCommands {
			fmt.Fprintf(&b, "  - %s\n", c)
		}
	}
	if m.res.ExtraSudo {
		fmt.Fprintf(&b, "\nSudo: true")
	}
	return strings.TrimSpace(b.String())
}

// hasLocalFlags reports whether any flag defined directly on cmd (excluding
// inherited persistent flags such as --config, --dry-run, and --workers) was
// explicitly passed on the command line.
//
// Purpose: lets subcommands like `packages add` and `packages uninstall` open
// their interactive TUI only when invoked without local flags, even if global
// persistent flags like `--config` or `--dry-run` were supplied.
//
// Arguments:
//   - cmd: executed Cobra command; must be non-nil.
//
// Returns true if at least one non-inherited flag on cmd was set.
//
// Example:
//
//	if len(args) == 0 && !hasLocalFlags(cmd) {
//		return runInteractive(cmd, opts)
//	}
func hasLocalFlags(cmd *cobra.Command) bool {
	changed := false
	cmd.Flags().Visit(func(f *pflag.Flag) {
		if cmd.InheritedFlags().Lookup(f.Name) == nil {
			changed = true
		}
	})
	return changed
}

// maybeFetchMetadataCmd returns an asynchronous [tea.Cmd] that fetches
// description, docs, and Homebrew cask metadata via [metadataFetcher] after a
// step that updates the package's lookup identifier ("name", "url", "tap", or
// "package").
//
// Arguments:
//   - completedStepKey: key of the [wizardStep] just applied.
//
// Returns nil when m.fetchMeta is false, m.res.IsNewPackage is false,
// completedStepKey does not affect the lookup key, or [metadataLookupKey] is
// empty; otherwise returns a [tea.Cmd] emitting [metadataFetchedMsg] (or nil on
// fetch error).
//
// Example:
//
//	fetchCmd := m.maybeFetchMetadataCmd(step.key)
func (m wizardModel) maybeFetchMetadataCmd(completedStepKey string) tea.Cmd {
	if !m.fetchMeta || !m.res.IsNewPackage {
		return nil
	}
	// Only steps that change the lookup identifier trigger a fetch.
	switch completedStepKey {
	case "name", "url", "tap", "package":
	default:
		return nil
	}
	prov := m.res.Package.Provider
	key, tap := metadataLookupKey(m.res.Package)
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

// runWizard launches the interactive Bubble Tea wizard on cmd's stdin and
// stdout streams with paste-newline protection (pasteGuard) and asynchronous
// metadata autofill (fetchMeta) enabled.
//
// Arguments:
//   - cmd: Cobra command supplying InOrStdin and OutOrStdout; must be non-nil.
//   - mode: [wizardModeAdd] or [wizardModeInstall].
//   - cfg: loaded manifest passed to [newWizardModel]; must be non-nil.
//   - initial: initial [wizardResult] seed.
//
// Returns the completed [wizardResult], or [ErrWizardCancelled] if the user
// aborted before confirming, or any error from [tea.Program.Run].
//
// Example:
//
//	res, err := runWizard(cmd, wizardModeAdd, cfg, wizardResult{IsNewPackage: true})
func runWizard(
	cmd *cobra.Command,
	mode wizardMode,
	cfg *envkit.Config,
	initial wizardResult,
) (wizardResult, error) {
	model := newWizardModel(mode, cfg, initial)
	model.pasteGuard = true
	model.fetchMeta = true
	prog := tea.NewProgram(model, tea.WithInput(cmd.InOrStdin()), tea.WithOutput(cmd.OutOrStdout()))
	finalModel, err := prog.Run()
	if err != nil {
		return wizardResult{}, err
	}
	fm, ok := finalModel.(wizardModel)
	if !ok || fm.cancelled || !fm.done {
		return wizardResult{}, ErrWizardCancelled
	}
	return fm.res, nil
}

// parseCommaTags trims whitespace, rejects empty entries, and deduplicates tag
// strings case-insensitively while preserving the first-seen casing and order.
//
// Purpose: enforces consistent tag normalization across `packages add --tags`,
// `packages install --tags`, and the interactive wizard.
//
// Arguments:
//   - raw: tag strings (already split on commas by pflag or [strings.Split]).
//
// Returns the cleaned tag slice, or an error (`"tag cannot be empty"`) if any
// element is empty after trimming.
//
// Examples:
//
//	tags, err := parseCommaTags([]string{"cli", "DEV", "dev"}) // []string{"cli", "DEV"}, nil
//	_, err = parseCommaTags([]string{"cli", " "})             // error: tag cannot be empty
func parseCommaTags(raw []string) ([]string, error) {
	var out []string
	seen := make(map[string]bool, len(raw))
	for _, t := range raw {
		t = strings.TrimSpace(t)
		if t == "" {
			return nil, fmt.Errorf("tag cannot be empty")
		}
		key := strings.ToLower(t)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, t)
	}
	return out, nil
}
