package packages

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"path"
	"slices"
	"strings"

	"github.com/mateothegreat/envkit/envkit/util"
	"gopkg.in/yaml.v3"
)

// Dependency references another package in the same [Config] (by its
// [Package.Label]) that must be installed before the declaring package.
//
// Zero value has an empty Name and fails [Config.Validate].
//
// Arguments:
//   - Name (string): the [Package.Label] of the required package in packages.yaml.
type Dependency struct {
	// Name is the [Package.Label] of the required package in packages.yaml.
	Name string `yaml:"name"`
}

// Package represents a single tool entry under the `packages` list in
// packages.yaml.
//
// A package declares how to install a tool: which provider (brew, npm, go, etc.),
// what version to install, where to put it, and what commands to run afterward.
// Packages can depend on other packages being installed first. Fields like Name,
// Executable, Provider, and URL are required or validated in [Config.Validate].
//
// Role and lifecycle: decoded from YAML via [Load], validated via
// [Config.Validate], and passed to [Manager] and [Provider] methods for
// installation, upgrade, uninstall, status checks, and version lookups.
// Safe to copy; slice fields (Args, Tags, Dependencies, Commands) share
// backing arrays on shallow copy. Used as both a value type and edited in
// place through [AddPackage], [UpsertPackage], [RemovePackage], and related
// functions.
//
// Zero value: structurally valid but fails [Config.Validate] because
// [Package.Label] is empty. The zero value does not represent a real tool.
//
// Field invariants (enforced by [Config.Validate]):
//   - At least one of Name or Executable must be non-empty.
//   - URL is required by go, curl, github, git, and helm; optional for asdf,
//     uvx, and pip; forbidden for brew, npm, pnpm, and macports.
//   - Interpreter is valid only for curl packages; Args requires Interpreter.
//   - Save is valid only for git packages; Cask and Tap are valid only for brew.
//   - Tags entries cannot be empty or whitespace-only.
//
// Concurrency: not safe for concurrent modification; callers must serialize
// writes. Reads are safe.
type Package struct {
	// Name is the primary human-readable identifier used on the CLI (for
	// example `envkit packages install <name>`). When empty, [Package.Label]
	// falls back to Executable. Used by install, upgrade, uninstall, and browse.
	Name string `yaml:"name,omitempty"`
	// Executable is the binary name placed on PATH by the package (for example
	// `rg` for `ripgrep`). Used by PATH-based status checks, [Manager.Inspect],
	// and providers that locate installed binaries on disk. Defaults to the last
	// path segment of URL for go, github, curl, git, and helm.
	Executable string `yaml:"executable,omitempty"`
	// Provider names the package manager responsible for this entry (built-in:
	// "asdf", "brew", "go", "npm", "pnpm", "curl", "github", "git", "helm",
	// "macports", "pip", "uvx"). An empty provider causes [Manager] actions to
	// skip the entry rather than fail. Required for validation unless [Label]
	// falls through to Executable only.
	Provider string `yaml:"provider,omitempty"`
	// URL is the provider-specific installation source: a Go module path without
	// scheme for go; an HTTP(S) binary or script URL for curl; an owner/repo
	// slug or GitHub URL for github; a git clone URL for git; a plugin URL for
	// helm; an optional plugin repo URL for asdf; an optional git+/http(s):// URL
	// for uvx/pip. Human-facing documentation links belong in Docs instead.
	URL string `yaml:"url,omitempty"`
	// Version pins a specific release (for example "0.27.0"). When empty,
	// [Package.VersionOrLatest] defaults to "latest", so the provider installs
	// the latest available version.
	Version string `yaml:"version,omitempty"`
	// Package overrides the package identifier passed to the provider when it
	// differs from Name (for example a Homebrew tap formula such as
	// "robscott/tap/kube-capacity" or a scoped npm package "@babel/core").
	Package string `yaml:"package,omitempty"`
	// Tap specifies a Homebrew tap (for example "robscott/tap") that brew
	// ensures is tapped before installing or upgrading the formula. Only valid
	// for brew. Ignored by other providers.
	Tap string `yaml:"tap,omitempty"`
	// Cask, when true on a brew package, passes --cask to Homebrew install,
	// upgrade, uninstall, and status commands, treating the entry as a GUI
	// application or binary cask instead of a formula. Only valid for brew;
	// ignored by other providers.
	Cask bool `yaml:"cask,omitempty"`
	// Target overrides the destination directory for github, curl, and git
	// providers, taking precedence over [Config.InstallPath] (for example
	// "/usr/local/bin"). A leading "~" is expanded to the user's home directory.
	// Ignored by other providers.
	Target string `yaml:"target,omitempty"`
	// Interpreter, when set on a curl package, causes the downloaded URL to be
	// executed via `<interpreter> <downloaded-script>` instead of being saved
	// directly as an executable binary. Common interpreters: "bash", "sh",
	// "python". Only valid for curl. Requires Args to be non-empty.
	Interpreter string `yaml:"interpreter,omitempty"`
	// Args lists arguments passed to the installer script of a curl package that
	// sets Interpreter, as `<interpreter> <script> <args...>`. Use it to make
	// installers non-interactive (for example "--yes", "-n", "--skip-ci"), because
	// envkit cannot answer prompts an installer reads from the terminal.
	Args []string `yaml:"args,omitempty"`
	// Save, when true on a git package, keeps the cloned repository at Target or
	// `<InstallPath>/<label>`. When false (default), git clones into a temporary
	// directory, runs any post-install Commands inside that checkout, and deletes
	// the temporary directory afterward. Only valid for git; ignored by others.
	Save bool `yaml:"save,omitempty"`
	// Sudo, when true, executes post-install Commands (and curl installer
	// scripts) through `sudo`, useful when installing to system directories
	// requires privilege elevation.
	Sudo bool `yaml:"sudo,omitempty"`
	// Docs holds an informational URL (homepage, repository, or documentation)
	// for humans; providers never execute or download from Docs. Displayed by
	// browse and list commands but ignored by install and upgrade.
	Docs string `yaml:"docs,omitempty"`
	// Description is a short human-readable summary of what the tool does,
	// displayed by browse and list commands to help users understand what each
	// package provides.
	Description string `yaml:"description,omitempty"`
	// Tags holds optional user-defined labels for grouping and filtering packages
	// (for example "k8s", "git", "network", "devtool"). Case-sensitive. Used by
	// browse and list commands to filter packages. Empty strings and whitespace-only
	// tags are forbidden by [Config.Validate].
	Tags []string `yaml:"tags,omitempty"`
	// Dependencies lists other packages in packages.yaml that must be installed
	// before this package. Circular dependencies are not detected; [Manager.Install]
	// will deadlock if circular deps are present. Each entry contains a [Dependency]
	// with a Name field (the target package's [Package.Label]).
	Dependencies []Dependency `yaml:"dependencies,omitempty"`
	// Commands lists post-install shell commands executed via `sh -c` after
	// installing this package. Use for initialization, configuration, or registration.
	// Commands are executed in order, in the directory the package was installed to,
	// unless overridden by the provider. Stdout and stderr are shown to the user.
	Commands []string `yaml:"commands,omitempty"`
}

