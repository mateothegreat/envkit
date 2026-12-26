package util

import (
	"os"
	"path/filepath"
	"strings"
)

// ExpandTilde expands a leading tilde (~) in a path to the user's home directory.
// Returns the path unchanged if home directory cannot be determined or the path
// does not start with ~.
//
// Examples:
//   - "~/config/file.txt" → "/Users/alice/config/file.txt"
//   - "~" → "/Users/alice"
//   - "/absolute/path" → "/absolute/path" (unchanged)
//   - "relative/path" → "relative/path" (unchanged)
func ExpandTilde(p string) string {
	if p == "" {
		return p
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return p
	}
	if p == "~" {
		return home
	}
	if strings.HasPrefix(p, "~/") {
		return filepath.Join(home, p[2:])
	}
	return p
}
