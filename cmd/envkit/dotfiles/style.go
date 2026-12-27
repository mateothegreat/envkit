// Package style provides the colored output shared by the `envkit dotfiles`
// subcommands: line messages with status markers, section headings, and
// data tables. All text routes through one [printer], so changes to colors,
// markers, and layout apply uniformly to every command.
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

// timestampLayout is the date and time format written before each line when
// timestamps are enabled in a printer.
const timestampLayout = "2006-01-02 15:04:05"

// printer formats and writes styled status messages and tables to a writer.
//
// When an interactive terminal is available and NO_COLOR is unset, messages
// and table borders use a fixed color palette (green for success, red for
// failure, yellow for warnings, cyan for dry-run, gray for notes). When output
// is piped or NO_COLOR is set, all colors are stripped but layout and markers
// (✓, ✗, ⚠, -) stay intact, so plain text logs remain readable.
//
// Every dotfiles subcommand (pull, install, uninstall, status, sync, etc.)
// writes its output through one printer, so the palette and layout cannot
// drift between commands, and future changes to colors or markers update all
// commands at once. The printer is not thread-safe.
type printer struct {
	// w is the destination writer for all output lines.
	w io.Writer
	// color is true when ANSI escape codes should be rendered, false when output
	// goes to a file or pipe and NO_COLOR is set or w is not a terminal.
	color bool
	// now is a function that returns the current time, or nil when timestamps
	// are disabled. When set, every line is prefixed with the time in dark gray.
	now func() time.Time
}

// newPrinter returns a printer for w.
//
// Colors are enabled only when NO_COLOR is unset and w is an *os.File
// connected to a terminal; otherwise all ANSI escape codes are stripped. This
// keeps logs and piped output plain while letting interactive commands show
// the full color palette. Every dotfiles command uses this single entry point
// to initialize its printer, so the color rule is applied consistently and can
// be changed in one place.
//
// Arguments:
//   - w (io.Writer): the destination for all output from the printer.
//
// Returns a printer with color enabled or disabled based on NO_COLOR and
// whether w is a terminal.
//
// Examples:
//
// ```go
//
//	p := newPrinter(os.Stderr)        // color on if stderr is a terminal
//	p := newPrinter(&buf)              // color off; buf is bytes.Buffer
//	os.Setenv("NO_COLOR", "1")
//	p := newPrinter(os.Stderr)        // color off; NO_COLOR is set
//
// ```
//
// References:
//   - [pull.go newPullCmd]: initializes a printer for each pull command.
//   - [install.go newInstallCmd]: initializes a printer for each install command.
//   - [uninstall.go newUninstallCmd]: initializes a printer for each uninstall command.
//   - [status.go renderStatus]: initializes a printer to render the status table.
//   - [sync.go watchSync]: initializes a printer for each sync command.
//   - [push.go newPushCmd]: initializes a printer for each push command.
//   - [doctor.go newDoctorCmd]: initializes a printer for each doctor command.
//   - [browse.go newBrowseCmd]: initializes a printer for the browse command.
//   - [list.go renderList]: initializes a printer to render the list table.
//   - [delete.go newDeleteCmd]: initializes a printer for each delete command.
//   - [add.go newAddCmd]: initializes a printer for the add command.
//   - [edit.go newEditCmd]: initializes a printer for the edit command.
//   - [render_test.go TestRender*]: test cases instantiate printers with buffers.
//   - [watch_test.go TestWatch*]: test cases instantiate printers with buffers.
//   - [sync_test.go TestSync*]: test cases instantiate printers with buffers.
func newPrinter(w io.Writer) printer {
	return printer{w: w, color: colorEnabled(w)}
}

// colorEnabled reports whether ANSI colors should be rendered.
//
// Colors are enabled when both NO_COLOR environment variable is unset and w
// is an *os.File connected to a terminal (a TTY). If either condition fails,
// colors are disabled; output to pipes, files, or when NO_COLOR is set will
// all be plain text.
//
// Arguments:
//   - w (io.Writer): the destination writer.
//
// Returns true if w is a terminal and NO_COLOR is unset; false otherwise.
//
// Examples:
//
// ```go
//
//	colorEnabled(os.Stderr)                    // true if stderr is a TTY
//	colorEnabled(&buf)                         // false; buf is bytes.Buffer
//	os.Setenv("NO_COLOR", "1")
//	colorEnabled(os.Stderr)                    // false; NO_COLOR is set
//
// ```
//
// References:
//   - [newPrinter]: calls colorEnabled to initialize the color setting.
func colorEnabled(w io.Writer) bool {
	if os.Getenv("NO_COLOR") != "" {
		return false
	}
	return isTTY(w)
}