// Label returns the canonical identifier for p.
//
// p.Name is returned when non-empty; otherwise p.Executable; otherwise "" (empty).
// The label is used as a unique key for the package in commands, dependencies,
// and manifest editing. When both are empty, the package is invalid and fails
// [Config.Validate].
//
// Returns the canonical identifier: p.Name, or p.Executable, or "".
//
// Examples:
//
//	Package{Name: "jq", Executable: "jq"}.Label()           // "jq"
//	Package{Name: "", Executable: "rg"}.Label()             // "rg"
//	Package{Name: "my-tool", Executable: "my-binary"}.Label() // "my-tool"
//	Package{Name: "", Executable: ""}.Label()                // ""
//
// References:
//   - [PkgName]: uses Label as a default when Package is empty.
//   - [Manager.Inspect]: reports status keyed by Label.
//   - [AddPackage, UpsertPackage, RemovePackage]: use Label to identify packages.
//   - [Config.Validate]: requires Label to be non-empty.
func (p Package) Label() string {
	if p.Name != "" {
		return p.Name
	}
	return p.Executable
}

// VersionOrLatest returns the version the package should be installed as.
//
// p.Version is returned when non-empty; otherwise "latest". Used by providers
// to determine which release to install. The string "latest" itself is not
// interpreted by envkit; providers translate it to their own "latest" or
// "newest" semantics.
//
// Returns p.Version if non-empty, otherwise "latest".
//
// Examples:
//
//	Package{Version: "1.2.3"}.VersionOrLatest()   // "1.2.3"
//	Package{Version: ""}.VersionOrLatest()        // "latest"
//	Package{Version: "v1.0"}.VersionOrLatest()    // "v1.0"
//
// References:
//   - [Manager.Install]: passes VersionOrLatest to providers.
//   - [Manager.Upgrade]: uses VersionOrLatest to determine the target version.
//   - [Manager.InstalledVersions]: returns the installed version, not VersionOrLatest.
func (p Package) VersionOrLatest() string {
	if p.Version == "" {
		return "latest"
	}
	return p.Version
}

