// File browse.go implements the `envkit packages browse` subcommand and its
// full-screen interactive Bubble Tea TUI dashboard.
//
// Purpose: provides an interactive terminal workspace to search, inspect,
// install, upgrade, add, edit, uninstall, and open docs for packages declared
// in packages.yaml without memorizing CLI flags.
//
// Value: streams concurrent status and version refreshes with live progress,
// lazily probes Tier 2 binary versions on cursor hover, pre-authenticates sudo
// cleanly outside the TUI, supports two-stage Ctrl+C action cancellation, and
// embeds the add wizard as an ANSI-aware modal overlay.
//
// Impact: registered on `envkit packages` by [NewCmd]; executes provider install,
// upgrade, and uninstall commands and mutates opts.File on add, edit, or when
// the user confirms removing an uninstalled package from the manifest.

package packages

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/mateothegreat/envkit/envkit"
	"github.com/mateothegreat/envkit/envkit/packages"
	"github.com/mateothegreat/envkit/envkit/providers"
	"github.com/spf13/cobra"
)

// newBrowseCmd builds the `packages browse` subcommand (alias `b`), launching
// [runBrowse] to open the interactive Bubble Tea package dashboard.
//
// Arguments:
//   - opts: shared root CLI options providing File, DryRun, and Workers; must
//     be non-nil.
//
// Returns a configured [*cobra.Command].
//
// Example:
//
//	cmd := newBrowseCmd(opts)
//	err := cmd.Execute()
func newBrowseCmd(opts *Options) *cobra.Command {
	return &cobra.Command{
		Use:     "browse",
		Aliases: []string{"b"},
		Short:   "Interactive TUI dashboard for browsing and managing packages",
		RunE: func(cmd *cobra.Command, args []string) error {
			return runBrowse(cmd, opts)
		},
	}
}

// runBrowse loads and validates opts.File and runs the alt-screen Bubble Tea
// dashboard in a loop so interactive package edits (`e`) can run outside the
// alt-screen via [editPackageInteractive] and then return to a freshly reloaded
// dashboard.
//
// Why it exists: [editPackageInteractive] runs its own Bubble Tea program on
// the primary screen; exiting alt-screen cleanly and looping back reloads any
// saved YAML changes into a fresh [browseModel].
//
// Arguments:
//   - cmd: Cobra command supplying stdin and stdout streams; must be non-nil.
//   - opts: shared root CLI options; must be non-nil.
//
// Returns nil on normal quit (or when an edit is cancelled via
// [ErrWizardCancelled]), or an error on manifest load/validation, TUI runtime,
// or non-cancel edit failures.
//
// Example:
//
//	if err := runBrowse(cmd, opts); err != nil {
//		return err
//	}
func runBrowse(cmd *cobra.Command, opts *Options) error {
	for {
		cfg, err := envkit.Load(opts.File)
		if err != nil {
			return err
		}
		if err := cfg.Validate(providers.All()); err != nil {
			return fmt.Errorf("%s: %w", opts.File, err)
		}
		model := newBrowseModel(cmd, opts, cfg)
		prog := tea.NewProgram(
			model,
			tea.WithAltScreen(),
			tea.WithInput(cmd.InOrStdin()),
			tea.WithOutput(cmd.OutOrStdout()),
		)
		finalModel, err := prog.Run()
		if err != nil {
			return err
		}
		fm, ok := finalModel.(browseModel)
		if !ok || fm.pendingEdit == nil {
			return nil
		}
		// Run interactive editor outside alt-screen, then return to browse!
		if _, editErr := editPackageInteractive(
			cmd,
			opts,
			cfg,
			*fm.pendingEdit,
		); editErr != nil &&
			!errors.Is(editErr, ErrWizardCancelled) {
			return editErr
		}
	}
}

// browseStartLoadMsg asks Update to start a fresh streaming status load.
type browseStartLoadMsg struct{}

// browseStatusItemMsg reports one freshly checked package during a refresh.
type browseStatusItemMsg struct {
	gen   int
	res   envkit.StatusResult
	done  int
	total int
}

// browseStatusPhaseMsg reports that all packages are checked and installed
// versions are now being resolved.
type browseStatusPhaseMsg struct {
	gen int
}

// browseStatusLoadedMsg carries the complete result of one refresh.
type browseStatusLoadedMsg struct {
	gen      int
	statuses map[string]envkit.StatusResult
	versions map[string]string
}

// browseVersionLoadedMsg carries the result of a lazy Tier 2 version probe
// started by [browseModel.maybeProbeCurrentCmd].
type browseVersionLoadedMsg struct {
	label   string
	version string
}

// browseSudoDoneMsg reports completion of the interactive `sudo -v`
// [tea.ExecProcess] launched by [browseModel.triggerPkgAction].
type browseSudoDoneMsg struct {
	action string
	pkg    packages.Package
	force  bool
	err    error
}

// browseActionDoneMsg reports completion of an asynchronous install, upgrade,
// or uninstall executed by [browseModel.runPkgActionCmd].
type browseActionDoneMsg struct {
	action string
	pkg    string
	pkgObj packages.Package
	// outcome is the per-package status reported by the Manager, such as
	// "upgraded", "not installed" or "already installed".
	outcome string
	// fromVer and toVer are the installed versions before and after an
	// upgrade, when detected.
	fromVer string
	toVer   string
	err     error
}

// browseFilterMode selects which installation states appear in the browse list.
// [browseModel.updateKey] cycles modes with `(m.filterMode + 1) % 3`, so adding
// a mode requires updating that modulus.
type browseFilterMode int

const (
	browseFilterAll browseFilterMode = iota
	browseFilterInstalled
	browseFilterMissing
)

// browseHelpText is the single-line keybinding legend rendered at the bottom of
// [browseModel.View].
const browseHelpText = "↑/↓: move • /: filter • f: all/installed/missing • a: add • i: install • u: upgrade • e: edit • d: uninstall • o: open docs • r: refresh • q: quit"

var (
	browseExecStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("2"))
	browseVersionStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("3"))
	browseTagsStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("245"))
)

