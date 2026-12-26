package packages

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/progress"
	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/mateothegreat/envkit/envkit"
	"github.com/spf13/cobra"
)

type batchProgressMsg envkit.ProgressEvent
type batchDoneMsg struct{ err error }

type batchProgressModel struct {
	action    string
	start     time.Time
	total     int
	done      int
	succeeded int
	already   int
	skipped   int
	failed    int
	active    map[string]bool
	spin      spinner.Model
	bar       progress.Model
	finished  bool
	err       error
}

func newBatchProgressModel(action string, pkgs []envkit.Package) batchProgressModel {
	sp := spinner.New()
	sp.Spinner = spinner.Dot
	sp.Style = lipgloss.NewStyle().Foreground(lipgloss.Color("63"))

	bar := progress.New(progress.WithSolidFill("#7D56F4"), progress.WithWidth(22), progress.WithoutPercentage())

	return batchProgressModel{
		action: action,
		start:  time.Now(),
		total:  len(pkgs),
		active: make(map[string]bool),
		spin:   sp,
		bar:    bar,
	}
}

func (m batchProgressModel) Init() tea.Cmd {
	return m.spin.Tick
}

func (m batchProgressModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spin, cmd = m.spin.Update(msg)
		return m, cmd

	case batchProgressMsg:
		ev := envkit.ProgressEvent(msg)
		switch ev.Phase {
		case "start":
			m.active[ev.Package.Label()] = true
		case "done":
			delete(m.active, ev.Package.Label())
			m.done++
			switch ev.Status {
			case "already installed":
				m.already++
			case "skipped":
				m.skipped++
			case "failed":
				m.failed++
			default:
				m.succeeded++
			}
		}
		return m, nil

	case batchDoneMsg:
		m.finished = true
		m.err = msg.err
		return m, tea.Quit
	}
	return m, nil
}

func (m batchProgressModel) View() string {
	var b strings.Builder
	elapsed := time.Since(m.start).Round(100 * time.Millisecond)

	okStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("42"))
	warnStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("214"))
	errStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("196"))

	pct := 0.0
	if m.total > 0 {
		pct = float64(m.done) / float64(m.total)
	}

	icon := m.spin.View()
	if m.finished {
		if m.failed > 0 {
			icon = errStyle.Render("✗")
		} else {
			icon = okStyle.Render("✓")
		}
	}

	activeNote := ""
	if len(m.active) > 0 {
		names := make([]string, 0, len(m.active))
		for k := range m.active {
			names = append(names, k)
		}
		slices.Sort(names)
		if len(names) > 3 {
			activeNote = " " + wizHelpStyle.Render(strings.Join(names[:3], ", ")+fmt.Sprintf(" +%d", len(names)-3))
		} else {
			activeNote = " " + wizHelpStyle.Render(strings.Join(names, ", "))
		}
	}

	b.WriteString(fmt.Sprintf("  %s Progress: %s %d/%d%s\n", icon, m.bar.ViewAs(pct), m.done, m.total, activeNote))

	if m.finished {
		verb := m.action + "ed"
		switch m.action {
		case "install":
			verb = "installed"
		case "upgrade":
			verb = "upgraded"
		case "uninstall":
			verb = "uninstalled"
		}
		parts := []string{
			okStyle.Render(fmt.Sprintf("%d %s", m.succeeded, verb)),
		}
		if m.already > 0 {
			parts = append(parts, warnStyle.Render(fmt.Sprintf("%d already installed", m.already)))
		}
		if m.skipped > 0 {
			parts = append(parts, warnStyle.Render(fmt.Sprintf("%d skipped", m.skipped)))
		}
		failedStr := fmt.Sprintf("%d failed", m.failed)
		if m.failed > 0 {
			failedStr = errStyle.Render(failedStr)
		}
		parts = append(parts, failedStr)
		b.WriteString(fmt.Sprintf("\nsummary (%d total, %s): %s\n", m.total, elapsed, strings.Join(parts, ", ")))
	}
	return b.String()
}

func runBatchWithProgressUI(
	cmd *cobra.Command,
	m *envkit.Manager,
	actionName string,
	pkgs []envkit.Package,
	action func(*envkit.Manager, context.Context, []envkit.Package) error,
) error {
	model := newBatchProgressModel(actionName, pkgs)
	prog := tea.NewProgram(model, tea.WithInput(cmd.InOrStdin()), tea.WithOutput(cmd.OutOrStdout()))

	m.Progress = nil
	m.OnProgress = func(ev envkit.ProgressEvent) {
		prog.Send(batchProgressMsg(ev))
	}

	var runErr error
	go func() {
		runErr = action(m, cmd.Context(), pkgs)
		prog.Send(batchDoneMsg{err: runErr})
	}()

	if _, err := prog.Run(); err != nil {
		return err
	}
	return runErr
}