// PkgName returns the package identifier passed to provider commands.
//
// p.Package is returned when non-empty (used for scoped packages like @babel/core
// or tap formulas like robscott/tap/kube-capacity). Otherwise [Package.Label]
// is returned. This allows packages.yaml to declare Name and Executable for
// human-facing display while passing a different identifier to the provider.
//
// Returns p.Package if non-empty, otherwise [Package.Label].
//
// Examples:
//
//	Package{Name: "babel-core", Package: "@babel/core"}.PkgName()  // "@babel/core"
//	Package{Name: "kubectl", Package: ""}.PkgName()                // "kubectl"
//	Package{Name: "", Executable: "rg", Package: ""}.PkgName()     // "rg"
//
// References:
//   - [Manager.Install]: passes PkgName to providers.
//   - [Manager.Upgrade]: uses PkgName to query versions.
func (p Package) PkgName() string {
	if p.Package != "" {
		return p.Package
	}
	return p.Label()
}

// BinName returns the executable filename for p.
//
// p.Executable is returned when non-empty. Otherwise the last path segment
// of p.URL before any "@version" suffix is extracted and returned (matching
// go install naming: "github.com/user/tool@v1.0" → "tool"). When both
// Executable and URL are empty, [path.Base] returns ".", which is not a valid
// filename. This method does not validate that the result is a real binary on
// the system; it only extracts or derives a name.
//
// Returns p.Executable if non-empty, otherwise the basename of p.URL.
//
// Examples:
//
//	Package{Executable: "rg", URL: "BurntSushi/ripgrep"}.BinName()       // "rg"
//	Package{Executable: "", URL: "github.com/user/tool@v1.0"}.BinName()  // "tool"
//	Package{Executable: "", URL: "github.com/user/tool"}.BinName()       // "tool"
//	Package{Executable: "", URL: ""}.BinName()                           // "."
//
// References:
//   - [Manager.Install]: uses BinName for binary detection on PATH.
//   - [Manager.Inspect]: reports BinName in output.
func (p Package) BinName() string {
	if p.Executable != "" {
		return p.Executable
	}
	return path.Base(strings.SplitN(p.URL, "@", 2)[0])
}

// ErrPackageExists is wrapped by [AddPackage] when an entry with the same
// [Package.Label] already exists in the manifest; match it with [errors.Is].
var ErrPackageExists = errors.New("already exists")