// browseModel is the Bubble Tea state machine powering `envkit packages browse`.
//
// It owns the current manifest snapshot, filtered index slice, streaming status
// refresh state (gated by statusGen so superseded refreshes are ignored),
// per-package lazy version probe tracking (probed), active single-package
// action cancellation (actionCancel / cancelling), delete confirmation state,
// pending external edit handoff (pendingEdit), and an optional modal add wizard
// overlay (wizard). Zero value is not usable; construct via [newBrowseModel].
type browseModel struct {
	cmd           *cobra.Command
	opts          *Options
	cfg           *envkit.Config
	pkgs          []packages.Package
	statuses      map[string]envkit.StatusResult
	versions      map[string]string
	probed        map[string]bool
	filtered      []int
	cursor        int
	filterInput   textinput.Model
	filtering     bool
	filterMode    browseFilterMode
	loading       bool
	busy          bool
	busyMsg       string
	notice        string
	noticeIsErr   bool
	confirmDelete bool
	// pendingYAMLRemove holds the package name after an uninstall finishes,
	// until the user answers whether to also remove it from packages.yaml.
	pendingYAMLRemove string
	spin              spinner.Model
	width             int
	height            int
	pendingEdit       *packages.Package

	// Streaming refresh state. statusGen identifies the current refresh so
	// messages from a superseded refresh are dropped.
	statusGen      int
	statusCh       chan tea.Msg
	statusCancel   context.CancelFunc
	statusDone     int
	statusTotal    int
	statusCurrent  string
	statusVersions bool

	// actionCancel stops the running install, upgrade or uninstall.
	actionCancel context.CancelFunc
	cancelling   bool

	// wizard is the add-package dialog shown on top of the list, when open.
	wizard *wizardModel
}

// newBrowseModel constructs an initialized [browseModel] with a 100x28 default
// viewport, loading=true, empty status/version/probed maps, and initial
// filtered indices populated from cfg.Packages.
func newBrowseModel(cmd *cobra.Command, opts *Options, cfg *envkit.Config) browseModel {
	fi := textinput.New()
	fi.Placeholder = "type to filter by name, provider, tag, description..."
	fi.Width = 48

	sp := spinner.New()
	sp.Spinner = spinner.Dot
	sp.Style = lipgloss.NewStyle().Foreground(lipgloss.Color("63"))

	m := browseModel{
		cmd:         cmd,
		opts:        opts,
		cfg:         cfg,
		pkgs:        cfg.Packages,
		statuses:    make(map[string]envkit.StatusResult),
		versions:    make(map[string]string),
		probed:      make(map[string]bool),
		filterInput: fi,
		loading:     true,
		spin:        sp,
		width:       100,
		height:      28,
	}
	m.rebuildFilter()
	return m
}

func (m browseModel) Init() tea.Cmd {
	return tea.Batch(m.spin.Tick, func() tea.Msg { return browseStartLoadMsg{} })
}

// newManager constructs a fresh [envkit.Manager] without memoized provider
// caches so each refresh or probe observes live host state.
func (m browseModel) newManager() *packages.Manager {
	return &envkit.Manager{
		Runner:      envkit.ExecRunner{},
		Workers:     m.opts.Workers,
		InstallPath: m.cfg.InstallPath,
		Providers:   providers.All(),
	}
}

// startStatusLoad begins a fresh, uncached status check of every package in
// m.pkgs and streams one [browseStatusItemMsg] per package, followed by
// [browseStatusPhaseMsg] and [browseStatusLoadedMsg], so the view displays live
// progress.
//
// Any refresh already in flight is cancelled via m.statusCancel, and m.statusGen
// is incremented so messages from a superseded refresh are ignored. The stream
// channel is buffered to total+2 so background goroutines never block even if
// the Bubble Tea program exits early. Worker concurrency defaults to 8 when
// m.opts.Workers <= 0, and the overall refresh is bounded by a 2-minute timeout.
//
// Returns a batched [tea.Cmd] ticking the spinner and awaiting the first stream
// message.
//
// Example:
//
//	cmd := m.startStatusLoad()
func (m *browseModel) startStatusLoad() tea.Cmd {
	if m.statusCancel != nil {
		m.statusCancel()
	}
	m.statusGen++
	gen := m.statusGen
	pkgs := slices.Clone(m.pkgs)
	total := len(pkgs)
	// A new Manager per refresh means no memoized results are reused.
	mgr := m.newManager()
	workers := m.opts.Workers
	if workers <= 0 {
		workers = 8
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	// Every message fits in the buffer, so senders never block even when the
	// model stops listening.
	ch := make(chan tea.Msg, total+2)
	m.statusCancel = cancel
	m.statusCh = ch
	m.loading = true
	m.statusDone = 0
	m.statusTotal = total
	m.statusCurrent = ""
	m.statusVersions = false

	go func() {
		defer cancel()
		defer close(ch)
		var (
			mu        sync.Mutex
			wg        sync.WaitGroup
			done      int
			byLabel   = make(map[string]envkit.StatusResult, total)
			installed []packages.Package
		)
		sem := make(chan struct{}, workers)
		for _, p := range pkgs {
			wg.Add(1)
			sem <- struct{}{}
			go func() {
				defer wg.Done()
				defer func() { <-sem }()
				res := envkit.StatusResult{Package: p}
				if out := mgr.Status(ctx, []packages.Package{p}); len(out) == 1 {
					res = out[0]
				}
				mu.Lock()
				defer mu.Unlock()
				done++
				byLabel[p.Label()] = res
				if res.Installed {
					installed = append(installed, p)
				}
				ch <- browseStatusItemMsg{gen: gen, res: res, done: done, total: total}
			}()
		}
		wg.Wait()
		ch <- browseStatusPhaseMsg{gen: gen}
		versions := mgr.InstalledVersions(ctx, installed)
		ch <- browseStatusLoadedMsg{gen: gen, statuses: byLabel, versions: versions}
	}()

	return tea.Batch(m.spin.Tick, waitStatusCmd(ch))
}

// waitStatusCmd returns a command that delivers the next refresh message.
func waitStatusCmd(ch <-chan tea.Msg) tea.Cmd {
	return func() tea.Msg {
		msg, ok := <-ch
		if !ok {
			return nil
		}
		return msg
	}
}

// maybeProbeCurrentCmd starts an asynchronous Tier 2 version probe
// ([envkit.Manager.ResolveVersion] with a 5-second timeout) for the currently
// highlighted package when it is installed, has no resolved version yet, and
// has not already been probed since the last refresh.
//
// Why it exists: batch [envkit.Manager.InstalledVersions] skips providers
// without [envkit.VersionProvider] (such as standalone github/curl binaries);
// probing lazily on cursor movement avoids spawning subprocesses for every row.
//
// Marks m.probed[label] = true immediately so repeated cursor visits do not
// re-probe until the next full status refresh clears m.probed. Returns nil when
// no probe is needed, or a [tea.Cmd] emitting [browseVersionLoadedMsg].
//
// Example:
//
//	return m, m.maybeProbeCurrentCmd()
func (m *browseModel) maybeProbeCurrentCmd() tea.Cmd {
	p, ok := m.currentPackage()
	if !ok {
		return nil
	}
	label := p.Label()
	st, ok := m.statuses[label]
	if !ok || !st.Installed {
		return nil
	}
	if m.versions[label] != "" || m.probed[label] {
		return nil
	}
	m.probed[label] = true
	mgr := m.newManager()
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		v := mgr.ResolveVersion(ctx, p)
		return browseVersionLoadedMsg{label: label, version: v}
	}
}

