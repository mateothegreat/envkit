// Package util provides small, dependency-free path helpers shared across
// envkit packages.
//
// Purpose: centralizes user-home tilde expansion and manifest/config directory
// discovery so path resolution is shared across envkit packages without
// circular imports or reimplementation.
//
// Value: callers expand `~` and `~/...` and resolve where envkit reads and
// writes packages.yaml from a single precedence chain covering CLI flags,
// environment variables, project-local .envkit directories, and user-level
// XDG/home defaults.
//
// Impact: used by envkit path discovery (ConfigFlag, EnvPath, XDGConfigHome)
// and every `envkit packages` subcommand (via Options.Resolve) and
// `envkit config path` (via PackagesFileCandidates). Changing precedence
// order or fallback rules alters which manifest existing users load.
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

// Configuration path defaults shared across discovery and CLI diagnostics.
// Changing either constant breaks existing user environments that set
// ENVKIT_PATH or store manifests under the standard filename.
const (
	// EnvPathVar names the environment variable specifying an explicit base
	// config directory or direct YAML manifest path (for example
	// `ENVKIT_PATH=~/dotfiles/envkit`).
	EnvPathVar = "ENVKIT_PATH"

	// DefaultPackagesFile is the manifest filename appended when resolving a
	// config directory and used as the relative fallback when no candidate
	// directory exists.
	DefaultPackagesFile = "packages.yaml"
)

// PathOptions configures how [SearchDirs], [ResolvePackagesFile],
// [ResolveConfigDir], and [PackagesFileCandidates] locate envkit configuration.
//
// Role and lifecycle: a value-type input struct constructed per resolution call
// (either from the process environment via [DefaultPathOptions] or directly in
// tests with isolated directories). It holds no resources and is safe to copy
// or reuse concurrently.
//
// Zero value: usable. Empty CWD and HomeDir fields are filled from os.Getwd
// and os.UserHomeDir during resolution; empty EnvPath and XDGConfigHome remain
// unset so tests can construct isolated inputs without mutating process env.
//
// Field invariants: ConfigFlag takes precedence over EnvPath, and either one
// bypasses default discovery through SearchDirs and CWD. Leading `~` in
// ConfigFlag, EnvPath, and XDGConfigHome is expanded via [ExpandTilde]
// (which reads os.UserHomeDir rather than HomeDir).
type PathOptions struct {
	// ConfigFlag is an explicit `--config` / `-c` directory or direct YAML file
	// path. Highest precedence; empty disables this override.
	ConfigFlag string
	// EnvPath is the ENVKIT_PATH directory or direct YAML file path. Used when
	// ConfigFlag is empty; empty disables this override.
	EnvPath string
	// CWD is the working directory used for `./.envkit`, upward `.envkit`
	// traversal, and the legacy `./packages.yaml` fallback. Empty defaults to
	// os.Getwd.
	CWD string
	// HomeDir is the home directory used to build `<HomeDir>/.envkit` and
	// `<HomeDir>/.config/envkit` in [SearchDirs] and the fallback in
	// [ResolveConfigDir]. Empty defaults to os.UserHomeDir. Note: tilde
	// expansion on ConfigFlag, EnvPath, and XDGConfigHome calls
	// [ExpandTilde], which queries os.UserHomeDir directly.
	HomeDir string
	// XDGConfigHome overrides the XDG base directory so
	// `<XDGConfigHome>/envkit` is searched ahead of `<HomeDir>/.config/envkit`.
	// Empty omits the XDG override entry.
	XDGConfigHome string
}