// AddPackage inserts p into the `packages` sequence of file, sorts all entries
// ascending by label (case-insensitive, with case-sensitive tie-breaking), and
// writes the updated YAML back to file.
//
// Purpose: add a new package entry to packages.yaml without destroying user
// comments, whitespace, top-level keys, or leading "---" markers. Comments
// and formatting after the package list are also preserved.
//
// Impact: rewrites file in place via [os.WriteFile] with mode 0644, non-atomic.
// Does not call [Config.Validate]; callers should validate p beforehand to
// catch invalid entries before they are written. File must exist and contain a
// top-level `packages` sequence (or the deprecated `plugins` key, which is
// renamed). Fails immediately if [Package.Label] matches an existing entry.
//
// Arguments:
//   - file (string): filesystem path to an existing packages YAML file; must
//     contain a top-level `packages` sequence (not empty or missing).
//   - p (Package): package entry to insert; fails with [ErrPackageExists] if any
//     existing entry has the same [Package.Label].
//
// Returns an error wrapping [ErrPackageExists] if the label is a duplicate, or
// any read, parse, encode, or write error if the YAML is malformed or the file
// cannot be written. Not safe for concurrent writes to the same file.
//
// Examples:
//
//	err := AddPackage("packages.yaml", Package{
//		Name:     "jq",
//		Provider: "brew",
//	})
//	if errors.Is(err, ErrPackageExists) {
//		// package already declared
//	}
//
// References:
//   - [cmd/envkit/packages/add.go]: uses AddPackage during package add command.
//   - [config_test.go]: tests AddPackage with duplicate and new entries.
func AddPackage(file string, p Package) error {
	return writePackage(file, p, false)
}

// UpsertPackage replaces the first entry in file whose label matches
// [Package.Label] or appends p if no match exists, re-sorts the packages
// sequence ascending by label, and writes the updated YAML back to file.
//
// Purpose: support editing existing entries (packages edit, browse, add --force)
// while preserving surrounding YAML comments and structure. Unlike AddPackage,
// this succeeds whether the package exists or not.
//
// Impact: rewrites file in place via [os.WriteFile] with mode 0644, non-atomic.
// Does not call [Config.Validate] and does not rewrite references to p in other
// packages' Dependencies lists if the label changes. File must exist and contain
// a top-level `packages` sequence. If no entry matches the label, p is appended
// to the end before sorting. If an entry matches, it is replaced in-place.
//
// Arguments:
//   - file (string): filesystem path to an existing packages YAML file.
//   - p (Package): package entry to insert or replace, matched by [Package.Label].
//
// Returns any read, parse, encode, or write error. Not safe for concurrent
// writes to the same file.
//
// Examples:
//
//	err := UpsertPackage("packages.yaml", Package{
//		Name:     "jq",
//		Provider: "brew",
//		Version:  "1.7.1",
//	})
//
// References:
//   - [cmd/envkit/packages/edit.go]: uses UpsertPackage to save edited entries.
//   - [cmd/envkit/packages/browse.go]: uses UpsertPackage to persist browse changes.
func UpsertPackage(file string, p Package) error {
	return writePackage(file, p, true)
}

// writePackage implements [AddPackage] (replace=false) and [UpsertPackage]
// (replace=true) on the yaml.v3 AST so comments and top-level keys survive.
func writePackage(file string, p Package, replace bool) error {
	cfg, err := Load(file)
	if err != nil {
		return err
	}
	if !replace {
		for _, existing := range cfg.Packages {
			if existing.Label() == p.Label() {
				return fmt.Errorf("package %q %w in %s", p.Label(), ErrPackageExists, file)
			}
		}
	}

	doc, seq, err := loadPackagesNode(file)
	if err != nil {
		return err
	}
	var entry yaml.Node
	if err := entry.Encode(p); err != nil {
		return err
	}
	replaced := false
	if replace {
		for i, n := range seq.Content {
			if nodeLabel(n) == p.Label() {
				seq.Content[i] = &entry
				replaced = true
				break
			}
		}
	}
	if !replaced {
		seq.Content = append(seq.Content, &entry)
	}
	slices.SortStableFunc(seq.Content, func(a, b *yaml.Node) int {
		la, lb := nodeLabel(a), nodeLabel(b)
		if c := cmp.Compare(strings.ToLower(la), strings.ToLower(lb)); c != 0 {
			return c
		}
		return cmp.Compare(la, lb)
	})
	return util.WriteYAML(file, doc)
}

