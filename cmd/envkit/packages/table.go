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
func writeStyledTable(w io.Writer, headers []string, rows [][]string, providers []string, flexCol int) error {
	limit := terminalWidth(w)
	if limit > 0 && flexCol >= 0 && flexCol < len(headers) {
		rows = fitFlexColumn(headers, rows, flexCol, limit)
	}
	headerStyle := lipgloss.NewStyle().Bold(true).Padding(0, 1)
	cellStyle := lipgloss.NewStyle().Padding(0, 1)
	build := func() *table.Table {
		return table.New().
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
	}

	out := build().String()
	if limit > 0 {
		first, _, _ := strings.Cut(out, "\n")
		if lipgloss.Width(first) > limit {
			out = build().Width(limit).String()
		}
	}
	_, err := fmt.Fprintln(w, out)
	return err
}

// flexColumnMinWidth is the narrowest a flex column is truncated to before
// other columns start shrinking as well.
const flexColumnMinWidth = 12

// fitFlexColumn returns rows with the flexCol cells truncated so the rendered
// table fits in limit terminal columns. Rows are copied; the input is not
// modified.
func fitFlexColumn(headers []string, rows [][]string, flexCol, limit int) [][]string {
	// Each column costs its widest cell plus 2 padding cells and 1 border
	// cell; the table adds 1 closing border cell.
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
