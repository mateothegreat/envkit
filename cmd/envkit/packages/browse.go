package packages

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/mateothegreat/envkit/envkit"
	"github.com/mateothegreat/envkit/envkit/providers"
	"github.com/spf13/cobra"
)

// newBrowseCmd builds the `packages browse` subcommand, launching an
// interactive Bubbletea TUI dashboard for fuzzy-filtering packages, viewing
// live status and details, and running single-key actions (install, upgrade,
// edit, uninstall, open docs).
func newBrowseCmd(opts *Options) *cobra.Command {
	return &cobra.Command{
		Use:   "browse",
		Short: "Interactive TUI dashboard for browsing and managing packages",
		RunE: func(cmd *cobra.Command, args []string) error {
			return runBrowse(cmd, opts)
		},
	}
}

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
		prog := tea.NewProgram(model, tea.WithAltScreen(), tea.WithInput(cmd.InOrStdin()), tea.WithOutput(cmd.OutOrStdout()))
		finalModel, err := prog.Run()
		if err != nil {
			return err
		}
		fm, ok := finalModel.(browseModel)
		if !ok || fm.pendingEdit == nil {
			return nil
		}
		// Run interactive editor outside alt-screen, then return to browse!
		if _, editErr := editPackageInteractive(cmd, opts, cfg, *fm.pendingEdit); editErr != nil && !errors.Is(editErr, ErrWizardCancelled) {
			return editErr
		}
	}
}

type browseStatusLoadedMsg struct {
	statuses map[string]envkit.StatusResult
	versions map[string]string
}

type browseVersionLoadedMsg struct {
	label   string
	version string
}

type browseSudoDoneMsg struct {
	action string
	pkg    envkit.Package
	err    error
}

type browseActionDoneMsg struct {
	action string
	pkg    string
	pkgObj envkit.Package
	err    error
}

type browseFilterMode int

const (
	browseFilterAll browseFilterMode = iota
	browseFilterInstalled
	browseFilterMissing
)

type browseModel struct {
	cmd           *cobra.Command
	opts          *Options
	cfg           *envkit.Config
	pkgs          []envkit.Package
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
	spin          spinner.Model
	width         int
	height        int
	pendingEdit   *envkit.Package
	lastRefresh   time.Time
}