// triggerPkgAction initiates an install, upgrade, or uninstall for p, first
// suspending the TUI via [tea.ExecProcess] to run `sudo -v` when opts.DryRun is
// false, any target package (including install dependencies) needs sudo, and
// [sudoNeedsPromptFn] reports that cached sudo credentials are unavailable.
//
// Arguments:
//   - actionName: "install", "upgrade", or "uninstall".
//   - p: target package entry.
//   - force: when true, sets [envkit.Manager.Force] for p.Label().
//
// Returns a [tea.Cmd] emitting [browseSudoDoneMsg] when sudo prompting is
// required, or directly starts [browseModel.startPkgAction].
//
// Example:
//
//	return m, m.triggerPkgAction("install", p, false)
func (m *browseModel) triggerPkgAction(actionName string, p packages.Package, force bool) tea.Cmd {
	targets := []packages.Package{p}
	if actionName == "install" && m.cfg != nil {
		if withDeps, err := m.cfg.SelectWithDeps([]string{p.Label()}); err == nil {
			targets = withDeps
		}
	}
	if !m.opts.DryRun && anyNeedsSudo(targets) && sudoNeedsPromptFn(context.Background()) {
		c := exec.Command("sudo", "-v")
		return tea.ExecProcess(c, func(err error) tea.Msg {
			return browseSudoDoneMsg{action: actionName, pkg: p, force: force, err: err}
		})
	}
	return m.startPkgAction(actionName, p, force)
}

// startPkgAction enters busy state, formats the spinner message (including the
// current version when upgrading), creates a cancellable context stored in
// m.actionCancel, and returns the spinner + [browseModel.runPkgActionCmd] batch.
func (m *browseModel) startPkgAction(actionName string, p packages.Package, force bool) tea.Cmd {
	m.busy = true
	m.busyMsg = actionGerund(actionName) + " " + p.Label() + "..."
	if v := m.versions[p.Label()]; actionName == "upgrade" && v != "" {
		m.busyMsg = fmt.Sprintf("upgrading %s (current %s), checking for latest...", p.Label(), v)
	}
	m.notice = ""
	m.noticeIsErr = false
	ctx, cancel := context.WithCancel(context.Background())
	m.actionCancel = cancel
	m.cancelling = false
	return tea.Batch(m.spin.Tick, m.runPkgActionCmd(ctx, actionName, p, force))
}

func actionGerund(actionName string) string {
	switch actionName {
	case "install":
		return "installing"
	case "upgrade":
		return "upgrading"
	case "uninstall":
		return "uninstalling"
	default:
		return "running"
	}
}

// runPkgActionCmd returns a [tea.Cmd] that executes install, upgrade, or
// uninstall for p on a fresh [envkit.Manager] and emits [browseActionDoneMsg].
//
// For "install", transitive dependencies are resolved via
// [envkit.Config.SelectWithDeps]. An [envkit.Manager.OnProgress] hook captures
// the final per-package status outcome, FromVersion, and ToVersion for p.
//
// Arguments:
//   - ctx: cancellable context created by [browseModel.startPkgAction].
//   - actionName: "install", "upgrade", or "uninstall".
//   - p: target package entry.
//   - force: when true, forces re-execution via [envkit.Manager.Force].
//
// Returns a [tea.Cmd] producing [browseActionDoneMsg] with any error from
// dependency selection or the manager action.
//
// Example:
//
//	cmd := m.runPkgActionCmd(ctx, "upgrade", p, false)
func (m browseModel) runPkgActionCmd(
	ctx context.Context,
	actionName string,
	p packages.Package,
	force bool,
) tea.Cmd {
	opts := m.opts
	cfg := m.cfg
	return func() tea.Msg {
		label := p.Label()
		outcome, fromVer, toVer := "", "", ""
		mgr := &envkit.Manager{
			Runner:      envkit.ExecRunner{},
			DryRun:      opts.DryRun,
			Workers:     opts.Workers,
			InstallPath: cfg.InstallPath,
			Providers:   providers.All(),
			// The Manager serializes OnProgress calls, and outcome is read
			// only after the action returns.
			OnProgress: func(ev envkit.ProgressEvent) {
				if ev.Phase == "done" && ev.Package.Label() == label {
					outcome = ev.Status
					fromVer, toVer = ev.FromVersion, ev.ToVersion
				}
			},
		}
		if force {
			mgr.Force = map[string]bool{label: true}
		}
		var err error
		switch actionName {
		case "install":
			pkgs, selErr := cfg.SelectWithDeps([]string{label})
			if selErr != nil {
				err = selErr
			} else {
				err = mgr.Install(ctx, pkgs)
			}
		case "upgrade":
			err = mgr.Upgrade(ctx, []packages.Package{p})
		case "uninstall":
			err = mgr.Uninstall(ctx, []packages.Package{p})
		}
		return browseActionDoneMsg{
			action:  actionName,
			pkg:     label,
			pkgObj:  p,
			outcome: outcome,
			fromVer: fromVer,
			toVer:   toVer,
			err:     err,
		}
	}
}

