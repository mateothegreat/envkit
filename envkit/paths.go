package envkit

import (
	"os"
	"path/filepath"
	"strings"
)

const (
	// EnvPathVar names the environment variable specifying the base directory
	// for envkit configuration files (for example `ENVKIT_PATH=~/dotfiles/envkit`).
	EnvPathVar = "ENVKIT_PATH"

	// DefaultPackagesFile is the default packages manifest filename looked up
	// inside a resolved envkit config directory.
	DefaultPackagesFile = "packages.yaml"
)

// PathOptions configures how [ResolveConfigDir] and [ResolvePackagesFile]
// locate the envkit base config directory and packages manifest.
//
// Zero-valued environment/filesystem fields (CWD, HomeDir) are populated from
// the current process environment when calling [ResolveConfigDir] or
// [ResolvePackagesFile]. Use [DefaultPathOptions] to also populate EnvPath and
// XDGConfigHome from os.Getenv.
type PathOptions struct {
	// FileFlag is an explicit `--file` / `-f` packages file path.
	FileFlag string
	// ConfigFlag is an explicit `--config` / `-c` base config directory (or
	// direct YAML file path).
	ConfigFlag string
	// EnvPath is the value of ENVKIT_PATH (base config directory, or direct
	// YAML file path).
	EnvPath string
	// CWD is the starting working directory for upward `.envkit` discovery.
	CWD string
	// HomeDir is the user's home directory used to expand `~` and resolve
	// `~/.envkit` and `~/.config/envkit`.
	HomeDir string
	// XDGConfigHome optionally overrides the base XDG config directory
	// (`<XDGConfigHome>/envkit`); `~/.config/envkit` is also checked when it
	// differs.
	XDGConfigHome string
}

// DefaultPathOptions builds a [PathOptions] populated from the current process
// environment (ENVKIT_PATH, XDG_CONFIG_HOME, os.Getwd, and os.UserHomeDir)
// combined with any CLI `--file` and `--config` flag values.
func DefaultPathOptions(fileFlag, configFlag string) PathOptions {
	cwd, _ := os.Getwd()
	home, _ := os.UserHomeDir()
	return PathOptions{
		FileFlag:      fileFlag,
		ConfigFlag:    configFlag,
		EnvPath:       os.Getenv(EnvPathVar),
		CWD:           cwd,
		HomeDir:       home,
		XDGConfigHome: os.Getenv("XDG_CONFIG_HOME"),
	}
}

// SearchDirs returns the ordered, deduplicated list of default config
// directories searched when neither `--file`, `--config`, nor `ENVKIT_PATH` is
// explicitly provided:
//
//  1. `<dir>/.envkit` walking recursively up from CWD to the filesystem root
//     (covering `./.envkit`, `../.envkit`, ..., and `~/.envkit` when inside $HOME).
//  2. `~/.envkit` (when not already visited during the upward walk).
//  3. `$XDG_CONFIG_HOME/envkit` (when XDG_CONFIG_HOME is set) and
//     `~/.config/envkit`.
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

	// 1. Recursively walk up from CWD looking for `.envkit`.
	if opts.CWD != "" {
		dir := filepath.Clean(opts.CWD)
		for {
			add(filepath.Join(dir, ".envkit"))
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}

	// 2. ~/.envkit
	if opts.HomeDir != "" {
		add(filepath.Join(opts.HomeDir, ".envkit"))
	}

	// 3. $XDG_CONFIG_HOME/envkit and ~/.config/envkit
	if opts.XDGConfigHome != "" {
		add(filepath.Join(expandTilde(opts.XDGConfigHome, opts.HomeDir), "envkit"))
	}
	if opts.HomeDir != "" {
		add(filepath.Join(opts.HomeDir, ".config", "envkit"))
	}

	return dirs
}

