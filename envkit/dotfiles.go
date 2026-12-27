// Package envkit provides Dotfile types for managing symlinked/copied configurations.
package envkit

import (
	"fmt"
	"io/fs"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// Dotfile represents a single configuration file or directory entry under the
// `dotfiles` list in packages.yaml.
//
// Role and lifecycle: decoded from YAML via [Load], validated via
// [Config.Validate], and passed to [DotfilesManager] for linking/unlinking.
//
// Field invariants (enforced by [Config.Validate]):
//   - Name is required and must be unique within [Config.Dotfiles].
//   - At least one of Source or URL must be non-empty.
//   - If URL is set, Provider must be "git" or "github".
//   - Link must be true or false (determines symlink vs copy).
//   - Provider when set must be one of: "local", "git", "github", "curl".
type Dotfile struct {
	// Name is the primary human-readable identifier used on the CLI
	// (for example `envkit dotfiles install <name>`).
	Name string `yaml:"name,omitempty"`

	// Source is the current/local path to the dotfile or repository.
	// A leading "~" is expanded to the user's home directory.
	// When URL is set, Source defaults to Target if empty.
	Source string `yaml:"source,omitempty"`

	// Target is the destination path where the dotfile/symlink lives.
	// A leading "~" is expanded to the user's home directory.
	// Required for all dotfiles.
	Target string `yaml:"target,omitempty"`

	// Link determines whether to symlink (true) or copy (false) the dotfile.
	// Defaults to true (symlink). Copied files do not update when source changes.
	Link bool `yaml:"link,omitempty"`

	// Provider specifies the source location type: "local" (filesystem),
	// "git" (clone on first link), "github" (shorthand for git), or "curl".
	// Defaults to "local" if Source is a filesystem path.
	Provider string `yaml:"provider,omitempty"`

	// URL is the remote repository or file location (git clone URL or HTTP URL).
	// Required if Provider is "git", "github", or "curl".
	URL string `yaml:"url,omitempty"`

	// Version specifies a git ref (branch, tag, commit) for "git"/"github"
	// providers. Defaults to "main" for git/github providers.
	Version string `yaml:"version,omitempty"`

	// Description is a short human-readable summary of this dotfile.
	Description string `yaml:"description,omitempty"`

	// Tags holds optional user-defined labels for grouping and filtering
	// dotfiles (for example "editor", "shell", "git").
	Tags []string `yaml:"tags,omitempty"`

	// Dependencies lists [Package.Label] entries that must be installed
	// before this dotfile is linked. Allows dotfiles to depend on packages.
	Dependencies []Dependency `yaml:"dependencies,omitempty"`

	// Commands lists post-link shell commands executed via `sh -c` after
	// linking this dotfile (for example validation or reload commands).
	Commands []string `yaml:"commands,omitempty"`

	// Backup, when true, saves the original target to `<target>.bak` before
	// linking/copying (useful for preserving user edits).
	Backup bool `yaml:"backup,omitempty"`

	// Sudo, when true, executes post-link commands through `sudo`.
	Sudo bool `yaml:"sudo,omitempty"`

	// Profiles groups profiles with their own rules.
	// Each profile can have different rules for different environments.
	// Example: "dev" profile with dev-specific rules, "prod" for production.
	Profiles map[string]*Profile `yaml:"profiles,omitempty"`

	// Watch, when true, makes `install --profile` keep running and monitor the
	// source of every rule of this dotfile, re-applying a rule when its source
	// changes. A single rule can opt in with its own Watch field instead.
	Watch bool `yaml:"watch,omitempty"`
}

// Profile represents a collection of rules for a specific environment or profile.
type Profile struct {
	// Rules are file/directory rules specific to this profile.
	Rules []*Rule `yaml:"rules,omitempty"`
}

// Rule represents a single file or directory rule within a profile.
type Rule struct {
	// Source is the file/directory path within the dotfiles repository.
	Source string `yaml:"source,omitempty"`

	// Target is the destination path where this rule's source is linked/copied.
	Target string `yaml:"target,omitempty"`

	// Link determines whether to symlink (true) or copy (false).
	Link bool `yaml:"link,omitempty"`

	// Type is "copy" or "link" and, when set, overrides Link. Empty means
	// Link decides.
	Type string `yaml:"type,omitempty"`

	// Mode is the chmod permission applied to copied targets, written in
	// YAML as octal (0755, "0755", or 755). Zero leaves the copied
	// permissions unchanged. Ignored for symlinks, because chmod would change
	// the source file.
	Mode Mode `yaml:"mode,omitempty"`

	// Commands are post-link shell commands executed for this rule.
	Commands []string `yaml:"commands,omitempty"`

	// Backup, when true, saves the original target to `<target>.bak`.
	Backup bool `yaml:"backup,omitempty"`

	// Watch, when true, makes `install --profile` keep running and monitor
	// this rule's source, re-applying the rule when the source changes. It is
	// implied by the dotfile-level and top-level watch settings.
	Watch bool `yaml:"watch,omitempty"`

	// Template, when true, processes the source file as a Go template using vars
	// from this rule and global vars. Source must be a file, not a directory.
	Template bool `yaml:"template,omitempty"`

	// Vars holds template variables specific to this rule, merged with global vars.
	// Local vars override globals with same keys.
	Vars map[string]any `yaml:"vars,omitempty"`
}

// IsLink reports whether the rule installs a symlink. Type takes precedence
// over the Link flag when set.
func (r Rule) IsLink() bool {
	switch r.Type {
	case "link":
		return true
	case "copy":
		return false
	}
	return r.Link
}

// Label returns the canonical identifier for d (always d.Name).
func (d Dotfile) Label() string {
	return d.Name
}

// VersionOrLatest returns d.Version when non-empty, or the default for the
// provider ("main" for git/github, "" for local/curl).
func (d Dotfile) VersionOrLatest() string {
	if d.Version != "" {
		return d.Version
	}
	switch d.Provider {
	case "git", "github":
		return "main"
	}
	return ""
}

// SourceOrTarget returns the expanded-later source path for d. When Source is
// empty it returns Target, because a URL-backed entry such as
// `url: ...` + `target: ~/.dotfiles` keeps its clone at Target.
func (d Dotfile) SourceOrTarget() string {
	if d.Source != "" {
		return d.Source
	}
	return d.Target
}

// ProviderOrDefault returns d.Provider when non-empty, or "local" if Source is
// a filesystem path and no Provider is set.
func (d Dotfile) ProviderOrDefault() string {
	if d.Provider != "" {
		return d.Provider
	}
	// If Source looks like a local path and no URL, treat as local provider
	if d.URL == "" && d.Source != "" {
		return "local"
	}
	return "local"
}

// DotfileStatus represents the current state of a dotfile on disk.
type DotfileStatus string

const (
	// DotfileLinked means the target is a symlink pointing to Source.
	DotfileLinked DotfileStatus = "linked"

	// DotfileCopied means the target is a regular file (copied from Source).
	DotfileCopied DotfileStatus = "copied"

	// DotfileDrift means the target exists but differs from Source
	// (symlink target mismatch, file content differs, etc.).
	DotfileDrift DotfileStatus = "drift"

	// DotfileUnlinked means the target does not exist.
	DotfileUnlinked DotfileStatus = "unlinked"

	// DotfileMissing means the Source does not exist.
	DotfileMissing DotfileStatus = "missing"

	// DotfileError indicates an error checking status.
	DotfileError DotfileStatus = "error"
)

// DotfileCheckResult holds the status and metadata of a dotfile check.
type DotfileCheckResult struct {
	// Dotfile is the original [Dotfile] entry.
	Dotfile Dotfile

	// Status is the current state.
	Status DotfileStatus

	// Details holds additional information (error messages, source/target
	// paths after expansion, symlink target, etc.).
	Details map[string]any

	// Error, if non-nil, indicates a problem checking status or accessing files.
	Error error
}

// UpdateConfig adds the Dotfiles field to the Config struct so YAML unmarshaling
// can populate it. This is added to envkit/config.go.
//
// The Config struct should be updated with:
//   type Config struct {
//       InstallPath string     `yaml:"install_path,omitempty"`
//       Packages     []Package  `yaml:"packages"`
//       Dotfiles    []Dotfile  `yaml:"dotfiles"`
//   }

// Mode is a Unix permission (chmod) value in the range 0000-0777.
//
// YAML scalars are read as their raw text and parsed as octal, so the quoted
// and unquoted forms all mean the same permission: `0755`, `"0755"`, and
// `755`. Values above 0777 are rejected at load time.
type Mode fs.FileMode

// UnmarshalYAML parses a permission from the raw scalar text in octal.
func (m *Mode) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind != yaml.ScalarNode {
		return fmt.Errorf("line %d: mode must be an octal permission such as 0755", node.Line)
	}
	text := strings.TrimSpace(node.Value)
	text = strings.TrimPrefix(strings.TrimPrefix(text, "0o"), "0O")
	n, err := strconv.ParseUint(text, 8, 32)
	if err != nil || n > 0o777 {
		return fmt.Errorf("line %d: invalid mode %q: want an octal permission between 0000 and 0777", node.Line, node.Value)
	}
	*m = Mode(n)
	return nil
}

// Perm returns the mode as an [fs.FileMode] for use with os.Chmod.
func (m Mode) Perm() fs.FileMode {
	return fs.FileMode(m)
}

// String formats the mode as four octal digits, for example "0755".
func (m Mode) String() string {
	return fmt.Sprintf("%04o", uint32(m))
}
