package packages

import (
	"strconv"
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// providerColor maps a provider name to an ANSI SGR foreground color code so
// rows from each package manager stand out visually in `packages list` and browse.
//
// Parameters:
//   - provider: provider name from [envkit.Package.Provider].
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
	case "pip":
		return "32" // green
	}
	return "37" // white
}

// colorizeText wraps text in the ANSI SGR foreground color assigned to
// provider by [providerColor].
//
// Parameters:
//   - provider: provider name used to select the color.
//   - text: line content to wrap in ANSI color escapes.
func colorizeText(provider, text string) string {
	code := providerColor(provider)
	return "\x1b[" + code + "m" + text + "\x1b[0m"
}

// browseProviderStyle returns the lipgloss style matching the provider color
// used by `packages list`. providerColor yields ANSI SGR parameters: basic
// codes (30-37 and 90-97), which map to lipgloss ANSI color indexes 0-7 and
// 8-15, or "38;5;N" for 256-color index N.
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
