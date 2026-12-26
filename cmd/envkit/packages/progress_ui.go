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
	// cancel stops the running action; cancelling is set after the first
	// Ctrl+C, while the action winds down.
	cancel     context.CancelFunc
	cancelling bool
	// changes lists "name old → new" for each package whose version changed.
	changes  []string
	active   map[string]bool
	spin     spinner.Model
	bar      progress.Model
	finished bool
	err      error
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

	case tea.KeyMsg:
		if msg.String() != "ctrl+c" {
			return m, nil
		}
		// A second Ctrl+C stops waiting for the running command.
		if m.cancelling {
			return m, tea.Quit
		}
		m.cancelling = true
		if m.cancel != nil {
			m.cancel()
		}
		return m, nil

	case batchProgressMsg:
		ev := envkit.ProgressEvent(msg)
		switch ev.Phase {
		case "start":
			m.active[activeLabel(ev.Package)] = true
		case "done":
			delete(m.active, activeLabel(ev.Package))
			m.done++
			switch ev.Status {
			case "already installed", envkit.StatusAlreadyLatest:
				m.already++
			case "skipped", "not installed":
				m.skipped++
			case "failed":
				m.failed++
			default:
				m.succeeded++
				if ev.FromVersion != "" && ev.ToVersion != "" && ev.FromVersion != ev.ToVersion {
					m.changes = append(m.changes,
						fmt.Sprintf("%s %s → %s", ev.Package.Label(), ev.FromVersion, ev.ToVersion))
				}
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

// activeLabel names a running package in the progress line as
// "<name>:<provider>".
func activeLabel(p envkit.Package) string {
	if p.Provider == "" {
		return p.Label()
	}
	return p.Label() + ":" + p.Provider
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
	switch {
	case m.cancelling && !m.finished:
		b.WriteString("  " + warnStyle.Render("interrupting, waiting for the running command to stop (Ctrl+C again to force quit)") + "\n")
	case !m.finished:
		b.WriteString("  " + wizHelpStyle.Render("Ctrl+C: cancel") + "\n")
	}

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
			label := "already installed"
			if m.action == "upgrade" {
				label = "already at the latest version"
			}
			parts = append(parts, warnStyle.Render(fmt.Sprintf("%d %s", m.already, label)))
		}
		if m.skipped > 0 {
			parts = append(parts, warnStyle.Render(fmt.Sprintf("%d skipped", m.skipped)))
		}
		failedStr := fmt.Sprintf("%d failed", m.failed)
		if m.failed > 0 {
			failedStr = errStyle.Render(failedStr)
		}
		parts = append(parts, failedStr)
		if len(m.changes) > 0 {
			changes := slices.Clone(m.changes)
			slices.Sort(changes)
			b.WriteString("\n")
			for _, c := range changes {
				b.WriteString("  " + okStyle.Render("↑ "+c) + "\n")
			}
		}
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
) (interrupted bool, err error) {
	// The terminal is in raw mode while the progress view runs, so Ctrl+C
	// arrives as a key press instead of a signal. The model cancels ctx.
	ctx, cancel := context.WithCancel(cmd.Context())
	defer cancel()
	model := newBatchProgressModel(actionName, pkgs)
	model.cancel = cancel
	prog := tea.NewProgram(model, tea.WithInput(cmd.InOrStdin()), tea.WithOutput(cmd.OutOrStdout()))

	m.Progress = nil
	m.OnProgress = func(ev envkit.ProgressEvent) {
		prog.Send(batchProgressMsg(ev))
	}

	done := make(chan error, 1)
	go func() {
		err := action(m, ctx, pkgs)
		done <- err
		prog.Send(batchDoneMsg{err: err})
	}()

	if _, err := prog.Run(); err != nil {
		return false, err
	}
	if ctx.Err() != nil {
		// Force quit may leave the action running; do not wait for it.
		return true, nil
	}
	return false, <-done
}