// style returns s with colors applied if color mode is on, or with colors
// stripped if color mode is off.
//
// When color is enabled, the style is returned unchanged, preserving
// foreground color, bold weight, and layout. When color is disabled, the
// foreground color and bold weight are removed but layout (padding, borders)
// is preserved, so tables remain structured and readable as plain text.
//
// Arguments:
//   - s (lipgloss.Style): the style to apply or strip.
//
// Returns s unchanged if color is on; returns s with foreground color and
// bold weight removed if color is off.
//
// Examples:
//
// ```go
//
//	p := printer{w: os.Stderr, color: true}
//	s := p.style(styleOK)                  // ✓ in green if color is on
//	p.color = false
//	s := p.style(styleOK)                  // ✓ in black if color is off
//
// ```
//
// References:
//   - [line]: applies style to format the message text.
//   - [table]: applies style to table headers, cells, and borders.
//   - [ok, fail, warn, skip, dryRun, note, summary, heading]: all call line,
//     which calls style.
func (p printer) style(s lipgloss.Style) lipgloss.Style {
	if p.color {
		return s
	}
	return s.UnsetForeground().UnsetBold()
}

// withTimestamps returns a copy of p that prepends the current date and time
// to every line.
//
// When a printer is long-running (watch mode, sync mode), each message is
// prefixed with the time it was printed in dark gray, so a user reading output
// can see when each change occurred. The printer itself is not modified; a new
// copy with timestamps enabled is returned, leaving the original unchanged.
//
// Returns a new printer with the same w and color setting, but with time stamps enabled.
//
// Examples:
//
// ```go
//
//	p := newPrinter(os.Stderr)
//	p = p.withTimestamps()                 // future lines include timestamps
//	p.ok("file installed")                 // 2006-01-02 15:04:05 ✓ file installed
//
// ```
//
// References:
//   - [watch.go watchProfile]: enables timestamps when monitoring for changes.
//   - [sync.go watchSync]: enables timestamps when syncing changes.
//   - [render_test.go TestRenderWithTimestamps]: verifies that timestamps
//     are prepended when enabled.
func (p printer) withTimestamps() printer {
	p.now = time.Now
	return p
}

// line writes a formatted message to p.w with optional timestamp prefix and
// style applied.
//
// The message is formatted using fmt.Sprintf with format and args, rendered
// through the style s (preserving or stripping colors based on the color
// setting), and written to p.w as a single line. If timestamps are enabled,
// the current time is prepended in dark gray before the message.
//
// Arguments:
//   - s (lipgloss.Style): the lipgloss style to apply to the message.
//   - format (string): printf-style format string for the message text.
//   - args (...any): values for format specifiers in format.
//
// Examples:
//
// ```go
//
//	p := newPrinter(os.Stderr)
//	p.line(styleOK, "✓ %s", "done")        // ✓ done (green if color is on)
//	p = p.withTimestamps()
//	p.line(styleOK, "✓ %s", "done")        // 2006-01-02 15:04:05 ✓ done (green if color is on)
//
// ```
//
// References:
//   - [ok, fail, warn, skip, dryRun, note, summary, heading]: all delegate
//     to line with their own marker and style.
func (p printer) line(s lipgloss.Style, format string, args ...any) {
	msg := p.style(s).Render(fmt.Sprintf(format, args...))
	if p.now != nil {
		msg = p.style(styleTime).Render(p.now().Format(timestampLayout)) + " " + msg
	}
	fmt.Fprintln(p.w, msg)
}

// ok writes a message prefixed with a green check mark.
//
// Use ok when an operation completed successfully: a dotfile was installed,
// pulled, or synced. The check mark (✓) stands out in a stream of output and
// signals success to the user.
//
// Arguments:
//   - format (string): printf-style format string for the message, without
//     marker or newline, as for [fmt.Sprintf].
//   - args (...any): values for format specifiers in format.
//
// Examples:
//
// ```go
//
//	p.ok("my-dotfiles: cloned")            // ✓ my-dotfiles: cloned (green)
//
// ```
//
// References:
//   - [pull.go]: uses ok to report successful clones and pulls.
//   - [install.go]: uses ok to report installed dotfiles.
//   - [sync.go]: uses ok to report synced changes.
//   - [watch.go]: uses ok to report re-installed rules during watch mode.
func (p printer) ok(format string, args ...any) { p.line(styleOK, "✓ "+format, args...) }

// fail writes a message prefixed with a bold red cross.
//
// Use fail when an operation did not complete: a dotfile could not be cloned,
// pulled, installed, or verified. The cross (✗) in bold red signals failure
// and demands attention in a stream of output.
//
// Arguments:
//   - format (string): printf-style format string for the message, without
//     marker or newline, as for [fmt.Sprintf].
//   - args (...any): values for format specifiers in format.
//
// Examples:
//
// ```go
//
//	p.fail("my-dotfiles: %v", err)         // ✗ my-dotfiles: <error> (bold red)
//
// ```
//
// References:
//   - [pull.go]: uses fail to report clone and pull errors.
//   - [install.go]: uses fail to report install errors.
//   - [sync.go]: uses fail to report sync errors.
//   - [watch.go]: uses fail to report re-install failures during watch mode.
func (p printer) fail(format string, args ...any) { p.line(styleFail, "✗ "+format, args...) }