// rebuildFilter recomputes m.filtered from m.filterInput (matching either
// [packages.Package.MatchesQuery] or [fuzzyMatch] on the label) and m.filterMode
// (filtering only packages whose status is already known), then clamps m.cursor.
func (m *browseModel) rebuildFilter() {
	q := strings.TrimSpace(m.filterInput.Value())
	m.filtered = m.filtered[:0]
	for i, p := range m.pkgs {
		if q != "" && !p.MatchesQuery(q) && !fuzzyMatch(q, p.Label()) {
			continue
		}
		if st, ok := m.statuses[p.Label()]; ok {
			if m.filterMode == browseFilterInstalled && !st.Installed {
				continue
			}
			if m.filterMode == browseFilterMissing && st.Installed {
				continue
			}
		}
		m.filtered = append(m.filtered, i)
	}
	if m.cursor >= len(m.filtered) {
		m.cursor = max(0, len(m.filtered)-1)
	}
}

func (m browseModel) currentPackage() (packages.Package, bool) {
	if m.cursor < 0 || m.cursor >= len(m.filtered) {
		return packages.Package{}, false
	}
	return m.pkgs[m.filtered[m.cursor]], true
}

// reloadConfig re-reads opts.File into m.cfg and m.pkgs after an in-TUI
// mutation and refreshes m.filtered; load errors are silently ignored.
func (m *browseModel) reloadConfig() {
	cfg, err := envkit.Load(m.opts.File)
	if err != nil {
		return
	}
	m.cfg = cfg
	m.pkgs = cfg.Packages
	m.rebuildFilter()
}

// selectLabel moves the cursor to the package named label when it is visible.
func (m *browseModel) selectLabel(label string) {
	for pos, idx := range m.filtered {
		if m.pkgs[idx].Label() == label {
			m.cursor = pos
			return
		}
	}
}

// openAddWizard shows the add-package wizard as a dialog over the list.
func (m *browseModel) openAddWizard() tea.Cmd {
	wm := newWizardModel(wizardModeAdd, m.cfg, wizardResult{IsNewPackage: true})
	wm.pasteGuard = true
	wm.fetchMeta = true
	m.wizard = &wm
	m.notice = ""
	m.noticeIsErr = false
	return wm.Init()
}

// updateWizard forwards msg to the open add dialog and applies its result
// once the wizard finishes. The wizard's own tea.Quit is swallowed so closing
// the dialog returns to the list.
func (m browseModel) updateWizard(msg tea.Msg) (tea.Model, tea.Cmd) {
	next, cmd := m.wizard.Update(msg)
	wm, ok := next.(wizardModel)
	if !ok {
		m.wizard = nil
		return m, nil
	}
	switch {
	case wm.cancelled:
		m.wizard = nil
		m.notice = "add cancelled"
		m.noticeIsErr = false
		return m, nil
	case wm.done:
		m.wizard = nil
		return m.applyAdd(wm.res)
	}
	m.wizard = &wm
	return m, cmd
}

// applyAdd persists a completed add-wizard [wizardResult] to opts.File, reloads
// the manifest, moves the cursor to the new package, and starts either an
// installation (when res.Install or res.Force is set) or a status refresh.
//
// Impact: when res.Force is true, validates p with Dependencies cleared and
// writes directly via [envkit.UpsertPackage] before triggering install; when
// res.Force is false, delegates to [executeAdd] with discarded streams. Under
// opts.DryRun, sets a dry-run notice without modifying opts.File.
//
// Arguments:
//   - res: wizard outcome collected by the modal add dialog.
//
// Returns the updated [browseModel] and any follow-up [tea.Cmd].
//
// Example:
//
//	return m.applyAdd(wm.res)
func (m browseModel) applyAdd(res wizardResult) (tea.Model, tea.Cmd) {
	p := res.Package
	if p.Executable == "" {
		p.Executable = p.Name
	}
	quiet := &cobra.Command{}
	quiet.SetOut(io.Discard)
	quiet.SetErr(io.Discard)

	var err error
	if res.Force {
		only := p
		only.Dependencies = nil
		err = (&envkit.Config{Packages: []packages.Package{only}}).Validate(providers.All())
		if err == nil && !m.opts.DryRun {
			err = envkit.UpsertPackage(m.opts.File, p)
		}
	} else {
		err = executeAdd(quiet, m.opts, p, false, false)
	}
	if err != nil {
		m.notice = fmt.Sprintf("add %s failed: %v", p.Label(), err)
		m.noticeIsErr = true
		return m, nil
	}
	if m.opts.DryRun {
		m.notice = fmt.Sprintf("[dry-run] would add %s to %s", p.Label(), m.opts.File)
		m.noticeIsErr = false
		return m, nil
	}

	m.reloadConfig()
	m.selectLabel(p.Label())
	m.notice = fmt.Sprintf("added %s to %s", p.Label(), m.opts.File)
	m.noticeIsErr = false
	if res.Install || res.Force {
		// Use the entry as written so defaults applied on save are kept.
		for _, saved := range m.pkgs {
			if saved.Label() == p.Label() {
				p = saved
				break
			}
		}
		return m, m.triggerPkgAction("install", p, res.Force)
	}
	return m, m.startStatusLoad()
}

