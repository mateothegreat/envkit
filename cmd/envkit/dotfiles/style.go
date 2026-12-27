// File style.go provides the colored output shared by the `envkit dotfiles`
// subcommands: line messages, headings, and tables.
package dotfiles

import (
	"fmt"
	"io"
	"os"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/lipgloss/table"
	dfpkg "github.com/mateothegreat/envkit/envkit/dotfiles"
)

// Palette for dotfiles output. Colors follow the packages commands: green for
// success, red for failure, yellow for skipped or attention items, cyan for
// dry-run previews, and muted gray for notes.
var (
	styleOK      = lipgloss.NewStyle().Foreground(lipgloss.Color("42"))
	styleFail    = lipgloss.NewStyle().Foreground(lipgloss.Color("196")).Bold(true)
	styleWarn    = lipgloss.NewStyle().Foreground(lipgloss.Color("220"))
	styleSkip    = lipgloss.NewStyle().Foreground(lipgloss.Color("214"))
	styleDryRun  = lipgloss.NewStyle().Foreground(lipgloss.Color("81"))
	styleNote    = lipgloss.NewStyle().Foreground(lipgloss.Color("245"))
	styleSummary = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("39"))
	styleHeading = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("213"))
	styleName    = lipgloss.NewStyle().Bold(true)
	styleHeader  = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("245")).Padding(0, 1)
	styleCell    = lipgloss.NewStyle().Padding(0, 1)
	styleProvide = lipgloss.NewStyle().Foreground(lipgloss.Color("81"))
	styleBorder  = lipgloss.NewStyle().Foreground(lipgloss.Color("240"))
	styleTime    = lipgloss.NewStyle().Foreground(lipgloss.Color("240"))
)

// timestampLayout is the date and time written before each line of a printer
// that has timestamps enabled.
const timestampLayout = "2006-01-02 15:04:05"

// printer writes styled messages and tables to w. When color is off every
// style is replaced by a plain style, so piped output and logs contain no
// escape codes but keep the same text, markers, and layout.
type printer struct {
	w     io.Writer
	color bool
	// now, when set, makes every line start with the current date and time.
	now func() time.Time
}

// newPrinter returns a printer for w. Color is enabled only when NO_COLOR is
// unset and w is a terminal.
//
// Purpose: keeps ANSI escapes out of pipes, files, and CI logs.
//
// Value: every dotfiles command formats through one place, so the palette and
// the color rule cannot drift between commands.
//
// Impact: only styling changes; the caller still decides the text.
func newPrinter(w io.Writer) printer {
	return printer{w: w, color: colorEnabled(w)}
}

// colorEnabled reports whether ANSI colors should be written to w.
func colorEnabled(w io.Writer) bool {
	if os.Getenv("NO_COLOR") != "" {
		return false
	}
	return isTTY(w)
}

// style returns s when color is on. Otherwise it drops foreground color and
// bold but keeps layout such as padding, so plain tables stay readable.
func (p printer) style(s lipgloss.Style) lipgloss.Style {
	if p.color {
		return s
	}
	return s.UnsetForeground().UnsetBold()
}

// withTimestamps returns a copy of p that starts every line with the date and
// time in dark gray. Watch mode uses it, because its messages arrive over a
// long time and the time shows when each change was applied.
func (p printer) withTimestamps() printer {
	p.now = time.Now
	return p
}

func (p printer) line(s lipgloss.Style, format string, args ...any) {
	msg := p.style(s).Render(fmt.Sprintf(format, args...))
	if p.now != nil {
		msg = p.style(styleTime).Render(p.now().Format(timestampLayout)) + " " + msg
	}
	fmt.Fprintln(p.w, msg)
}

// ok prints a successful step, prefixed with a check mark.
func (p printer) ok(format string, args ...any) { p.line(styleOK, "✓ "+format, args...) }

// fail prints a failed step, prefixed with a cross.
func (p printer) fail(format string, args ...any) { p.line(styleFail, "✗ "+format, args...) }

// warn prints an attention item, prefixed with a warning sign.
func (p printer) warn(format string, args ...any) { p.line(styleWarn, "⚠ "+format, args...) }

// skip prints an item that was left unchanged, prefixed with a dash.
func (p printer) skip(format string, args ...any) { p.line(styleSkip, "- "+format, args...) }

// dryRun prints a step that would run under --dry-run.
func (p printer) dryRun(format string, args ...any) { p.line(styleDryRun, format, args...) }

// note prints supporting information such as hints and already-done items.
func (p printer) note(format string, args ...any) { p.line(styleNote, format, args...) }

// summary prints the closing line of a command.
func (p printer) summary(format string, args ...any) { p.line(styleSummary, format, args...) }

// heading prints a section title.
func (p printer) heading(format string, args ...any) { p.line(styleHeading, format, args...) }

// statusStyle colors a dotfile status: linked and copied are green, unlinked
// and drift need attention (yellow), missing and error are red.
func statusStyle(status dfpkg.Status) lipgloss.Style {
	switch status {
	case dfpkg.StatusLinked, dfpkg.StatusCopied:
		return styleOK
	case dfpkg.StatusUnlinked, dfpkg.StatusDrift:
		return styleWarn
	case dfpkg.StatusMissing, dfpkg.StatusError:
		return styleFail
	}
	return styleNote
}

// table renders headers and rows as a bordered-by-rule table. cellStyle, when
// non-nil, returns the style for the cell at (row, col); row is the index into
// rows, and the header row is not passed to it.
func (p printer) table(headers []string, rows [][]string, cellStyle func(row, col int) lipgloss.Style) {
	t := table.New().
		Border(lipgloss.NormalBorder()).
		BorderStyle(p.style(styleBorder)).
		Headers(headers...).
		Rows(rows...).
		StyleFunc(func(row, col int) lipgloss.Style {
			if row == table.HeaderRow {
				return p.style(styleHeader)
			}
			if cellStyle != nil {
				return p.style(styleCell).Inherit(p.style(cellStyle(row, col)))
			}
			return p.style(styleCell)
		})
	fmt.Fprintln(p.w, t.Render())
}