// DefaultPathOptions builds a [PathOptions] populated from the current process
// environment and an optional `--config` flag value.
//
// Purpose: centralizes reading ENVKIT_PATH, XDG_CONFIG_HOME, working directory,
// and user home directory so CLI entry points do not duplicate env lookups.
//
// Value: callers pass only the parsed flag string and receive a complete input
// ready for [ResolvePackagesFile], [ResolveConfigDir], or
// [PackagesFileCandidates].
//
// Impact: used by `envkit packages` (Options.Resolve) and `envkit config path`.
// Errors from os.Getwd and os.UserHomeDir are silently ignored, leaving CWD or
// HomeDir empty if unavailable.
//
// Arguments:
//   - configFlag: raw value of `--config` / `-c`; empty string means no CLI
//     override.
//
// Returns a [PathOptions] snapshot of the current process environment. Safe for
// concurrent use (reads only process environment and OS working/home dir).
//
// Examples:
//
//	opts := util.DefaultPathOptions("")
//	file := util.ResolvePackagesFile(opts)
//
//	opts = util.DefaultPathOptions("~/dotfiles/envkit")
//	resolved, candidates := util.PackagesFileCandidates(opts)
func DefaultPathOptions(configFlag string) PathOptions {
	cwd, _ := os.Getwd()
	home, _ := os.UserHomeDir()
	return PathOptions{
		ConfigFlag:    configFlag,
		EnvPath:       os.Getenv(EnvPathVar),
		CWD:           cwd,
		HomeDir:       home,
		XDGConfigHome: os.Getenv("XDG_CONFIG_HOME"),
	}
}

// SearchDirs builds the ordered list of config directories envkit searches
// when neither `--config` nor ENVKIT_PATH points at a manifest.
//
// The list answers one question: where should discovery look first? It starts
// with the project you are standing in and widens to your user-level config,
// so the closest manifest wins.
//
// # Walking outward from the working directory
//
// The search starts at the current directory and moves outward, one level at a
// time, until it reaches the user-level locations:
//
//  1. `<CWD>/.envkit` is checked first, so a project-local manifest always wins.
//  2. Each ancestor of CWD contributes its own `.envkit`, nearest first. The walk
//     stops before the filesystem root, so `/.envkit` is never searched.
//  3. `<HomeDir>/.envkit` is the first user-level directory.
//  4. The XDG location follows: `<XDGConfigHome>/envkit` (with a leading `~`
//     expanded), then `<HomeDir>/.config/envkit`.
//
// # Handling gaps and duplicates
//
// Empty inputs are skipped rather than treated as errors. An empty CWD or
// HomeDir is filled from the OS first, and an unset XDGConfigHome drops that
// step. Any directory that appears twice, such as HomeDir reached again by the
// ancestor walk, is kept only at its first (highest-priority) position.
//
// # What this function does not do
//
// It never touches the filesystem, so it is safe for concurrent use and can run
// without a manifest present. ConfigFlag and EnvPath are ignored here because
// those overrides are applied before this list is consulted.
//
// # Where the list is used
//
// [ResolvePackagesFile], [ResolveConfigDir], and [PackagesFileCandidates] probe
// these directories in order. `envkit config path` reports the same list, so
// diagnostics match what resolution actually does. Reordering the steps above
// changes which manifest wins in nested workspaces.
//
// Arguments:
//   - opts: path inputs. See [PathOptions] for field meanings.
//
// Returns cleaned directory paths in priority order, without duplicates.
//
// Examples:
//
//	dirs := util.SearchDirs(util.PathOptions{
//		CWD:     "/Users/alice/work/app",
//		HomeDir: "/Users/alice",
//	})
//	// []string{
//	//   "/Users/alice/work/app/.envkit",
//	//   "/Users/alice/work/.envkit",
//	//   "/Users/alice/.envkit",
//	//   "/Users/alice/.config/envkit",
//	// }
func SearchDirs(opts PathOptions) []string {
	opts = fillPathDefaults(opts)

	var dirs []string
	seen := make(map[string]bool)
	add := func(d string) {
		if d == "" {
			return
		}
		clean := filepath.Clean(d)
		if !seen[clean] {
			seen[clean] = true
			dirs = append(dirs, clean)
		}
	}

	// 1. `./.envkit` in CWD (first priority)
	if opts.CWD != "" {
		add(filepath.Join(opts.CWD, ".envkit"))
	}

	// 2. Recursively walk up from parent of CWD looking for `.envkit`.
	if opts.CWD != "" {
		dir := filepath.Dir(filepath.Clean(opts.CWD))
		for {
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			add(filepath.Join(dir, ".envkit"))
			dir = parent
		}
	}

	// 3. ~/.envkit
	if opts.HomeDir != "" {
		add(filepath.Join(opts.HomeDir, ".envkit"))
	}

	// 4. $XDG_CONFIG_HOME/envkit and ~/.config/envkit
	if opts.XDGConfigHome != "" {
		add(filepath.Join(ExpandTilde(opts.XDGConfigHome), "envkit"))
	}
	if opts.HomeDir != "" {
		add(filepath.Join(opts.HomeDir, ".config", "envkit"))
	}

	return dirs
}