// Update handles Bubble Tea messages for [browseModel]: window resizes, spinner
// ticks, generation-gated streaming status refresh events, lazy version probes,
// sudo auth completion, action completion/cancellation, and routing of key and
// residual input events to the modal add wizard or filter input.
//
// Arguments:
//   - msg: incoming [tea.Msg].
//
// Returns the updated model and next [tea.Cmd] (may be nil).
//
// Example:
//
//	next, cmd := m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
func (m browseModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		return m, nil

	case spinner.TickMsg:
		if m.loading || m.busy {
			var cmd tea.Cmd
			m.spin, cmd = m.spin.Update(msg)
			return m, cmd
		}
		return m, nil

	case browseStartLoadMsg:
		return m, m.startStatusLoad()

	case browseStatusItemMsg:
		if msg.gen != m.statusGen {
			return m, nil
		}
		m.statuses[msg.res.Package.Label()] = msg.res
		m.statusDone = msg.done
		m.statusTotal = msg.total
		m.statusCurrent = msg.res.Package.Label()
		if m.filterMode != browseFilterAll {
			m.rebuildFilter()
		}
		return m, waitStatusCmd(m.statusCh)

	case browseStatusPhaseMsg:
		if msg.gen != m.statusGen {
			return m, nil
		}
		m.statusVersions = true
		return m, waitStatusCmd(m.statusCh)

	case browseStatusLoadedMsg:
		if msg.gen != m.statusGen {
			return m, nil
		}
		m.statuses = msg.statuses
		if msg.versions != nil {
			m.versions = msg.versions
		}
		m.probed = make(map[string]bool)
		m.loading = false
		m.statusVersions = false
		m.statusCurrent = ""
		m.rebuildFilter()
		return m, m.maybeProbeCurrentCmd()

	case browseVersionLoadedMsg:
		if msg.version != "" {
			m.versions[msg.label] = msg.version
		}
		return m, nil

	case browseSudoDoneMsg:
		if msg.err != nil {
			m.notice = fmt.Sprintf("sudo authentication failed: %v", msg.err)
			m.noticeIsErr = true
			return m, nil
		}
		return m, m.startPkgAction(msg.action, msg.pkg, msg.force)

	case browseActionDoneMsg:
		m.busy = false
		m.busyMsg = ""
		cancelled := m.cancelling
		if m.actionCancel != nil {
			m.actionCancel()
			m.actionCancel = nil
		}
		m.cancelling = false
		if cancelled {
			// Leave the manifest alone: a cancelled uninstall must not
			// remove the entry.
			m.notice = fmt.Sprintf("%s %s cancelled", msg.action, msg.pkg)
			m.noticeIsErr = false
			return m, m.startStatusLoad()
		}
		m.applyActionResult(msg)
		return m, m.startStatusLoad()

	case tea.KeyMsg:
		if m.wizard != nil {
			return m.updateWizard(msg)
		}
		return m.updateKey(msg)
	}

	// Remaining messages (cursor blink, wizard metadata) belong to whichever
	// text input is active.
	if m.wizard != nil {
		return m.updateWizard(msg)
	}
	if m.filtering {
		var cmd tea.Cmd
		m.filterInput, cmd = m.filterInput.Update(msg)
		return m, cmd
	}
	return m, nil
}

// applyActionResult converts a completed [browseActionDoneMsg] into the status
// line notice and applies post-action manifest changes.
//
// Impact: for non-dry-run "uninstall" actions, leaves packages.yaml unchanged
// and sets m.pendingYAMLRemove so the next key press asks whether to also
// remove msg.pkg from opts.File (y removes it, any other key keeps it). The
// question is asked even when msg.err is non-nil, so entries for tools that
// were never installed can still be cleaned out.
//
// Arguments:
//   - msg: completed action message from [browseModel.runPkgActionCmd].
//
// Example:
//
//	m.applyActionResult(msg)
func (m *browseModel) applyActionResult(msg browseActionDoneMsg) {
	if msg.action == "uninstall" && !m.opts.DryRun {
		// Leave packages.yaml alone here; ask the user afterwards instead.
		if msg.err != nil {
			m.notice = fmt.Sprintf("uninstall %s failed: %v", msg.pkg, msg.err)
			m.noticeIsErr = true
		} else {
			m.notice = fmt.Sprintf("uninstall %s succeeded", msg.pkg)
			m.noticeIsErr = false
		}
		m.pendingYAMLRemove = msg.pkg
		return
	}

	m.noticeIsErr = false
	switch {
	case msg.err != nil:
		m.notice = fmt.Sprintf("%s %s failed: %v", msg.action, msg.pkg, msg.err)
		m.noticeIsErr = true
	case msg.outcome == "not installed":
		m.notice = fmt.Sprintf("%s %s skipped: not installed (press i to install)", msg.action, msg.pkg)
	case msg.outcome == "already installed":
		m.notice = fmt.Sprintf("%s is already installed", msg.pkg)
	case msg.outcome == "skipped":
		m.notice = fmt.Sprintf("%s %s skipped: no provider", msg.action, msg.pkg)
	case msg.outcome == envkit.StatusAlreadyLatest:
		what := "latest"
		if v := msg.pkgObj.VersionOrLatest(); v != "latest" {
			what = "pinned"
		}
		m.notice = fmt.Sprintf("%s is already at the %s version (%s)", msg.pkg, what, msg.toVer)
	case msg.action == "upgrade" && msg.fromVer != "" && msg.toVer != "":
		m.notice = fmt.Sprintf("upgrade %s succeeded: %s → %s", msg.pkg, msg.fromVer, msg.toVer)
	default:
		m.notice = fmt.Sprintf("%s %s succeeded", msg.action, msg.pkg)
	}
}