// RemovePackage deletes the first entry in file's packages sequence whose label
// matches name and writes the updated YAML back to file.
//
// Purpose: remove a package from packages.yaml while keeping surrounding user
// comments, formatting, and top-level keys intact, so the file remains usable
// for editing.
//
// Impact: rewrites file in place via [os.WriteFile] with mode 0644, non-atomic.
// Does not remove dangling references to name inside other packages' Dependencies
// lists, so removing a package may leave broken dependencies that [Config.Validate]
// will catch on next load.
//
// Arguments:
//   - file (string): filesystem path to an existing packages YAML file.
//   - name (string): exact [Package.Label] (Name if set, otherwise Executable) to
//     delete; must match exactly (case-sensitive). If name is "", no package is
//     found, and an error is returned.
//
// Returns an error if name is not found (formatted as `package "name" not found
// in file`), or if reading, parsing, or writing fails. Not safe for concurrent
// writes to the same file.
//
// Examples:
//
//	if err := RemovePackage("packages.yaml", "jq"); err != nil {
//		return err
//	}
//
// References:
//   - [cmd/envkit/packages/remove.go]: uses RemovePackage to remove packages.
//   - [config_test.go]: tests RemovePackage with existing and missing entries.
func RemovePackage(file, name string) error {
	doc, seq, err := loadPackagesNode(file)
	if err != nil {
		return err
	}
	idx := -1
	for i, n := range seq.Content {
		if nodeLabel(n) == name {
			idx = i
			break
		}
	}
	if idx < 0 {
		return fmt.Errorf("package %q not found in %s", name, file)
	}
	seq.Content = append(seq.Content[:idx], seq.Content[idx+1:]...)
	return util.WriteYAML(file, doc)
}

// AddDependencies appends each non-empty dependency name in deps to every
// package listed in pkgNames inside file, skipping dependencies already
// declared on that package, and writes the updated YAML back to file when
// changed.
//
// Purpose: persist --depends-on flags added during packages install without
// reformatting packages.yaml or resetting comments. Each dependency is added
// only once per package, even if listed multiple times in deps.
//
// Impact: rewrites file in place (mode 0644, non-atomic) only if at least one
// dependency was added; skips disk I/O entirely when pkgNames or deps is empty,
// or when all dependencies are already present. Replaces any malformed
// non-sequence dependencies field with a new sequence. Does not validate that
// each dependency exists in the file or check for cycles. Preserves the casing
// and formatting of existing dependencies.
//
// Arguments:
//   - file (string): filesystem path to an existing packages YAML file.
//   - pkgNames ([]string): labels of existing packages to update; empty is a no-op.
//   - deps ([]string): dependency labels to append as [Dependency] entries; empty
//     strings are skipped, as are duplicates already on the package.
//
// Returns an error before writing if any package in pkgNames is not found
// (formatted as `package "name" not found in file`), or if reading, parsing,
// encoding, or writing fails. Partial updates may occur if one package succeeds
// but a later one fails. Not safe for concurrent writes to the same file.
//
// Examples:
//
//	err := AddDependencies("packages.yaml", []string{"fzf-tab"}, []string{"git"})
//
// References:
//   - [cmd/envkit/packages/install.go]: uses AddDependencies to record
//     --depends-on flags passed during install.
//   - [deps_test.go]: tests AddDependencies with new, duplicate, and empty deps.
func AddDependencies(file string, pkgNames, deps []string) error {
	if len(pkgNames) == 0 || len(deps) == 0 {
		return nil
	}
	doc, seq, err := loadPackagesNode(file)
	if err != nil {
		return err
	}
	byLabel := make(map[string]*yaml.Node, len(seq.Content))
	for _, n := range seq.Content {
		if label := nodeLabel(n); label != "" {
			byLabel[label] = n
		}
	}
	changed := false
	for _, name := range pkgNames {
		n, ok := byLabel[name]
		if !ok {
			return fmt.Errorf("package %q not found in %s", name, file)
		}
		var depSeq *yaml.Node
		for i := 0; i+1 < len(n.Content); i += 2 {
			if n.Content[i].Value == "dependencies" {
				if n.Content[i+1].Kind != yaml.SequenceNode {
					n.Content[i+1] = &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
				}
				depSeq = n.Content[i+1]
				break
			}
		}
		existing := make(map[string]bool)
		if depSeq != nil {
			for _, item := range depSeq.Content {
				if item.Kind == yaml.MappingNode {
					for i := 0; i+1 < len(item.Content); i += 2 {
						if item.Content[i].Value == "name" {
							existing[item.Content[i+1].Value] = true
						}
					}
				}
			}
		}
		for _, d := range deps {
			if d == "" || existing[d] {
				continue
			}
			if depSeq == nil {
				keyNode := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "dependencies"}
				depSeq = &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
				n.Content = append(n.Content, keyNode, depSeq)
			}
			var item yaml.Node
			if err := item.Encode(Dependency{Name: d}); err != nil {
				return err
			}
			depSeq.Content = append(depSeq.Content, &item)
			existing[d] = true
			changed = true
		}
	}
	if !changed {
		return nil
	}
	return util.WriteYAML(file, doc)
}

