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

// writeStyledTable renders headers and rows to w as a single-line-per-row
// rounded-border table colored per row by provider.
//
// Purpose: gives `list`, `search`, and `status` aligned, color-coded tabular
// output that fits narrow terminals without wrapping rows or breaking borders.
//
// Value: sanitizes emoji/control characters via [sanitizeTableRows] and shrinks
// flexCol first via [fitFlexColumn] before letting lipgloss shrink other
// columns, keeping package names and statuses readable.
//
// Impact: writes the rendered table plus a trailing newline to w without
// mutating caller-owned rows. Queries terminal width via [terminalWidth];
// non-TTY writers render unconstrained natural widths.
//
// Why it exists: lipgloss tables shrink the widest columns uniformly when
// constrained by Width and misalign right borders when cells contain Unicode
// modifiers whose grapheme width disagrees with terminal wcwidth.
//
// Arguments:
//   - w: destination writer; terminal column width is queried when w is a TTY.
//   - headers: column titles.
//   - rows: cell values (one slice per row, matching headers length); never mutated.
//   - providers: provider name per row used to color row i via
//     [browseProviderStyle]; rows beyond len(providers) use uncolored cells.
//   - flexCol: zero-based column index to truncate first on narrow terminals,
//     or negative (such as -1) to disable flex truncation.
//
// Returns any write error from fmt.Fprintln.
//
// Examples:
//
//	err := writeStyledTable(out, []string{"NAME", "DESCRIPTION", "STATUS"},
//		[][]string{{"jq", "JSON processor", "installed"}},
//		[]string{"brew"}, 1)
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

// sanitizeTableRows returns a deep copy of rows with every cell passed through
// [sanitizeTableCell], leaving the input slice unmodified.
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

// sanitizeTableCell removes Unicode modifiers that cause terminal width
// disagreement and collapses control whitespace to single spaces.
//
// Purpose: keeps every rendered table row on one line with aligned right
// borders across terminals.
//
// Value: prevents package descriptions fetched from GitHub/npm/PyPI
// containing emoji sequences or newlines from skewing table borders.
//
// Impact: strips Zero-Width Joiners (`\u200D`) plus the immediately following
// non-space rune, variation selectors VS15/VS16 (`\uFE0E`/`\uFE0F`), combining
// enclosing keycap (`\u20E3`), Fitzpatrick skin-tone modifiers
// (`U+1F3FB..U+1F3FF`), and tag characters (`U+E0020..U+E007F`), and replaces
// `\n`, `\r`, and `\t` with ASCII space.
//
// Why it exists: lipgloss measures grapheme-cluster display width whereas
// wcwidth-based terminals (such as xterm.js and macOS Terminal) measure
// individual runes, causing right-border misalignment on composite emoji.
//
// Arguments:
//   - s: raw cell text.
//
// Returns the sanitized single-line cell string.
//
// Examples:
//
//	sanitizeTableCell("☁️ Live reload\nfor Go") // "☁ Live reload for Go"
//	sanitizeTableCell("dev 👨‍💻 tool")          // "dev 👨 tool"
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

// flexColumnMinWidth is the floor width (in terminal columns) for flexCol in
// [fitFlexColumn] before [writeStyledTable] lets other columns shrink too.
const flexColumnMinWidth = 12

// fitFlexColumn truncates cells in column flexCol with `"…"` so the rendered
// table fits within limit terminal columns.
//
// Purpose: absorbs terminal width pressure in a designated description column
// before sacrificing short identifying columns like NAME or STATUS.
//
// Value: calculates exact border and padding overhead (`1 + sum(width + 3)`)
// and copies only rows whose flexCol cell exceeds the remaining budget.
//
// Impact: clamps available flexCol width to at least [flexColumnMinWidth] and
// the width of headers[flexCol], so very narrow terminals still fall back to
// lipgloss table width capping in [writeStyledTable]. Never mutates rows.
//
// Arguments:
//   - headers: column header strings.
//   - rows: table rows; never mutated (only truncated rows are cloned).
//   - flexCol: valid index into headers (`0 <= flexCol < len(headers)`).
//   - limit: target terminal width in columns.
//
// Returns a slice of rows with oversized flexCol cells truncated via
// [ansi.Truncate].
//
// Constraints: caller must ensure `0 <= flexCol < len(headers)`.
//
// Examples:
//
//	fitted := fitFlexColumn([]string{"NAME", "DESCRIPTION", "STATUS"}, rows, 1, 70)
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

// terminalWidth returns the column width of w when it is a non-nil *os.File
// TTY, or 0 for non-terminal writers or when [term.GetSize] fails.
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