// updateKey dispatches keyboard input for the main browse screen (when no modal
// add wizard is open).
//
// Handles two-stage Ctrl+C cancellation (first press cancels a running action
// while staying in browse; second press or idle Ctrl+C quits), single-key
// uninstall confirmation (`y`/`Y` vs any other key), live filter input editing,
// navigation (`up`/`down`/`j`/`k`/`g`/`G`), filter cycling (`f`), refresh (`r`),
// modal add (`a`), install (`i`), upgrade (`u`, guarded against known-missing
// packages when not in dry-run), uninstall (`d`), external edit handoff (`e`),
// and docs browser launch (`o` via [openURL]). Ignores all non-Ctrl+C keys
// while m.busy is true.
//
// Arguments:
//   - msg: keyboard event from [browseModel.Update].
//
// Returns the updated model and next [tea.Cmd].
//
// Example:
//
//	next, cmd := m.updateKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'f'}})
func (m browseModel) updateKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if msg.String() == "ctrl+c" {
		// While an action runs, the first Ctrl+C cancels it and stays in
		// browse; a second Ctrl+C (or Ctrl+C when idle) quits.
		if m.busy && !m.cancelling && m.actionCancel != nil {
			m.cancelling = true
			m.actionCancel()
			m.busyMsg = "cancelling " + strings.TrimSuffix(
				m.busyMsg,
				"...",
			) + " (Ctrl+C again to quit)..."
			return m, nil
		}
		return m, tea.Quit
	}
	if m.busy {
		return m, nil
	}
	if pkg := m.pendingYAMLRemove; pkg != "" {
		m.pendingYAMLRemove = ""
		if msg.String() == "y" || msg.String() == "Y" {
			if err := envkit.RemovePackage(m.opts.File, pkg); err != nil {
				m.notice = fmt.Sprintf("failed to remove %s from %s: %v", pkg, m.opts.File, err)
				m.noticeIsErr = true
			} else {
				m.notice = fmt.Sprintf("removed %s from %s", pkg, m.opts.File)
				m.noticeIsErr = false
			}
			m.reloadConfig()
			return m, m.startStatusLoad()
		}
		m.notice = fmt.Sprintf("kept %s in %s", pkg, m.opts.File)
		m.noticeIsErr = false
		return m, nil
	}
	if m.confirmDelete {
		p, ok := m.currentPackage()
		m.confirmDelete = false
		if ok && (msg.String() == "y" || msg.String() == "Y") {
			return m, m.triggerPkgAction("uninstall", p, false)
		}
		m.notice = "uninstall cancelled"
		m.noticeIsErr = false
		return m, nil
	}
	if m.filtering {
		switch msg.String() {
		case "esc", "enter":
			m.filtering = false
			m.filterInput.Blur()
			return m, m.maybeProbeCurrentCmd()
		}
		var cmd tea.Cmd
		m.filterInput, cmd = m.filterInput.Update(msg)
		m.rebuildFilter()
		return m, tea.Batch(cmd, m.maybeProbeCurrentCmd())
	}

	switch msg.String() {
	case "q":
		return m, tea.Quit
	case "/":
		m.filtering = true
		return m, m.filterInput.Focus()
	case "esc":
		if m.filterInput.Value() != "" {
			m.filterInput.SetValue("")
			m.rebuildFilter()
		}
		return m, m.maybeProbeCurrentCmd()
	case "up", "k":
		if m.cursor > 0 {
			m.cursor--
		}
		return m, m.maybeProbeCurrentCmd()
	case "down", "j":
		if m.cursor < len(m.filtered)-1 {
			m.cursor++
		}
		return m, m.maybeProbeCurrentCmd()
	case "g":
		m.cursor = 0
		return m, m.maybeProbeCurrentCmd()
	case "G":
		if len(m.filtered) > 0 {
			m.cursor = len(m.filtered) - 1
		}
		return m, m.maybeProbeCurrentCmd()
	case "f":
		m.filterMode = (m.filterMode + 1) % 3
		m.rebuildFilter()
		return m, m.maybeProbeCurrentCmd()
	case "r":
		// A refresh already in flight keeps reporting its own progress.
		if m.loading && m.statusCh != nil {
			return m, nil
		}
		m.notice = ""
		m.noticeIsErr = false
		return m, m.startStatusLoad()
	case "a":
		return m, m.openAddWizard()
	case "i":
		if p, ok := m.currentPackage(); ok {
			return m, m.triggerPkgAction("install", p, false)
		}
	case "u":
		if p, ok := m.currentPackage(); ok {
			if st, known := m.statuses[p.Label()]; known && !st.Installed && st.Err == nil &&
				!m.opts.DryRun {
				m.notice = fmt.Sprintf("%s is not installed (press i to install)", p.Label())
				m.noticeIsErr = false
				return m, nil
			}
			return m, m.triggerPkgAction("upgrade", p, false)
		}
	case "d":
		if p, ok := m.currentPackage(); ok {
			m.confirmDelete = true
			m.notice = fmt.Sprintf(
				"Uninstall %s? Press y to confirm, any other key to cancel.",
				p.Label(),
			)
			m.noticeIsErr = false
		}
	case "e":
		if p, ok := m.currentPackage(); ok {
			cp := p
			m.pendingEdit = &cp
			return m, tea.Quit
		}
	case "o":
		if p, ok := m.currentPackage(); ok {
			if p.Docs == "" {
				m.notice = fmt.Sprintf("%s has no docs URL", p.Label())
				m.noticeIsErr = true
			} else if err := openURL(p.Docs); err != nil {
				m.notice = fmt.Sprintf("open %s: %v", p.Docs, err)
				m.noticeIsErr = true
			} else {
				m.notice = "opened " + p.Docs
				m.noticeIsErr = false
			}
		}
	}
	return m, nil
}

// statusLine renders the single line under the list: the running action, the
// last result, and live refresh progress.
func (m browseModel) statusLine() string {
	var parts []string
	// The prompt goes first so it stays visible when the line is truncated.
	if pkg := m.pendingYAMLRemove; pkg != "" {
		parts = append(parts, wizSelectedStyle.Render(
			fmt.Sprintf("Remove %s from packages.yaml? [y] remove  [any key] keep", pkg)))
	}
	switch {
	case m.busy:
		parts = append(parts, m.spin.View()+wizSelectedStyle.Render(m.busyMsg))
	case m.notice != "":
		text := strings.Join(strings.Fields(m.notice), " ")
		if m.noticeIsErr {
			parts = append(parts, wizErrStyle.Render("✗ "+text))
		} else {
			parts = append(parts, wizSelectedStyle.Render("• "+text))
		}
	}
	if m.loading {
		progress := "checking status..."
		switch {
		case m.statusVersions:
			progress = fmt.Sprintf("%d/%d resolving installed versions...", m.statusDone, m.statusTotal)
		case m.statusTotal > 0 && m.statusCurrent != "":
			progress = fmt.Sprintf("%d/%d %s", m.statusDone, m.statusTotal, m.statusCurrent)
		case m.statusTotal > 0:
			progress = fmt.Sprintf("%d/%d checking status...", m.statusDone, m.statusTotal)
		}
		parts = append(parts, m.spin.View()+wizHelpStyle.Render(progress))
	}
	return strings.Join(parts, "  ")
}