// AddCommands appends each non-empty shell command in cmds to every package
// listed in pkgNames inside file, skipping exact duplicates already declared
// on that package, and writes the updated YAML back to file when changed.
//
// Purpose: persist --command flags supplied to packages install without
// disturbing surrounding YAML comments or keys. Each command is added only
// once per package, even if listed multiple times in cmds.
//
// Impact: rewrites file in place (mode 0644, non-atomic) only if at least one
// command was added; skips disk I/O entirely when pkgNames or cmds is empty, or
// when all commands are already present. Replaces any malformed non-sequence
// commands field with a new sequence. Exact string matching is used to detect
// duplicates (case-sensitive, whitespace-significant).
//
// Arguments:
//   - file (string): filesystem path to an existing packages YAML file.
//   - pkgNames ([]string): labels of existing packages to update; empty is a no-op.
//   - cmds ([]string): post-install shell command strings to append; empty strings
//     and exact duplicates are skipped.
//
// Returns an error before writing if any package in pkgNames is not found, or
// if reading, parsing, or writing fails. Not safe for concurrent writes to the
// same file.
//
// Examples:
//
//	err := AddCommands("packages.yaml", []string{"diff-so-fancy"}, []string{
//		`git config --global core.pager "diff-so-fancy | less --tabs=4 -RF"`,
//	})
//
// References:
//   - [cmd/envkit/packages/install.go]: uses AddCommands to record --command
//     flags passed during install.
//   - [config_test.go]: tests AddCommands with new and duplicate commands.
func AddCommands(file string, pkgNames, cmds []string) error {
	if len(pkgNames) == 0 || len(cmds) == 0 {
		return nil
	}
	doc, seq, err := loadPackagesNode(file)
	if err != nil {
		return err
	}
	byLabel := make(map[string]*yaml.Node, len(seq.Content))
	for _, n := range seq.Content {
		if label := nodeLabel(n); label != "" {
			byLabel[label] = n
		}
	}
	changed := false
	for _, name := range pkgNames {
		n, ok := byLabel[name]
		if !ok {
			return fmt.Errorf("package %q not found in %s", name, file)
		}
		var cmdSeq *yaml.Node
		for i := 0; i+1 < len(n.Content); i += 2 {
			if n.Content[i].Value == "commands" {
				if n.Content[i+1].Kind != yaml.SequenceNode {
					n.Content[i+1] = &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
				}
				cmdSeq = n.Content[i+1]
				break
			}
		}
		existing := make(map[string]bool)
		if cmdSeq != nil {
			for _, item := range cmdSeq.Content {
				if item.Kind == yaml.ScalarNode {
					existing[item.Value] = true
				}
			}
		}
		for _, c := range cmds {
			if c == "" || existing[c] {
				continue
			}
			if cmdSeq == nil {
				keyNode := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "commands"}
				cmdSeq = &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
				n.Content = append(n.Content, keyNode, cmdSeq)
			}
			cmdSeq.Content = append(cmdSeq.Content, &yaml.Node{
				Kind:  yaml.ScalarNode,
				Tag:   "!!str",
				Value: c,
			})
			existing[c] = true
			changed = true
		}
	}
	if !changed {
		return nil
	}
	return util.WriteYAML(file, doc)
}

