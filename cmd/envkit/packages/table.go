package packages

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/lipgloss/table"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/term"
)

// writeStyledTable renders headers and rows as a bordered table whose columns
// are sized to their longest cell, so long names never shift later columns.
// Each row is colored with the color of its provider (providers[i] belongs to
// rows[i]).
//
// When the table is wider than the terminal attached to w, the flexCol column
// is truncated first (cells end in "…") so the other columns keep their full
// text. If that is not enough, or flexCol is negative, the widest columns are
// shortened instead. Every row stays on one line.
//
// Parameters:
//   - w: destination writer; its terminal width is used when w is a terminal.
//   - headers: column titles.
//   - rows: cell text, one slice per row, matching headers in length.
//   - providers: provider name per row, used to pick the row color.
//   - flexCol: index of the column to truncate first on narrow terminals, or
//     -1 for none.
func writeStyledTable(
	w io.Writer,
	headers []string,
	rows [][]string,
	providers []string,
	flexCol int,
) error {
	rows = sanitizeTableRows(rows)
	limit := terminalWidth(w)
	if limit > 0 && flexCol >= 0 && flexCol < len(headers) {
		rows = fitFlexColumn(headers, rows, flexCol, limit)
	}
	headerStyle := lipgloss.NewStyle().Bold(true).Padding(0, 1)
	cellStyle := lipgloss.NewStyle().Padding(0, 1)
	build := func(width int) *table.Table {
		t := table.New().
			Border(lipgloss.RoundedBorder()).
			BorderStyle(lipgloss.NewStyle().Foreground(lipgloss.Color("240"))).
			Headers(headers...).
			Rows(rows...).
			Wrap(false).
			StyleFunc(func(row, _ int) lipgloss.Style {
				if row == table.HeaderRow {
					return headerStyle
				}
				if row >= 0 && row < len(providers) {
					return cellStyle.Inherit(browseProviderStyle(providers[row]))
				}
				return cellStyle
			})
		if width > 0 {
			t = t.Width(width)
		}
		return t
	}

	out := build(0).String()
	if limit > 0 && lipgloss.Width(out) > limit {
		out = build(limit).String()
	}
	_, err := fmt.Fprintln(w, out)
	return err
}

// sanitizeTableRows returns a copy of rows with each cell passed through
// [sanitizeTableCell]. The input slice is not modified.
func sanitizeTableRows(rows [][]string) [][]string {
	out := make([][]string, len(rows))
	for i, r := range rows {
		cp := make([]string, len(r))
		for j, cell := range r {
			cp[j] = sanitizeTableCell(cell)
		}
		out[i] = cp
	}
	return out
}

// sanitizeTableCell strips Unicode modifiers whose display width disagrees
// between grapheme-cluster width (used by lipgloss) and wcwidth-based terminals
// (such as xterm.js and macOS Terminal), and replaces control whitespace with
// spaces so every table row stays on one line with aligned borders.
func sanitizeTableCell(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	skipNext := false
	for _, r := range s {
		switch {
		case r == '\u200D': // Zero-Width Joiner: drop joiner and following joined rune
			skipNext = true
			continue
		case r == '\uFE0E' || r == '\uFE0F': // Variation Selectors 15/16
			continue
		case r == '\u20E3': // Combining Enclosing Keycap
			continue
		case r >= 0x1F3FB && r <= 0x1F3FF: // Fitzpatrick skin tone modifiers
			continue
		case r >= 0xE0020 && r <= 0xE007F: // Tag characters (subdivision flags)
			continue
		}
		if skipNext {
			skipNext = false
			if r != ' ' {
				continue
			}
		}
		switch r {
		case '\n', '\r', '\t':
			b.WriteByte(' ')
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// flexColumnMinWidth is the narrowest a flex column is truncated to before
// other columns start shrinking as well.
const flexColumnMinWidth = 12

// fitFlexColumn returns rows with the flexCol cells truncated so the rendered
// table fits in limit terminal columns. Rows are copied; the input is not
// modified.
func fitFlexColumn(headers []string, rows [][]string, flexCol, limit int) [][]string {
	// Table structure: "│ col0 │ col1 │ ... │"
	// Each column costs: width + 2 padding + 1 right border.
	// Total: 1 (left border) + sum of (width + 3).
	used := 1
	for col, h := range headers {
		if col == flexCol {
			used += 3
			continue
		}
		width := lipgloss.Width(h)
		for _, r := range rows {
			if col < len(r) {
				width = max(width, lipgloss.Width(r[col]))
			}
		}
		used += width + 3
	}
	avail := max(limit-used, flexColumnMinWidth, lipgloss.Width(headers[flexCol]))
	out := make([][]string, len(rows))
	for i, r := range rows {
		out[i] = r
		if flexCol < len(r) && lipgloss.Width(r[flexCol]) > avail {
			out[i] = append([]string(nil), r...)
			out[i][flexCol] = ansi.Truncate(r[flexCol], avail, "…")
		}
	}
	return out
}

// terminalWidth returns the column count of the terminal attached to w, or 0
// when w is not a terminal.
func terminalWidth(w io.Writer) int {
	f, ok := w.(*os.File)
	if !ok || f == nil || !term.IsTerminal(f.Fd()) {
		return 0
	}
	width, _, err := term.GetSize(f.Fd())
	if err != nil {
		return 0
	}
	return width
}