// detailLines renders every field of p for the detail box.
func (m browseModel) detailLines(p packages.Package) string {
	var detail strings.Builder
	stText := "checking..."
	if st, ok := m.statuses[p.Label()]; ok {
		stText = statusText(st)
	}
	fmt.Fprintf(&detail, "%s\n", wizSelectedStyle.Render(p.Label()))
	if p.Name != "" && p.Name != p.Executable {
		fmt.Fprintf(&detail, "name: %s\n", p.Name)
	}
	fmt.Fprintf(&detail, "executable: %s\n", browseExecStyle.Render(p.Executable))
	verText := p.VersionOrLatest()
	if v := m.versions[p.Label()]; v != "" {
		if p.Version != "" && p.Version != "latest" && p.Version != v {
			verText = fmt.Sprintf("%s (pinned: %s)", v, p.Version)
		} else {
			verText = v
		}
	}
	fmt.Fprintf(&detail, "version: %s\n", browseVersionStyle.Render(verText))
	fmt.Fprintf(&detail, "status: %s\n", stText)
	fmt.Fprintf(&detail, "provider: %s\n", browseProviderStyle(p.Provider).Render(p.Provider))
	if p.Package != "" {
		fmt.Fprintf(&detail, "package: %s\n", p.Package)
	}
	if p.URL != "" {
		fmt.Fprintf(&detail, "url: %s\n", p.URL)
	}
	if p.Target != "" {
		fmt.Fprintf(&detail, "target: %s\n", p.Target)
	}
	if p.Tap != "" {
		fmt.Fprintf(&detail, "tap: %s\n", p.Tap)
	}
	if p.Cask {
		fmt.Fprintf(&detail, "cask: true\n")
	}
	if p.Interpreter != "" {
		fmt.Fprintf(&detail, "interpreter: %s\n", p.Interpreter)
	}
	if p.Save {
		fmt.Fprintf(&detail, "save: true\n")
	}
	if p.Sudo {
		fmt.Fprintf(&detail, "sudo: true\n")
	}
	if len(p.Dependencies) > 0 {
		var dn []string
		for _, d := range p.Dependencies {
			dn = append(dn, d.Name)
		}
		fmt.Fprintf(&detail, "dependencies: %s\n", strings.Join(dn, ", "))
	}
	if len(p.Commands) > 0 {
		fmt.Fprintf(&detail, "commands:\n")
		for _, cmd := range p.Commands {
			fmt.Fprintf(&detail, "  • %s\n", cmd)
		}
	}
	if len(p.Tags) > 0 {
		fmt.Fprintf(&detail, "tags: %s\n", browseTagsStyle.Render(strings.Join(p.Tags, ", ")))
	}
	if p.Description != "" {
		fmt.Fprintf(&detail, "description: %s\n", p.Description)
	}
	if p.Docs != "" {
		fmt.Fprintf(&detail, "docs: %s\n", p.Docs)
	}
	return strings.TrimSpace(detail.String())
}

// listRows renders at most rows package lines, each at most width cells wide,
// scrolled so the cursor stays visible.
func (m browseModel) listRows(rows, width int) []string {
	if len(m.filtered) == 0 {
		return []string{wizHelpStyle.Render("  (no matching packages)")}
	}
	start := 0
	if m.cursor >= rows {
		start = m.cursor - rows + 1
	}
	end := min(len(m.filtered), start+rows)

	greenDot := lipgloss.NewStyle().Foreground(lipgloss.Color("42")).Render("●")
	redDot := lipgloss.NewStyle().Foreground(lipgloss.Color("196")).Render("○")
	dimDot := wizHelpStyle.Render("·")

	out := make([]string, 0, end-start)
	for pos := start; pos < end; pos++ {
		p := m.pkgs[m.filtered[pos]]
		dot := dimDot
		if st, ok := m.statuses[p.Label()]; ok {
			if st.Installed {
				dot = greenDot
			} else {
				dot = redDot
			}
		}
		// Name, provider and description left-aligned; tags right-aligned.
		style := browseProviderStyle(p.Provider)
		name := fmt.Sprintf("%-22s", truncateCell(p.Label(), 22))
		nameRendered := style.Render(name)
		provRendered := style.Render(fmt.Sprintf("%-9s", p.Provider))
		desc := ""
		if p.Description != "" {
			desc = wizHelpStyle.Render(truncateCell(p.Description, 60))
		}
		tags := ""
		if len(p.Tags) > 0 {
			tags = style.Render("[" + strings.Join(p.Tags, ", ") + "]")
		}
		cursor := "  "
		if pos == m.cursor {
			cursor = wizSelectedStyle.Render("> ")
			nameRendered = wizSelectedStyle.Render(name)
		}
		// Build left part, reserve space for tags on right
		left := fmt.Sprintf("%s%s %s %s %s", cursor, dot, nameRendered, provRendered, desc)
		// Right-align tags with padding
		if tags != "" {
			availWidth := width - ansi.StringWidth(left) - 1
			if availWidth > 10 {
				padding := strings.Repeat(" ", max(1, availWidth-ansi.StringWidth(tags)))
				row := left + padding + tags
				out = append(out, ansi.Truncate(row, width, "…"))
			} else {
				out = append(out, ansi.Truncate(left, width, "…"))
			}
		} else {
			out = append(out, ansi.Truncate(left, width, "…"))
		}
	}
	return out
}