func newBrowseModel(cmd *cobra.Command, opts *Options, cfg *envkit.Config) browseModel {
	fi := textinput.New()
	fi.Placeholder = "fuzzy filter by name, provider, tag, description..."
	fi.Width = 48

	sp := spinner.New()
	sp.Spinner = spinner.Dot
	sp.Style = lipgloss.NewStyle().Foreground(lipgloss.Color("63"))

	m := browseModel{
		cmd:         cmd,
		opts:        opts,
		cfg:         cfg,
		pkgs:        cfg.Plugins,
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
	return tea.Batch(m.spin.Tick, m.loadStatusCmd())
}

func (m browseModel) loadStatusCmd() tea.Cmd {
	opts := m.opts
	pkgs := m.pkgs
	installPath := m.cfg.InstallPath
	return func() tea.Msg {
		defer func() {
			// Recover from panic in case of extreme timeout scenarios
			if r := recover(); r != nil {
				m.cmd.PrintErrf("status check panic: %v", r)
			}
		}()
		mgr := &envkit.Manager{
			Runner:      envkit.ExecRunner{},
			Workers:     opts.Workers,
			InstallPath: installPath,
			Providers:   providers.All(),
		}
		// Use a short timeout for status checks (3 seconds total)
		// This prevents hangs when go env or other provider queries stall
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()

		// Use a channel to allow early return on timeout
		type statusResult struct {
			results map[string]envkit.StatusResult
			versions map[string]string
		}
		resultChan := make(chan statusResult, 1)
		go func() {
			results := mgr.Status(ctx, pkgs)
			byLabel := make(map[string]envkit.StatusResult, len(results))
			installed := make([]envkit.Package, 0, len(results))
			for _, r := range results {
				byLabel[r.Package.Label()] = r
				if r.Installed {
					installed = append(installed, r.Package)
				}
			}
			// Use shorter timeout for version lookups
			vctx, vcancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer vcancel()
			versions := mgr.InstalledVersions(vctx, installed)
			resultChan <- statusResult{results: byLabel, versions: versions}
		}()

		// Wait for result or timeout
		select {
		case sr := <-resultChan:
			return browseStatusLoadedMsg{statuses: sr.results, versions: sr.versions}
		case <-ctx.Done():
			// Return cached status on timeout
			return browseStatusLoadedMsg{statuses: m.statuses, versions: m.versions}
		}
	}
}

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
	opts := m.opts
	installPath := m.cfg.InstallPath
	return func() tea.Msg {
		mgr := &envkit.Manager{
			Runner:      envkit.ExecRunner{},
			Workers:     opts.Workers,
			InstallPath: installPath,
			Providers:   providers.All(),
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		v := mgr.ResolveVersion(ctx, p)
		return browseVersionLoadedMsg{label: label, version: v}
	}
}

func (m *browseModel) triggerPkgAction(actionName string, p envkit.Package) tea.Cmd {
	targets := []envkit.Package{p}
	if actionName == "install" && m.cfg != nil {
		if withDeps, err := m.cfg.SelectWithDeps([]string{p.Label()}); err == nil {
			targets = withDeps
		}
	}
	if !m.opts.DryRun && anyNeedsSudo(targets) && sudoNeedsPromptFn(context.Background()) {
		c := exec.Command("sudo", "-v")
		return tea.ExecProcess(c, func(err error) tea.Msg {
			return browseSudoDoneMsg{action: actionName, pkg: p, err: err}
		})
	}
	m.busy = true
	m.busyMsg = actionGerund(actionName) + " " + p.Label() + "..."
	m.notice = ""
	return tea.Batch(m.spin.Tick, m.runPkgActionCmd(actionName, p))
}

func actionGerund(actionName string) string {
	switch actionName {
	case "install":
		return "Installing"
	case "upgrade":
		return "Upgrading"
	case "uninstall":
		return "Uninstalling"
	default:
		return "Running"
	}
}

func (m browseModel) runPkgActionCmd(actionName string, p envkit.Package) tea.Cmd {
	opts := m.opts
	cfg := m.cfg
	return func() tea.Msg {
		mgr := &envkit.Manager{
			Runner:      envkit.ExecRunner{},
			DryRun:      opts.DryRun,
			Workers:     opts.Workers,
			InstallPath: cfg.InstallPath,
			Providers:   providers.All(),
		}
		ctx := context.Background()
		var err error
		switch actionName {
		case "install":
			pkgs, selErr := cfg.SelectWithDeps([]string{p.Label()})
			if selErr != nil {
				err = selErr
			} else {
				err = mgr.Install(ctx, pkgs)
			}
		case "upgrade":
			err = mgr.Upgrade(ctx, []envkit.Package{p})
		case "uninstall":
			err = mgr.Uninstall(ctx, []envkit.Package{p})
		}
		return browseActionDoneMsg{action: actionName, pkg: p.Label(), pkgObj: p, err: err}
	}
}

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

func (m browseModel) currentPackage() (envkit.Package, bool) {
	if m.cursor < 0 || m.cursor >= len(m.filtered) {
		return envkit.Package{}, false
	}
	return m.pkgs[m.filtered[m.cursor]], true
}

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

	case browseStatusLoadedMsg:
		m.statuses = msg.statuses
		if msg.versions != nil {
			m.versions = msg.versions
		}
		m.probed = make(map[string]bool)
		m.loading = false
		m.lastRefresh = time.Now()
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
		m.busy = true
		m.busyMsg = actionGerund(msg.action) + " " + msg.pkg.Label() + "..."
		m.notice = ""
		return m, tea.Batch(m.spin.Tick, m.runPkgActionCmd(msg.action, msg.pkg))

	case browseActionDoneMsg:
		m.busy = false
		m.busyMsg = ""
		// Remove from YAML after uninstall, even if uninstall itself failed
		if msg.action == "uninstall" && !m.opts.DryRun {
			uninstallErr := msg.err
			if err := envkit.RemovePackage(m.opts.File, msg.pkg); err != nil {
				// Failed to update YAML
				if uninstallErr != nil {
					m.notice = fmt.Sprintf("%s %s failed; also failed to remove from %s: %v", msg.action, msg.pkg, m.opts.File, err)
				} else {
					m.notice = fmt.Sprintf("%s %s succeeded; but failed to update %s: %v", msg.action, msg.pkg, m.opts.File, err)
				}
				m.noticeIsErr = true
			} else {
				// Successfully removed from YAML
				if uninstallErr != nil {
					m.notice = fmt.Sprintf("%s %s failed; removed from %s", msg.action, msg.pkg, m.opts.File)
				} else {
					m.notice = fmt.Sprintf("%s %s succeeded and removed from %s", msg.action, msg.pkg, m.opts.File)
				}
				m.noticeIsErr = uninstallErr != nil
			}
			// Reload config to reflect deletion
			if cfg, err := envkit.Load(m.opts.File); err == nil {
				m.cfg = cfg
				m.pkgs = cfg.Plugins
				m.rebuildFilter()
			}
		} else {
			// Non-uninstall actions
			if msg.err != nil {
				m.notice = fmt.Sprintf("%s %s failed: %v", msg.action, msg.pkg, msg.err)
				m.noticeIsErr = true
			} else {
				m.notice = fmt.Sprintf("%s %s succeeded", msg.action, msg.pkg)
				m.noticeIsErr = false
			}
		}
		m.loading = true
		return m, tea.Batch(m.spin.Tick, m.loadStatusCmd())

	case tea.KeyMsg:
		if msg.String() == "ctrl+c" {
			return m, tea.Quit
		}
		if m.busy {
			return m, nil
		}
		if m.confirmDelete {
			p, ok := m.currentPackage()
			m.confirmDelete = false
			if ok && (msg.String() == "y" || msg.String() == "Y") {
				return m, m.triggerPkgAction("uninstall", p)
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
			// Skip refresh if status was checked less than 2 seconds ago
			if time.Since(m.lastRefresh) < 2*time.Second {
				m.notice = "status checked recently, waiting..."
				m.noticeIsErr = false
				return m, nil
			}
			m.loading = true
			m.notice = "refreshing status..."
			m.noticeIsErr = false
			return m, tea.Batch(m.spin.Tick, m.loadStatusCmd())
		case "i":
			if p, ok := m.currentPackage(); ok {
				return m, m.triggerPkgAction("install", p)
			}
		case "u":
			if p, ok := m.currentPackage(); ok {
				return m, m.triggerPkgAction("upgrade", p)
			}
		case "d":
			if p, ok := m.currentPackage(); ok {
				m.confirmDelete = true
				m.notice = fmt.Sprintf("Uninstall %s? Press y to confirm, any other key to cancel.", p.Label())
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
	}
	return m, nil
}

func (m browseModel) View() string {
	var b strings.Builder

	modeLabel := "all"
	switch m.filterMode {
	case browseFilterInstalled:
		modeLabel = "installed"
	case browseFilterMissing:
		modeLabel = "missing"
	}

	b.WriteString(wizHeaderStyle.Render("envkit packages browse"))
	b.WriteString("  " + wizBadgeStyle.Render(fmt.Sprintf("%d/%d • %s", len(m.filtered), len(m.pkgs), modeLabel)))
	if m.loading {
		b.WriteString("  " + m.spin.View() + " checking status...")
	} else if m.busy {
		b.WriteString("  " + m.spin.View() + " " + m.busyMsg)
	}
	b.WriteString("\n")
	filterView := m.filterInput.View()
	if m.filtering {
		filterView = wizSelectedStyle.Render("[") + filterView + wizSelectedStyle.Render("]")
	}
	b.WriteString("Filter: " + filterView + "\n\n")

	// Render detail box for right-side layout
	detailBox := ""
	if p, ok := m.currentPackage(); ok {
		var detail strings.Builder
		stText := "checking..."
		if st, ok := m.statuses[p.Label()]; ok {
			stText = statusText(st)
		}
		fmt.Fprintf(&detail, "%s\n", wizSelectedStyle.Render(p.Label()))
		if p.Name != "" && p.Name != p.Executable {
			fmt.Fprintf(&detail, "name: %s\n", p.Name)
		}
		fmt.Fprintf(&detail, "executable: %s\n", p.Executable)
		verText := p.VersionOrLatest()
		if v := m.versions[p.Label()]; v != "" {
			if p.Version != "" && p.Version != "latest" && p.Version != v {
				verText = fmt.Sprintf("%s (pinned: %s)", v, p.Version)
			} else {
				verText = v
			}
		}
		fmt.Fprintf(&detail, "version: %s • status: %s\n", verText, stText)
		provStyle := lipgloss.NewStyle().Foreground(lipgloss.Color(providerColor(p.Provider)))
		fmt.Fprintf(&detail, "provider: %s\n", provStyle.Render(p.Provider))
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
		if len(p.Tags) > 0 {
			fmt.Fprintf(&detail, "tags: %s\n", strings.Join(p.Tags, ", "))
		}
		if p.Description != "" {
			fmt.Fprintf(&detail, "description: %s\n", p.Description)
		}
		if p.Docs != "" {
			fmt.Fprintf(&detail, "docs: %s\n", p.Docs)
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
		detailBox = wizBoxStyle.Render(strings.TrimSpace(detail.String()))
	}

	// Calculate available space for list (accounting for right-side detail box)
	listHeight := max(4, m.height-5)
	if m.notice != "" {
		listHeight--
	}

	// Build list
	var listBuf strings.Builder
	start := 0
	if m.cursor >= listHeight {
		start = m.cursor - listHeight + 1
	}
	end := min(len(m.filtered), start+listHeight)

	greenDot := lipgloss.NewStyle().Foreground(lipgloss.Color("42")).Render("●")
	redDot := lipgloss.NewStyle().Foreground(lipgloss.Color("196")).Render("○")
	dimDot := wizHelpStyle.Render("·")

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
		cursor := "  "
		// Use provider color for all text columns
		providerStyle := lipgloss.NewStyle().Foreground(lipgloss.Color(providerColor(p.Provider)))
		
		name := fmt.Sprintf("%-22s", truncateCell(p.Label(), 22))
		nameRendered := providerStyle.Render(name)
		
		prov := fmt.Sprintf("%-9s", p.Provider)
		provRendered := providerStyle.Render(prov)
		
		tagsStr := ""
		if len(p.Tags) > 0 {
			tagsStr = providerStyle.Render("[" + strings.Join(p.Tags, ", ") + "]")
		}
		
		if pos == m.cursor {
			cursor = wizSelectedStyle.Render("> ")
			nameRendered = wizSelectedStyle.Render(name)
		}
		listBuf.WriteString(fmt.Sprintf("%s%s %s %s %s\n", cursor, dot, nameRendered, provRendered, tagsStr))
	}
	if len(m.filtered) == 0 {
		listBuf.WriteString(wizHelpStyle.Render("  (no matching packages)\n"))
	}

	// Side-by-side layout: list on left, detail on right
	var mainContent strings.Builder
	if detailBox != "" {
		left := wizBoxStyle.Render(listBuf.String())
		mainContent.WriteString(lipgloss.JoinHorizontal(
			lipgloss.Top,
			left,
			"  ",
			detailBox,
		))
	} else {
		mainContent.WriteString(listBuf.String())
	}
	b.WriteString(mainContent.String())

	if m.notice != "" {
		b.WriteString("\n")
		if m.noticeIsErr {
			b.WriteString(wizErrStyle.Render("✗ "+m.notice) + "\n")
		} else {
			b.WriteString(wizSelectedStyle.Render("• "+m.notice) + "\n")
		}
	}
	b.WriteString("\n" + wizHelpStyle.Render("↑/↓: move • /: filter • f: all/installed/missing • i: install • u: upgrade • e: edit • d: uninstall • o: open docs • r: refresh • q: quit"))
	return b.String()
}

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
