// Package util provides small, dependency-free path helpers shared across
// envkit packages.
//
// Purpose: centralizes user-home tilde expansion so path resolution and
// providers share one behavior without circular imports.
//
// Value: callers expand `~` and `~/...` without passing a home directory
// argument or repeating os.UserHomeDir error handling.
//
// Impact: used by envkit path discovery (ConfigFlag, EnvPath, XDGConfigHome).
// Because expansion resolves os.UserHomeDir directly, callers cannot override
// the home directory per call.
package util

import (
	"os"
	"path/filepath"
	"strings"
)

// ExpandTilde expands a leading `~` or `~/` in p to the current user's home
// directory from os.UserHomeDir.
//
// Purpose: lets users write home-relative paths (such as `~/dotfiles/envkit`)
// in flags, environment variables, and YAML values.
//
// Value: handles empty paths, bare `"~"`, `"~/subpath"`, and lookup failures
// safely without returning an error.
//
// Impact: called by envkit.SearchDirs, envkit.ResolvePackagesFile,
// envkit.ResolveConfigDir, and packages.PackagesFileCandidates. Returns p
// unchanged if os.UserHomeDir fails, if p does not start with `~`, or if p
// uses `~user/...` syntax (which is not supported).
//
// Why it exists: moved out of envkit/paths.go so packages outside envkit can
// reuse tilde expansion without duplicating os.UserHomeDir calls.
//
// Arguments:
//   - p: filesystem path; empty string returns `""`.
//
// Returns the expanded cleaned path when p is `"~"` or starts with `"~/"`, or
// p verbatim otherwise. Safe for concurrent use; reads the process home
// directory via os.UserHomeDir on each call.
//
// Examples:
//
//	util.ExpandTilde("~/dotfiles/envkit") // "/Users/alice/dotfiles/envkit"
//	util.ExpandTilde("~")                 // "/Users/alice"
//	util.ExpandTilde("/etc/hosts")        // "/etc/hosts"
//	util.ExpandTilde("~bob/file")         // "~bob/file" (unchanged)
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