// warn writes a message prefixed with a yellow warning sign.
//
// Use warn when something went wrong but the command continued anyway: a
// target already exists and was left untouched, a source is not readable,
// or a subcommand raised a concern that does not block progress. The warning
// sign (⚠) in yellow signals caution without stopping work.
//
// Arguments:
//   - format (string): printf-style format string for the message, without
//     marker or newline, as for [fmt.Sprintf].
//   - args (...any): values for format specifiers in format.
//
// Examples:
//
// ```go
//
//	p.warn("cannot watch %s: %v", path, err)  // ⚠ cannot watch <path>: <error> (yellow)
//
// ```
//
// References:
//   - [watch.go]: uses warn to report unwatchable paths during watch mode.
func (p printer) warn(format string, args ...any) { p.line(styleWarn, "⚠ "+format, args...) }

// skip writes a message prefixed with a dash, indicating an unchanged item.
//
// Use skip when a target already exists and matches the source, or when a
// dotfile is not applicable to the selected profile and is left alone. The
// dash (-) in orange signals that an item was checked and found to be up to
// date, so no work occurred.
//
// Arguments:
//   - format (string): printf-style format string for the message, without
//     marker or newline, as for [fmt.Sprintf].
//   - args (...any): values for format specifiers in format.
//
// Examples:
//
// ```go
//
//	p.skip("my-dotfiles: %s", ".zshrc already linked")  // - my-dotfiles: .zshrc already linked (orange)
//
// ```
//
// References:
//   - [pull.go]: uses skip to report skipped (up-to-date) dotfiles.
//   - [watch.go]: uses skip to report skipped rule installations.
func (p printer) skip(format string, args ...any) { p.line(styleSkip, "- "+format, args...) }

// dryRun writes a message in cyan, indicating it would run under --dry-run.
//
// Use dryRun when a command is in dry-run mode and would perform an action
// but is not. The cyan color distinguishes dry-run output from actual work,
// so users can preview what would happen before confirming with the real run.
//
// Arguments:
//   - format (string): printf-style format string for the message, without
//     newline, as for [fmt.Sprintf].
//   - args (...any): values for format specifiers in format.
//
// Examples:
//
// ```go
//
//	p.dryRun("[dry-run] copy %s -> %s", src, dst)  // [dry-run] copy <src> -> <dst> (cyan)
//
// ```
//
// References:
//   - [watch.go]: uses dryRun in dry-run mode to preview what would be installed.
func (p printer) dryRun(format string, args ...any) { p.line(styleDryRun, format, args...) }

// note writes a message in dark gray, indicating supporting information.
//
// Use note for context, hints, and status updates that do not require action:
// "file already up to date," "installing from ~/dotfiles," "10 files installed."
// The muted gray color makes notes stand out less than success, failure, or
// warning messages, so they do not distract from the main outcomes.
//
// Arguments:
//   - format (string): printf-style format string for the message, without
//     newline, as for [fmt.Sprintf].
//   - args (...any): values for format specifiers in format.
//
// Examples:
//
// ```go
//
//	p.note("watching %s for changes", source)  // watching <source> for changes (gray)
//
// ```
//
// References:
//   - [pull.go]: uses note to report commits in pulled branches.
//   - [watch.go]: uses note to report watched paths and detected changes.
//   - [sync.go]: uses note to report watched entries and committed changes.
func (p printer) note(format string, args ...any) { p.line(styleNote, format, args...) }

// summary writes a message in bold cyan, indicating the final outcome of a
// command.
//
// Use summary for the last line of a command to report counts: "installed 3,
// skipped 2, failed 0." The bold cyan color makes the summary stand out as
// important while remaining friendly compared to failure messages.
//
// Arguments:
//   - format (string): printf-style format string for the message, without
//     newline, as for [fmt.Sprintf].
//   - args (...any): values for format specifiers in format.
//
// Examples:
//
// ```go
//
//	p.summary("Summary: %d pulled, %d cloned, %d failed", 5, 1, 2)  // Summary: 5 pulled, 1 cloned, 2 failed (bold cyan)
//
// ```
//
// References:
//   - [pull.go]: prints summary counts after pulling all dotfiles.
//   - [install.go]: prints summary counts after installing rules.
//   - [uninstall.go]: prints summary counts after uninstalling dotfiles.
func (p printer) summary(format string, args ...any) { p.line(styleSummary, format, args...) }