// AddTags appends each trimmed, non-empty tag in tags to every package listed
// in pkgNames inside file, skipping tags already present (case-insensitive
// comparison, but original casing preserved), and writes the updated YAML back
// to file when changed.
//
// Purpose: persist --tags flags supplied to packages install while preserving
// original tag casing on new entries and keeping YAML comments and structure.
//
// Impact: rewrites file in place (mode 0644, non-atomic) only if at least one
// tag was added; skips disk I/O entirely when pkgNames or tags is empty, or when
// all tags are already present. Replaces any malformed non-sequence tags field
// with a new sequence. Tags are compared case-insensitively to detect duplicates
// but are stored with their original casing.
//
// Arguments:
//   - file (string): filesystem path to an existing packages YAML file.
//   - pkgNames ([]string): labels of existing packages to update; empty is a no-op.
//   - tags ([]string): tag strings to append; trimmed whitespace-only entries and
//     case-insensitive duplicates are skipped.
//
// Returns an error before writing if any package in pkgNames is not found, or
// if reading, parsing, or writing fails. Not safe for concurrent writes to the
// same file.
//
// Examples:
//
//	err := AddTags("packages.yaml", []string{"kubectl", "k9s"}, []string{"k8s"})
//
// References:
//   - [cmd/envkit/packages/install.go]: uses AddTags to record --tags flags
//     passed during install.
//   - [config_test.go]: tests AddTags with new, duplicate, and whitespace-only tags.
func AddTags(file string, pkgNames, tags []string) error {
	if len(pkgNames) == 0 || len(tags) == 0 {
		return nil
	}
	doc, seq, err := loadPackagesNode(file)
	if err != nil {
		return err
	}
	byLabel := make(map[string]*yaml.Node, len(seq.Content))
	for _, n := range seq.Content {
		if label := nodeLabel(n); label != "" {
			byLabel[label] = n
		}
	}
	changed := false
	for _, name := range pkgNames {
		n, ok := byLabel[name]
		if !ok {
			return fmt.Errorf("package %q not found in %s", name, file)
		}
		var tagSeq *yaml.Node
		for i := 0; i+1 < len(n.Content); i += 2 {
			if n.Content[i].Value == "tags" {
				if n.Content[i+1].Kind != yaml.SequenceNode {
					n.Content[i+1] = &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
				}
				tagSeq = n.Content[i+1]
				break
			}
		}
		existing := make(map[string]bool)
		if tagSeq != nil {
			for _, item := range tagSeq.Content {
				if item.Kind == yaml.ScalarNode {
					existing[strings.ToLower(strings.TrimSpace(item.Value))] = true
				}
			}
		}
		for _, t := range tags {
			t = strings.TrimSpace(t)
			key := strings.ToLower(t)
			if t == "" || existing[key] {
				continue
			}
			if tagSeq == nil {
				keyNode := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "tags"}
				tagSeq = &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
				n.Content = append(n.Content, keyNode, tagSeq)
			}
			tagSeq.Content = append(tagSeq.Content, &yaml.Node{
				Kind:  yaml.ScalarNode,
				Tag:   "!!str",
				Value: t,
			})
			existing[key] = true
			changed = true
		}
	}
	if !changed {
		return nil
	}
	return util.WriteYAML(file, doc)
}