// ResolvePackagesFile determines the packages YAML file path according to the
// following precedence:
//
//  1. Explicit `--file` / `-f` (`opts.FileFlag`).
//  2. Explicit `--config` / `-c` (`opts.ConfigFlag`): directory -> `<dir>/packages.yaml`,
//     or direct file path if it is an existing file or ends in `.yaml`/`.yml`.
//  3. `ENVKIT_PATH` (`opts.EnvPath`): same directory-or-file rule.
//  4. Default search via [SearchDirs] (recursive upward `.envkit/` from CWD,
//     `~/.envkit/`, `~/.config/envkit/`), picking the first directory
//     containing `packages.yaml`.
//  5. `./packages.yaml` in CWD if present (backwards-compatible repo root fallback).
//  6. First existing directory in [SearchDirs] + `/packages.yaml`, or
//     `"packages.yaml"` if none exist.
func ResolvePackagesFile(opts PathOptions) string {
	opts = fillPathDefaults(opts)

	if opts.FileFlag != "" {
		return expandTilde(opts.FileFlag, opts.HomeDir)
	}
	if opts.ConfigFlag != "" {
		return resolveConfigTarget(expandTilde(opts.ConfigFlag, opts.HomeDir), DefaultPackagesFile)
	}
	if opts.EnvPath != "" {
		return resolveConfigTarget(expandTilde(opts.EnvPath, opts.HomeDir), DefaultPackagesFile)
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

// ResolveConfigDir returns the resolved base directory for envkit config files
// following the same precedence as [ResolvePackagesFile].
func ResolveConfigDir(opts PathOptions) string {
	opts = fillPathDefaults(opts)

	if opts.FileFlag != "" {
		return filepath.Dir(expandTilde(opts.FileFlag, opts.HomeDir))
	}
	if opts.ConfigFlag != "" {
		return resolveConfigDirTarget(expandTilde(opts.ConfigFlag, opts.HomeDir))
	}
	if opts.EnvPath != "" {
		return resolveConfigDirTarget(expandTilde(opts.EnvPath, opts.HomeDir))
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

func fillPathDefaults(opts PathOptions) PathOptions {
	if opts.CWD == "" {
		opts.CWD, _ = os.Getwd()
	}
	if opts.HomeDir == "" {
		opts.HomeDir, _ = os.UserHomeDir()
	}
	return opts
}

func expandTilde(p, home string) string {
	if p == "" || home == "" {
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

func isRegularFile(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && !fi.IsDir()
}

func isDir(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.IsDir()
}

// PathCandidate describes one location considered while resolving the packages
// file, in the order [ResolvePackagesFile] consults them.
type PathCandidate struct {
	// Source names where the candidate comes from: "--file", "--config",
	// [EnvPathVar], "search" (a [SearchDirs] entry), or "cwd"
	// (`./packages.yaml`).
	Source string
	// Path is the packages file path for this candidate. It is empty when the
	// flag or environment variable is not set.
	Path string
	// Found reports whether Path is an existing regular file.
	Found bool
	// Selected reports whether this candidate is the one
	// [ResolvePackagesFile] returns.
	Selected bool
}

// PackagesFileCandidates returns the resolved packages file path together with
// every location [ResolvePackagesFile] considers, in precedence order. Exactly
// one candidate is marked Selected, unless resolution falls back to a bare
// `packages.yaml` because no candidate directory exists.
func PackagesFileCandidates(opts PathOptions) (string, []PathCandidate) {
	opts = fillPathDefaults(opts)
	resolved := ResolvePackagesFile(opts)

	var out []PathCandidate
	add := func(source, path string) {
		out = append(out, PathCandidate{Source: source, Path: path, Found: path != "" && isRegularFile(path)})
	}

	file, config, env := "", "", ""
	if opts.FileFlag != "" {
		file = expandTilde(opts.FileFlag, opts.HomeDir)
	}
	if opts.ConfigFlag != "" {
		config = resolveConfigTarget(expandTilde(opts.ConfigFlag, opts.HomeDir), DefaultPackagesFile)
	}
	if opts.EnvPath != "" {
		env = resolveConfigTarget(expandTilde(opts.EnvPath, opts.HomeDir), DefaultPackagesFile)
	}
	add("--file", file)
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