// heading writes a message in bold pink, indicating a section title.
//
// Use heading to mark the beginning of a logical section: "Pulling dotfiles..."
// or "Watching for changes...". The bold pink color and position at the start
// of output make headings stand out as logical breaks.
//
// Arguments:
//   - format (string): printf-style format string for the heading text, without
//     newline, as for [fmt.Sprintf].
//   - args (...any): values for format specifiers in format.
//
// Examples:
//
// ```go
//
//	p.heading("Pulling dotfiles...")  // Pulling dotfiles... (bold pink)
//
// ```
//
// References:
//   - [pull.go]: prints heading before pulling all dotfiles.
//   - [install.go]: prints heading before installing rules.
//   - [uninstall.go]: prints heading before uninstalling dotfiles.
func (p printer) heading(format string, args ...any) { p.line(styleHeading, format, args...) }

// statusStyle returns the lipgloss style for rendering a dotfile status cell
// in a table.
//
// Status cells in dotfiles tables are colored to reflect the dotfile's current
// state: green for healthy states (linked or copied as expected), yellow for
// states that need attention (unlinked or drifted from source), red for error
// states (missing or error), and gray for unknown statuses. This allows users
// to quickly scan a table and spot problems.
//
// Arguments:
//   - status (dfpkg.Status): a dotfile status constant (StatusLinked,
//     StatusCopied, StatusUnlinked, StatusDrift, StatusMissing, StatusError, etc.).
//
// Returns the lipgloss style for rendering that status: styleOK (green) for
// linked and copied; styleWarn (yellow) for unlinked and drift; styleFail
// (red) for missing and error; styleNote (gray) for unknown statuses.
//
// Examples:
//
// ```go
//
//	s := statusStyle(dfpkg.StatusLinked)   // styleOK (green)
//	s := statusStyle(dfpkg.StatusDrift)    // styleWarn (yellow)
//	s := statusStyle(dfpkg.StatusMissing)  // styleFail (red)
//
// ```
//
// References:
//   - [status.go renderStatus]: uses statusStyle to color status cells when
//     rendering the dotfiles status table.
//   - [list.go renderList]: uses statusStyle to color status cells when
//     rendering the dotfiles list table.
//   - [render_test.go TestStatusStyle]: verifies statusStyle returns the
//     correct style for each status constant.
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

// table renders headers and rows as a bordered table with optional per-cell
// styling.
//
// A table is rendered with a plain-text border (a single box drawn in Unicode),
// headers in dark gray bold, and cells padded with spaces. The border and cell
// text are styled (or stripped of color) based on the color setting, so tables
// remain readable as plain text in logs and pipes. If cellStyle is not nil, it
// is called for each data cell to determine an additional style to merge with
// the base cell style; this allows per-row or per-column styling (for example,
// coloring status cells by their content).
//
// Arguments:
//   - headers ([]string): column titles, rendered in dark gray bold at the top.
//   - rows ([][]string): table data as strings, one row per slice. All rows
//     should have the same number of cells as headers.
//   - cellStyle (func(row, col int) lipgloss.Style): optional function that
//     returns the style for cell (row, col). Row indices are 0-based and exclude
//     the header row; col indices are 0-based and correspond to headers. If
//     cellStyle is nil, all cells get the default cell style (white padding).
//     If cellStyle is set, its result is merged with the base cell style so
//     foreground color from cellStyle is applied.
//
// Examples:
//
// ```go
//
//	p := newPrinter(os.Stderr)
//	p.table(
//	  []string{"NAME", "STATUS", "TARGET"},
//	  [][]string{
//	    {"my-dotfiles", "linked", "~/.dotfiles"},
//	    {"config", "unlinked", "~/.config"},
//	  },
//	  func(row, col int) lipgloss.Style {
//	    if col == 1 {  // color the STATUS column
//	      return statusStyle(dfpkg.Status(rows[row][col]))
//	    }
//	    return lipgloss.NewStyle()
//	  },
//	)
//	// Output:
//	// ┌─────────────┬────────┬──────────────┐
//	// │ NAME        │ STATUS │ TARGET       │
//	// ├─────────────┼────────┼──────────────┤
//	// │ my-dotfiles │ linked │ ~/.dotfiles  │
//	// │ config      │ unlink │ ~/.config    │
//	// └─────────────┴────────┴──────────────┘
//
// ```
//
// References:
//   - [status.go renderStatus]: renders dotfiles status as a table with status
//     cells colored by statusStyle.
//   - [list.go renderList]: renders dotfiles list as a table with status cells
//     colored by statusStyle.
//   - [render_test.go TestRender*]: test cases verify table rendering with and
//     without custom cell styling.
func (p printer) table(
	headers []string,
	rows [][]string,
	cellStyle func(row, col int) lipgloss.Style,
) {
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