// ResolvePackagesFile returns the packages YAML manifest path selected for
// opts according to envkit's precedence rules.
//
// Purpose: resolves a single manifest file path from explicit overrides or
// automatic directory discovery so all CLI subcommands operate on the same
// file.
//
// Value: callers avoid reimplementing directory-vs-file detection, tilde
// expansion, upward `.envkit` lookup, and legacy `./packages.yaml` fallbacks.
//
// Impact: invoked on every `envkit packages` command via Options.Resolve and
// reused by [PackagesFileCandidates]. Performs read-only os.Stat probes on
// candidate paths; never creates files or directories.
//
// Why it exists: `--config` and ENVKIT_PATH each accept either a base config
// directory or a direct YAML file path, unifying directory-based config and
// single-file overrides into one precedence chain.
//
// Arguments:
//   - opts: path inputs; empty CWD and HomeDir default to the current process
//     environment.
//
// Returns the resolved file path (which may not yet exist on disk) using this
// precedence:
//  1. opts.ConfigFlag (when non-empty): existing non-directory or `.yaml`/`.yml`
//     path as-is; otherwise `<ConfigFlag>/packages.yaml`. Wins even if missing.
//  2. opts.EnvPath (when non-empty): same directory-or-file rule. Wins even if
//     missing.
//  3. First directory in [SearchDirs] containing an existing `packages.yaml`.
//  4. `<CWD>/packages.yaml` when that file exists.
//  5. First existing directory in [SearchDirs] joined with `packages.yaml`, or
//     the bare relative path [DefaultPackagesFile] ("packages.yaml") if none
//     exist.
//
// Safe for concurrent use; result reflects filesystem state at call time.
//
// Examples:
//
//	path := util.ResolvePackagesFile(util.DefaultPathOptions(""))
//	path = util.ResolvePackagesFile(util.DefaultPathOptions("/tmp/custom.yaml"))
//	path = util.ResolvePackagesFile(util.PathOptions{
//		CWD:     "/Users/alice/repo",
//		HomeDir: "/Users/alice",
//	})
func ResolvePackagesFile(opts PathOptions) string {
	opts = fillPathDefaults(opts)

	if opts.ConfigFlag != "" {
		return resolveConfigTarget(ExpandTilde(opts.ConfigFlag), DefaultPackagesFile)
	}
	if opts.EnvPath != "" {
		return resolveConfigTarget(ExpandTilde(opts.EnvPath), DefaultPackagesFile)
	}

	searchDirs := SearchDirs(opts)
	for _, dir := range searchDirs {
		candidate := filepath.Join(dir, DefaultPackagesFile)
		if isRegularFile(candidate) {
			return candidate
		}
	}

	if opts.CWD != "" {
		cwdFile := filepath.Join(opts.CWD, DefaultPackagesFile)
		if isRegularFile(cwdFile) {
			return cwdFile
		}
	}

	for _, dir := range searchDirs {
		if isDir(dir) {
			return filepath.Join(dir, DefaultPackagesFile)
		}
	}

	return DefaultPackagesFile
}