// SetSudo sets `sudo: true` or removes the `sudo` key on every package listed
// in pkgNames inside file and writes the updated YAML back to file when changed.
//
// Purpose: persist --sudo overrides from packages install without reformatting
// packages.yaml or leaving redundant `sudo: false` keys behind.
//
// Impact: rewrites file in place (mode 0644, non-atomic) only if at least one
// entry changed; skips disk I/O entirely when pkgNames is empty. When sudo is
// true, adds or updates the sudo key to `true`; when sudo is false, deletes the
// sudo key entirely rather than setting it to `false`.
//
// Arguments:
//   - file (string): filesystem path to an existing packages YAML file.
//   - pkgNames ([]string): labels of existing packages to update; empty is a no-op.
//   - sudo (bool): true sets/adds `sudo: true`; false deletes the `sudo` key if
//     present (does nothing if not present).
//
// Returns an error before writing if any package in pkgNames is not found, or
// if reading, parsing, or writing fails. Not safe for concurrent writes to the
// same file.
//
// Examples:
//
//	err := SetSudo("packages.yaml", []string{"goto"}, true)
//
// References:
//   - [cmd/envkit/packages/install.go]: uses SetSudo to record --sudo flags
//     passed during install.
//   - [config_test.go]: tests SetSudo with true and false values.
func SetSudo(file string, pkgNames []string, sudo bool) error {
	if len(pkgNames) == 0 {
		return nil
	}
	doc, seq, err := loadPackagesNode(file)
	if err != nil {
		return err
	}
	byLabel := make(map[string]*yaml.Node, len(seq.Content))
	for _, n := range seq.Content {
		if label := nodeLabel(n); label != "" {
			byLabel[label] = n
		}
	}
	changed := false
	for _, name := range pkgNames {
		n, ok := byLabel[name]
		if !ok {
			return fmt.Errorf("package %q not found in %s", name, file)
		}
		found := -1
		for i := 0; i+1 < len(n.Content); i += 2 {
			if n.Content[i].Value == "sudo" {
				found = i
				break
			}
		}
		if sudo {
			if found >= 0 {
				if n.Content[found+1].Value != "true" {
					n.Content[found+1] = &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: "true"}
					changed = true
				}
			} else {
				n.Content = append(n.Content,
					&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "sudo"},
					&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: "true"},
				)
				changed = true
			}
		} else if found >= 0 {
			n.Content = append(n.Content[:found], n.Content[found+2:]...)
			changed = true
		}
	}
	if !changed {
		return nil
	}
	return util.WriteYAML(file, doc)
}

// loadPackagesNode parses file into a yaml.v3 document AST and returns the root
// document node and the top-level packages sequence node, failing if the file is
// not a top-level mapping or lacks a sequence-valued packages key.
func loadPackagesNode(file string) (*yaml.Node, *yaml.Node, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, nil, fmt.Errorf("read %s: %w", file, err)
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, nil, fmt.Errorf("parse %s: %w", file, err)
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 ||
		doc.Content[0].Kind != yaml.MappingNode {
		return nil, nil, fmt.Errorf("%s: top level must be a mapping", file)
	}
	if _, err := util.RenameLegacyKey(&doc, "plugins", "packages"); err != nil {
		return nil, nil, fmt.Errorf("%s: %w", file, err)
	}
	root := doc.Content[0]
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value == "packages" {
			seq := root.Content[i+1]
			if seq.Kind != yaml.SequenceNode {
				return nil, nil, fmt.Errorf("%s: packages must be a list", file)
			}
			return &doc, seq, nil
		}
	}
	return nil, nil, fmt.Errorf("%s: no packages key", file)
}

// nodeLabel extracts a package's canonical label from a YAML mapping node,
// mirroring [Package.Label] (name if non-empty, else executable, or "").
func nodeLabel(n *yaml.Node) string {
	if n.Kind != yaml.MappingNode {
		return ""
	}
	var execName string
	for i := 0; i+1 < len(n.Content); i += 2 {
		switch n.Content[i].Value {
		case "name":
			if n.Content[i+1].Value != "" {
				return n.Content[i+1].Value
			}
		case "executable":
			execName = n.Content[i+1].Value
		}
	}
	return execName
}
