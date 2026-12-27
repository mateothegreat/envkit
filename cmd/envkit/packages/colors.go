package packages

import (
	"strconv"
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// providerColor maps a provider name to an ANSI SGR foreground color parameter
// used across `list`, `search`, `status`, `browse`, and `import`.
//
// Purpose: gives each built-in package manager a distinct visual color so rows
// and headers are scannable at a glance.
//
// Value: acts as the single color palette consumed by both raw ANSI writers
// ([colorizeText]) and lipgloss components ([browseProviderStyle]).
//
// Impact: must never return any red SGR code ("31", "91", "38;5;1", "38;5;9",
// "38;5;196"), enforced by TestProviderColorsAreNeverRed, because red is
// reserved for errors and "not installed" markers. Only basic foreground codes
// (30-37, 90-97) and 256-color `"38;5;N"` codes are parsed by
// [browseProviderStyle].
//
// Why it exists: storing SGR codes in one table avoids palette drift between
// plain ANSI output and lipgloss-styled tables/TUIs.
//
// Arguments:
//   - provider: provider name from [packages.Package.Provider].
//
// Returns an ANSI SGR parameter string (for example `"33"` or `"38;5;43"`),
// defaulting to `"37"` (white) for unknown providers.
//
// Examples:
//
//	code := providerColor("brew") // "33"
//	code = providerColor("git")   // "38;5;43"
func providerColor(provider string) string {
	switch provider {
	case "asdf":
		return "92" // bright green
	case "brew":
		return "33" // yellow
	case "go":
		return "34" // blue
	case "npm":
		return "96" // bright cyan
	case "pnpm":
		return "93" // bright yellow
	case "curl":
		return "94" // bright blue
	case "github":
		return "95" // bright magenta
	case "git":
		return "38;5;43" // teal (256-color); red is reserved for errors
	case "helm":
		return "36" // cyan
	case "macports":
		return "38;5;141" // lavender (256-color); red is reserved for errors
	case "uvx":
		return "35" // magenta
	case "docker":
		return "38;5;39" // azure (256-color)
	case "pip":
		return "32" // green
	}
	return "37" // white
}

// colorizeText wraps text in the ANSI SGR foreground escape from
// [providerColor] followed by a reset (`\x1b[0m`).
func colorizeText(provider, text string) string {
	code := providerColor(provider)
	return "\x1b[" + code + "m" + text + "\x1b[0m"
}

// browseProviderStyle returns a foreground-colored [lipgloss.Style] matching
// [providerColor] for use in [writeStyledTable], `browse`, and `import`.
//
// Purpose: bridges raw ANSI SGR codes from [providerColor] to lipgloss ANSI
// color indices so TUI views and styled tables render the same provider colors.
//
// Value: keeps a single source of truth for provider colors without requiring
// lipgloss callers to maintain a duplicate palette.
//
// Impact: translates SGR basic codes 30-37 to palette indices 0-7, bright codes
// 90-97 to 8-15, and `"38;5;N"` to index N; unrecognized formats fall back to
// index 7 (white). Adding a 24-bit RGB SGR code to [providerColor] would need
// matching parsing here.
//
// Arguments:
//   - provider: provider name from [packages.Package.Provider].
//
// Returns a [lipgloss.Style] with only Foreground set.
//
// Examples:
//
//	styled := browseProviderStyle("go").Render("go")
func browseProviderStyle(provider string) lipgloss.Style {
	sgr := providerColor(provider)
	idx := 7
	if n, ok := strings.CutPrefix(sgr, "38;5;"); ok {
		if v, err := strconv.Atoi(n); err == nil {
			idx = v
		}
	} else if code, err := strconv.Atoi(sgr); err == nil {
		switch {
		case code >= 30 && code <= 37:
			idx = code - 30
		case code >= 90 && code <= 97:
			idx = code - 90 + 8
		}
	}
	return lipgloss.NewStyle().Foreground(lipgloss.Color(strconv.Itoa(idx)))
}