// ResolveConfigDir returns the base directory for envkit configuration files
// using the same precedence as [ResolvePackagesFile].
//
// Purpose: locates the directory containing envkit's active configuration when
// a caller needs sibling config files rather than specifically `packages.yaml`.
//
// Value: normalizes both directory overrides and direct YAML file overrides
// (by taking filepath.Dir) into a single cleaned directory path.
//
// Impact: performs read-only os.Stat probes matching [ResolvePackagesFile]
// steps 1–5; never creates directories. Note: on the final fallback when no
// manifest or search directory exists, returns `<HomeDir>/.config/envkit` (or
// `"."` if HomeDir is empty), whereas [ResolvePackagesFile] returns bare
// `"packages.yaml"`.
//
// Arguments:
//   - opts: path inputs; empty CWD and HomeDir default to the current process
//     environment.
//
// Returns the cleaned config directory path (which may not yet exist on disk).
// Safe for concurrent use; result reflects filesystem state at call time.
//
// Examples:
//
//	dir := util.ResolveConfigDir(util.DefaultPathOptions(""))
//	dir = util.ResolveConfigDir(util.DefaultPathOptions("/tmp/custom.yaml")) // "/tmp"
func ResolveConfigDir(opts PathOptions) string {
	opts = fillPathDefaults(opts)

	if opts.ConfigFlag != "" {
		return resolveConfigDirTarget(ExpandTilde(opts.ConfigFlag))
	}
	if opts.EnvPath != "" {
		return resolveConfigDirTarget(ExpandTilde(opts.EnvPath))
	}

	searchDirs := SearchDirs(opts)
	for _, dir := range searchDirs {
		if isRegularFile(filepath.Join(dir, DefaultPackagesFile)) {
			return dir
		}
	}
	if opts.CWD != "" && isRegularFile(filepath.Join(opts.CWD, DefaultPackagesFile)) {
		return filepath.Clean(opts.CWD)
	}
	for _, dir := range searchDirs {
		if isDir(dir) {
			return dir
		}
	}
	if opts.HomeDir != "" {
		return filepath.Join(opts.HomeDir, ".config", "envkit")
	}
	return "."
}

// fillPathDefaults returns a copy of opts with empty CWD and HomeDir filled
// from os.Getwd and os.UserHomeDir (ignoring errors); EnvPath and
// XDGConfigHome are intentionally left untouched so callers can isolate tests.
func fillPathDefaults(opts PathOptions) PathOptions {
	if opts.CWD == "" {
		opts.CWD, _ = os.Getwd()
	}
	if opts.HomeDir == "" {
		opts.HomeDir, _ = os.UserHomeDir()
	}
	return opts
}

// resolveConfigTarget interprets an explicit override path p as a manifest file
// if it already exists as a non-directory or ends in `.yaml`/`.yml` (case-
// insensitive); otherwise it treats p as a directory and appends defaultFile.
func resolveConfigTarget(p, defaultFile string) string {
	if isRegularFile(p) {
		return p
	}
	if isDir(p) {
		return filepath.Join(p, defaultFile)
	}
	lower := strings.ToLower(p)
	if strings.HasSuffix(lower, ".yaml") || strings.HasSuffix(lower, ".yml") {
		return p
	}
	return filepath.Join(p, defaultFile)
}

// resolveConfigDirTarget mirrors resolveConfigTarget, returning filepath.Dir(p)
// for existing non-directories or `.yaml`/`.yml` paths and filepath.Clean(p)
// for directories.
func resolveConfigDirTarget(p string) string {
	if isRegularFile(p) {
		return filepath.Dir(p)
	}
	if isDir(p) {
		return filepath.Clean(p)
	}
	lower := strings.ToLower(p)
	if strings.HasSuffix(lower, ".yaml") || strings.HasSuffix(lower, ".yml") {
		return filepath.Dir(p)
	}
	return filepath.Clean(p)
}

// isRegularFile reports whether os.Stat succeeds for p and the target is not a
// directory (returns true for regular files, symlinks to files, and non-dir
// special files).
func isRegularFile(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && !fi.IsDir()
}