// View lays out at most m.height lines (minimum 40x10): header, filter bar,
// bordered list pane (2/3 width) plus detail pane (1/3 width when at least 24
// inner columns remain and a package is selected), status line, and help bar.
//
// Keeping the rendered output within the terminal height prevents the header
// and filter bar from scrolling off screen. When m.wizard is open, composites
// it centered on top via [overlayDialog].
//
// Returns the ANSI-styled frame string for Bubble Tea.
//
// Example:
//
//	frame := m.View()
func (m browseModel) View() string {
	width := max(m.width, 40)
	height := max(m.height, 10)

	modeLabel := "all"
	switch m.filterMode {
	case browseFilterInstalled:
		modeLabel = "installed"
	case browseFilterMissing:
		modeLabel = "missing"
	}
	header := wizHeaderStyle.Render("envkit packages browse") + "  " +
		wizBadgeStyle.Render(fmt.Sprintf("%d/%d • %s", len(m.filtered), len(m.pkgs), modeLabel))

	var filterLine string
	switch {
	case m.filtering:
		filterLine = wizSelectedStyle.Render("Filter: ") + m.filterInput.View()
	case m.filterInput.Value() != "":
		filterLine = "Filter: " + m.filterInput.Value() + wizHelpStyle.Render(
			"  (/ to edit, esc to clear)",
		)
	default:
		filterLine = wizHelpStyle.Render("Filter: press / to search")
	}

	// Chrome: header, filter, status, help. Each box adds 2 border lines.
	const boxFrame = 4 // border (2) + horizontal padding (2)
	innerH := max(height-4-2, 3)

	leftInner := max(width*2/3-boxFrame, 36)
	rightInner := width - (leftInner + boxFrame) - 1 - boxFrame
	p, hasCurrent := m.currentPackage()
	showDetail := hasCurrent && rightInner >= 24
	if !showDetail {
		leftInner = width - boxFrame - 1
	}

	box := func(content string, inner int) string {
		return wizBoxStyle.Width(inner + 2).Height(innerH).Render(content)
	}
	main := box(strings.Join(m.listRows(innerH, leftInner), "\n"), leftInner)
	if showDetail {
		wrapped := lipgloss.NewStyle().Width(rightInner).Render(m.detailLines(p))
		lines := strings.Split(wrapped, "\n")
		if len(lines) > innerH {
			// Keep the last visible row as an overflow marker so the cut is obvious.
			hidden := len(lines) - (innerH - 1)
			lines = append(lines[:innerH-1], wizHelpStyle.Render(fmt.Sprintf("… %d more lines", hidden)))
		}
		main = lipgloss.JoinHorizontal(
			lipgloss.Top,
			main,
			" ",
			box(strings.Join(lines, "\n"), rightInner),
		)
	}

	lines := []string{header, filterLine}
	lines = append(lines, strings.Split(main, "\n")...)
	lines = append(lines, m.statusLine(), wizHelpStyle.Render(browseHelpText))
	if len(lines) > height {
		lines = lines[:height]
	}
	for i, line := range lines {
		lines[i] = ansi.Truncate(line, width, "…")
	}
	view := strings.Join(lines, "\n")

	if m.wizard != nil {
		view = overlayDialog(view, wizBoxStyle.Render(m.wizard.View()), width, height)
	}
	return view
}

// overlayDialog composites dialog centered on top of base within a width-by-
// height cell grid, replacing covered cells while preserving background text on
// both sides. Both strings may contain ANSI escape sequences; an ANSI reset
// ("\x1b[0m") is inserted around each dialog row so styles do not bleed across
// borders.
//
// Arguments:
//   - base: background rendered frame.
//   - dialog: foreground modal string to center over base.
//   - width: viewport width in terminal cells used for truncation and centering.
//   - height: viewport height in lines; base is padded if shorter and dialog is
//     clipped if taller.
//
// Returns the composited multi-line string.
//
// Example:
//
//	view = overlayDialog(view, wizBoxStyle.Render(m.wizard.View()), width, height)
func overlayDialog(base, dialog string, width, height int) string {
	baseLines := strings.Split(base, "\n")
	for len(baseLines) < height {
		baseLines = append(baseLines, "")
	}
	dialogLines := strings.Split(dialog, "\n")
	if len(dialogLines) > height {
		dialogLines = dialogLines[:height]
	}
	dialogW := 0
	for i, line := range dialogLines {
		dialogLines[i] = ansi.Truncate(line, width, "")
		dialogW = max(dialogW, ansi.StringWidth(dialogLines[i]))
	}
	x := max((width-dialogW)/2, 0)
	y := max((height-len(dialogLines))/2, 0)

	const reset = "\x1b[0m"
	for i, line := range dialogLines {
		row := y + i
		if row >= len(baseLines) {
			break
		}
		under := baseLines[row]
		left := ansi.Truncate(under, x, "")
		left += strings.Repeat(" ", max(x-ansi.StringWidth(left), 0))
		line += strings.Repeat(" ", max(dialogW-ansi.StringWidth(line), 0))
		right := ansi.TruncateLeft(under, x+dialogW, "")
		baseLines[row] = left + reset + line + reset + right
	}
	return strings.Join(baseLines, "\n")
}

// fuzzyMatch reports whether all characters of needle appear in order in hay
// (case-insensitive).
func fuzzyMatch(needle, hay string) bool {
	n := []rune(strings.ToLower(needle))
	h := []rune(strings.ToLower(hay))
	ni := 0
	for _, r := range h {
		if ni < len(n) && r == n[ni] {
			ni++
		}
	}
	return ni == len(n)
}

// openURL launches the OS default handler for u without waiting for the child
// process to exit (`open` on darwin, `cmd /c start` on windows, `xdg-open` on
// other platforms).
//
// Impact: spawns an external process detached from the TUI so browser launch
// does not block Bubble Tea event handling; does not validate u's URL scheme.
//
// Arguments:
//   - u: URL string passed directly to the platform opener.
//
// Returns any error from [exec.Cmd.Start].
//
// Example:
//
//	if err := openURL(p.Docs); err != nil {
//		return err
//	}
func openURL(u string) error {
	var name string
	switch runtime.GOOS {
	case "darwin":
		name = "open"
	case "windows":
		name = "cmd"
		return exec.Command(name, "/c", "start", u).Start()
	default:
		name = "xdg-open"
	}
	return exec.Command(name, u).Start()
}