func isDir(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.IsDir()
}

// PathCandidate describes one manifest location inspected while resolving the
// active packages file.
//
// Role and lifecycle: immutable diagnostic record produced in precedence order
// by [PackagesFileCandidates] and rendered by `envkit config path`. The zero
// value represents an unset, unselected, missing candidate.
type PathCandidate struct {
	// Source identifies the lookup tier: "--config", [EnvPathVar], "search"
	// (an entry from [SearchDirs]), or "cwd" (`<CWD>/packages.yaml`).
	Source string
	// Path is the candidate packages file path, or empty when Source is
	// "--config" or [EnvPathVar] and that override is not set.
	Path string
	// Found reports whether Path currently exists on disk as a non-directory
	// entry. Always false when Path is empty.
	Found bool
	// Selected reports whether this candidate is the first entry matching the
	// path returned by [ResolvePackagesFile]. At most one candidate in a
	// returned slice has Selected == true.
	Selected bool
}

// PackagesFileCandidates returns the resolved packages file path alongside
// every candidate location consulted by [ResolvePackagesFile] in precedence
// order.
//
// Purpose: exposes the full resolution trace so users can diagnose why envkit
// picked (or failed to find) a particular manifest without guessing search
// order.
//
// Value: callers receive both the winning path and per-candidate existence and
// selection flags computed against the exact same rules as normal CLI runs.
//
// Impact: backs `envkit config path`. Performs read-only os.Stat probes for
// every non-empty candidate path.
//
// Why it exists: calling [ResolvePackagesFile] internally guarantees the
// diagnostic output cannot drift from actual resolution behavior.
//
// Arguments:
//   - opts: path inputs; empty CWD and HomeDir default to the current process
//     environment.
//
// Returns:
//   - resolved: the path returned by [ResolvePackagesFile](opts).
//   - candidates: ordered slice containing "--config", [EnvPathVar], each
//     [SearchDirs] directory + `/packages.yaml`, and `<CWD>/packages.yaml`
//     (when CWD is non-empty). Exactly one entry has Selected == true unless
//     resolution falls back to bare `"packages.yaml"` because no candidate
//     directory exists, in which case no entry is marked Selected.
//
// Safe for concurrent use; existence checks reflect filesystem state at call
// time.
//
// Examples:
//
//	resolved, cands := util.PackagesFileCandidates(util.DefaultPathOptions(""))
//	for _, c := range cands {
//		fmt.Printf("%-12s %-40s found=%t selected=%t\n", c.Source, c.Path, c.Found, c.Selected)
//	}
func PackagesFileCandidates(opts PathOptions) (string, []PathCandidate) {
	opts = fillPathDefaults(opts)
	resolved := ResolvePackagesFile(opts)

	var out []PathCandidate
	add := func(source, path string) {
		out = append(
			out,
			PathCandidate{Source: source, Path: path, Found: path != "" && isRegularFile(path)},
		)
	}

	config, env := "", ""
	if opts.ConfigFlag != "" {
		config = resolveConfigTarget(ExpandTilde(opts.ConfigFlag), DefaultPackagesFile)
	}
	if opts.EnvPath != "" {
		env = resolveConfigTarget(ExpandTilde(opts.EnvPath), DefaultPackagesFile)
	}
	add("--config", config)
	add(EnvPathVar, env)
	for _, dir := range SearchDirs(opts) {
		add("search", filepath.Join(dir, DefaultPackagesFile))
	}
	if opts.CWD != "" {
		add("cwd", filepath.Join(opts.CWD, DefaultPackagesFile))
	}

	// An explicit flag or ENVKIT_PATH wins even when its file is missing, so
	// the first candidate whose path equals the resolved path is the one used.
	for i := range out {
		if out[i].Path != "" && out[i].Path == resolved {
			out[i].Selected = true
			break
		}
	}
	return resolved, out
}
