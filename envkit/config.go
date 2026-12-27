// Package envkit loads, validates, edits, and manages tool installations
// declared in a packages.yaml manifest.
//
// Purpose: provide a single library for manifest parsing, comment-preserving
// YAML editing, dependency resolution, package filtering, command execution,
// version detection, and concurrent provider orchestration.
//
// Value: CLI subcommands and Go callers share one validated manifest schema,
// deterministic topological ordering, and uniform dry-run/progress/memoization
// behavior across all package providers.
//
// Impact: every `envkit` CLI subcommand and every provider in
// `github.com/mateothegreat/envkit/envkit/providers` depends on this package.
// Concrete provider implementations live in `envkit/providers` and are injected
// via [Manager.Providers] to avoid an import cycle.
package envkit

import (
	"bytes"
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
type Dependency struct {
	// Name is the [Package.Label] of the required package in packages.yaml.
	Name string `yaml:"name"`
}

// Package represents a single tool entry under the `packages` list in
// packages.yaml.
//
// Role and lifecycle: decoded from YAML via [Load], validated via
// [Config.Validate], and passed by value to [Manager] and [Provider] methods.
// Safe to copy; slice fields (Args, Tags, Dependencies, Commands) share
// backing arrays on shallow copy.
//
// Zero value: structurally valid, but fails [Config.Validate] because
// [Package.Label] is empty.
//
// Field invariants (enforced by [Config.Validate]):
//   - At least one of Name or Executable must be non-empty.
//   - URL rules are provider-specific via [URLChecker] (required by go, curl,
//     github, git, and helm; optional for asdf, uvx, and pip; rejected by brew,
//     npm, pnpm, and macports).
//   - Interpreter is valid only for `curl`; Args requires `curl` with a
//     non-empty Interpreter.
//   - Save is valid only for `git`; Cask and Tap are valid only for `brew`.
//   - Tags entries cannot be empty or whitespace-only.
type Package struct {
	// Name is the primary human-readable identifier used on the CLI (for
	// example `envkit packages install <name>`). When empty,
	// [Package.Label] falls back to Executable.
	Name string `yaml:"name,omitempty"`
	// Executable is the binary name placed on PATH by the package (for
	// example `rg` for `ripgrep`). Used by PATH-based status checks,
	// [Manager.Inspect], and providers that locate installed binaries on disk.
	Executable string `yaml:"executable,omitempty"`
	// Provider names the package manager responsible for this entry (built-in:
	// "asdf", "brew", "go", "npm", "pnpm", "curl", "github", "git", "helm",
	// "macports", "pip", "uvx"). An empty provider causes [Manager] actions to
	// skip the entry rather than fail.
	Provider string `yaml:"provider,omitempty"`
	// URL is the provider-specific installation source: a Go module path
	// without scheme for `go`, an HTTP(S) binary or script URL for `curl`, an
	// `owner/repo` slug or GitHub URL for `github`, a git clone URL for `git`,
	// a plugin URL for `helm`, an optional plugin repo URL for `asdf`, or an
	// optional `git+`/`http(s)://` URL for `uvx`/`pip`. Human-facing
	// documentation links belong in Docs instead.
	URL string `yaml:"url,omitempty"`
	// Version pins a specific release (for example "0.27.0"). When empty,
	// [Package.VersionOrLatest] defaults to "latest".
	Version string `yaml:"version,omitempty"`
	// Package overrides the package identifier passed to the provider when it
	// differs from Name (for example a Homebrew tap formula such as
	// "robscott/tap/kube-capacity" or a scoped npm package).
	Package string `yaml:"package,omitempty"`
	// Tap specifies a Homebrew tap (for example "robscott/tap") that `brew`
	// ensures is tapped before installing or upgrading the formula. Only valid
	// for `brew`.
	Tap string `yaml:"tap,omitempty"`
	// Cask, when true on a `brew` package, passes `--cask` to Homebrew install,
	// upgrade, uninstall, and status commands instead of treating the entry as
	// a formula. Only valid for `brew`.
	Cask bool `yaml:"cask,omitempty"`
	// Target overrides the destination directory for `github`, `curl`, and
	// `git` providers, taking precedence over [Config.InstallPath] (for example
	// "/usr/local/bin"). A leading "~" is expanded to the user's home
	// directory.
	Target string `yaml:"target,omitempty"`
	// Interpreter, when set on a `curl` package, causes the downloaded URL to
	// be executed via `<interpreter> <downloaded-script>` instead of being
	// saved directly as an executable binary. Only valid for `curl`.
	Interpreter string `yaml:"interpreter,omitempty"`
	// Args lists arguments passed to the installer script of a `curl` package
	// that sets Interpreter, as `<interpreter> <script> <args...>`. Use it to
	// make installers non-interactive (for example "--yes"), because envkit
	// cannot answer prompts an installer reads from the terminal.
	Args []string `yaml:"args,omitempty"`
	// Save, when true on a `git` package, keeps the cloned repository at Target
	// (or `<InstallPath>/<label>`). When false, `git` clones into a temporary
	// directory, runs any post-install Commands inside that checkout, and
	// deletes the temporary directory afterward. Only valid for `git`.
	Save bool `yaml:"save,omitempty"`
	// Sudo, when true, executes post-install Commands (and curl installer
	// scripts/installs) through `sudo`.
	Sudo bool `yaml:"sudo,omitempty"`
	// Docs holds an informational URL (homepage, repository, or documentation)
	// for humans; providers never execute or download from Docs.
	Docs string `yaml:"docs,omitempty"`
	// Description is a short human-readable summary of what the tool does.
	Description string `yaml:"description,omitempty"`
	// Tags holds optional user-defined labels for grouping and filtering
	// packages (for example "k8s", "git", "network").
	Tags []string `yaml:"tags,omitempty"`
	// Dependencies lists other packages in packages.yaml that must be
	// installed before this package.
	Dependencies []Dependency `yaml:"dependencies,omitempty"`
	// Commands lists post-install shell commands executed via `sh -c` after
	// installing this package.
	Commands []string `yaml:"commands,omitempty"`
}

// Config is the top-level YAML structure of a packages.yaml manifest.
//
// Role and lifecycle: produced by [Load] or constructed in memory for
// validation and selection. Zero value is usable (empty package list and default
// install path).
type Config struct {
	// InstallPath is the default destination directory for `curl`, `github`,
	// and saved `git` providers (unless overridden by [Package.Target]). A
	// leading "~" is expanded to the user's home directory; when empty,
	// providers default to "~/.local/bin".
	InstallPath string `yaml:"install_path,omitempty"`
	// Packages is the ordered list of packages managed by envkit.
	Packages []Package `yaml:"packages"`
	// Dotfiles is the ordered list of configuration files managed by envkit.
	Dotfiles []Dotfile `yaml:"dotfiles"`
	// Vars holds global template variables available to all dotfile rules.
	Vars map[string]any `yaml:"vars,omitempty"`
}

// Label returns the canonical identifier for p: p.Name when non-empty,
// otherwise p.Executable (or "" if both are empty).
func (p Package) Label() string {
	if p.Name != "" {
		return p.Name
	}
	return p.Executable
}

// VersionOrLatest returns p.Version when non-empty, or "latest" otherwise.
func (p Package) VersionOrLatest() string {
	if p.Version == "" {
		return "latest"
	}
	return p.Version
}

// PkgName returns the package identifier passed to provider commands:
// p.Package when non-empty, otherwise [Package.Label].
func (p Package) PkgName() string {
	if p.Package != "" {
		return p.Package
	}
	return p.Label()
}

// BinName returns the executable filename for p: p.Executable when non-empty,
// otherwise the last path segment of p.URL before any "@version" suffix
// (matching `go install` naming). Note: when both Executable and URL are empty,
// [path.Base] returns ".".
func (p Package) BinName() string {
	if p.Executable != "" {
		return p.Executable
	}
	return path.Base(strings.SplitN(p.URL, "@", 2)[0])
}

// Load reads and decodes the YAML manifest at file into a [Config].
//
// Purpose: parse a packages.yaml file into strongly typed Go structs before
// validation, selection, or editing.
//
// Value: wraps filesystem and YAML syntax errors with file path context so
// CLI error output names the failing manifest.
//
// Impact: invoked by every `envkit packages` subcommand and by [AddPackage] /
// [UpsertPackage]. Performs a single file read; does not call
// [Config.Validate] and accepts empty YAML files (returning an empty [Config]).
//
// Arguments:
//   - file: filesystem path to the packages YAML file (for example
//     "packages.yaml").
//
// Returns the decoded [*Config], or an error wrapping the underlying [os.ReadFile]
// or yaml.v3 decode error. Safe for concurrent reads of the same file.
//
// Examples:
//
//	cfg, err := envkit.Load("packages.yaml")
//	if err != nil {
//		return err
//	}
//	if err := cfg.Validate(providers.All()); err != nil {
//		return err
//	}
func Load(file string) (*Config, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", file, err)
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("parse %s: %w", file, err)
	}
	migrated, err := util.RenameLegacyKey(&doc, "plugins", "packages")
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", file, err)
	}
	if migrated {
		fmt.Fprintf(os.Stderr, "warning: %s: key \"plugins\" is deprecated; rename it to \"packages\"\n", file)
	}
	var cfg Config
	if err := doc.Decode(&cfg); err != nil {
		return nil, fmt.Errorf("parse %s: %w", file, err)
	}
	return &cfg, nil
}

// URLChecker is an optional interface implemented by a [Provider] that imposes
// validation rules on [Package.URL] (or provider-specific fields such as
// [Package.Tap]). [Config.Validate] type-asserts each provider to URLChecker.
type URLChecker interface {
	// CheckURL inspects p and returns a descriptive error if p violates the
	// provider's URL or source constraints, or nil when valid.
	CheckURL(p Package) error
}

// Validate checks every entry in c.Packages for manifest errors before any
// provider commands run.
//
// Purpose: catch schema, provider-field, dependency, and cycle mistakes up
// front so batch installs do not fail halfway through.
//
// Value: collects every error in a single pass via [errors.Join] instead of
// stopping on the first invalid entry, letting users fix all issues at once.
//
// Impact: called by CLI loaders, interactive wizards, and `packages doctor`
// prior to mutating disk or invoking providers. Checks performed:
//   - Every entry must have a non-empty [Package.Label] and labels must be unique.
//   - Entries with a non-empty Provider must match a key in providers, pass
//     [URLChecker.CheckURL] (if implemented), restrict Interpreter/Args to
//     `curl` (Args requiring Interpreter), restrict Save to `git`, restrict
//     Cask and Tap to `brew`, and have no whitespace-only Tags.
//   - Entries with an empty Provider skip provider/field/tag checks because
//     [Manager] intentionally skips provider-less entries at runtime.
//   - Every [Dependency] must have a non-empty Name matching a label in
//     c.Packages, and the dependency graph must be acyclic.
//
// Arguments:
//   - providers: map of supported provider names to [Provider] implementations
//     (typically providers.All()); nil causes any non-empty Provider to fail.
//
// Returns nil when valid, or an [errors.Join] multi-error listing every problem.
// Does not mutate c; safe for concurrent calls on an immutable [Config].
//
// Examples:
//
//	if err := cfg.Validate(providers.All()); err != nil {
//		return fmt.Errorf("invalid manifest: %w", err)
//	}
func (c *Config) Validate(providers map[string]Provider) error {
	var errs []error
	seen := make(map[string]bool, len(c.Packages))
	for i, p := range c.Packages {
		label := p.Label()
		if label == "" {
			errs = append(errs, fmt.Errorf("packages[%d]: needs a name or executable", i))
		} else if seen[label] {
			errs = append(errs, fmt.Errorf("duplicate package %q", label))
		}
		seen[label] = true
		if p.Provider == "" {
			continue
		}
		prov, ok := providers[p.Provider]
		if !ok {
			errs = append(errs, fmt.Errorf("packages[%d] %q: unknown provider %q", i, label, p.Provider))
			continue
		}
		if checker, ok := prov.(URLChecker); ok {
			if err := checker.CheckURL(p); err != nil {
				errs = append(errs, fmt.Errorf("packages[%d] %q: %w", i, label, err))
			}
		}
		if p.Interpreter != "" && p.Provider != "curl" {
			errs = append(
				errs,
				fmt.Errorf("packages[%d] %q: interpreter is only supported for curl provider", i, label),
			)
		}
		if len(p.Args) > 0 && (p.Provider != "curl" || p.Interpreter == "") {
			errs = append(
				errs,
				fmt.Errorf(
					"packages[%d] %q: args is only supported for curl provider with interpreter",
					i,
					label,
				),
			)
		}
		if p.Save && p.Provider != "git" {
			errs = append(
				errs,
				fmt.Errorf("packages[%d] %q: save is only supported for git provider", i, label),
			)
		}
		if p.Cask && p.Provider != "brew" {
			errs = append(
				errs,
				fmt.Errorf("packages[%d] %q: cask is only supported for brew provider", i, label),
			)
		}
		if p.Tap != "" && p.Provider != "brew" {
			errs = append(
				errs,
				fmt.Errorf("packages[%d] %q: tap is only supported for brew provider", i, label),
			)
		}
		for _, tag := range p.Tags {
			if strings.TrimSpace(tag) == "" {
				errs = append(errs, fmt.Errorf("packages[%d] %q: tag cannot be empty", i, label))
			}
		}
	}
	for i, p := range c.Packages {
		label := p.Label()
		for _, dep := range p.Dependencies {
			if dep.Name == "" {
				errs = append(errs, fmt.Errorf("packages[%d] %q: dependency needs a name", i, label))
			} else if !seen[dep.Name] {
				errs = append(errs, fmt.Errorf("packages[%d] %q: unknown dependency %q", i, label, dep.Name))
			}
		}
	}
	if _, err := topoSort(c.Packages); err != nil {
		errs = append(errs, err)
	}

	// Validate dotfiles
	dotfileSeen := make(map[string]bool, len(c.Dotfiles))
	for i, d := range c.Dotfiles {
		if d.Name == "" {
			errs = append(errs, fmt.Errorf("dotfiles[%d]: needs a name", i))
		} else if dotfileSeen[d.Name] {
			errs = append(errs, fmt.Errorf("duplicate dotfile %q", d.Name))
		}
		dotfileSeen[d.Name] = true

		if d.Target == "" {
			errs = append(errs, fmt.Errorf("dotfiles[%d] %q: target is required", i, d.Name))
		}
		if d.Source == "" && d.URL == "" {
			errs = append(errs, fmt.Errorf("dotfiles[%d] %q: needs either source or url", i, d.Name))
		}

		provider := d.ProviderOrDefault()
		if provider != "local" && provider != "git" && provider != "github" && provider != "curl" {
			errs = append(errs, fmt.Errorf("dotfiles[%d] %q: unknown provider %q", i, d.Name, provider))
		}

		if d.URL != "" && provider != "git" && provider != "github" && provider != "curl" {
			errs = append(errs, fmt.Errorf(
				"dotfiles[%d] %q: url is only valid for git, github, or curl providers",
				i, d.Name,
			))
		}

		for _, tag := range d.Tags {
			if strings.TrimSpace(tag) == "" {
				errs = append(errs, fmt.Errorf("dotfiles[%d] %q: tag cannot be empty", i, d.Name))
			}
		}

		// Validate dotfile dependencies (can reference both packages and dotfiles)
		for _, dep := range d.Dependencies {
			if dep.Name == "" {
				errs = append(errs, fmt.Errorf("dotfiles[%d] %q: dependency needs a name", i, d.Name))
			} else if !seen[dep.Name] {
				errs = append(errs, fmt.Errorf("dotfiles[%d] %q: unknown dependency %q", i, d.Name, dep.Name))
			}
		}
	}

	return errors.Join(errs...)
}

// ErrPackageExists is wrapped by [AddPackage] when an entry with the same
// [Package.Label] already exists in the manifest; match it with [errors.Is].
var ErrPackageExists = errors.New("already exists")

// AddPackage inserts p into the `packages` sequence of file, sorts all entries
// ascending by label (case-insensitive, with case-sensitive tie-breaking), and
// writes the updated YAML back to file.
//
// Purpose: add a new package entry to packages.yaml without clobbering user
// comments, formatting, top-level keys, or leading "---" markers.
//
// Value: callers get comment-preserving AST updates and canonical alphabetical
// sorting while failing fast on duplicate labels.
//
// Impact: rewrites file in place via [os.WriteFile] (mode 0644, non-atomic).
// Does not call [Config.Validate]; callers must validate p beforehand.
//
// Why it exists: round-tripping through [Config] via yaml.Marshal strips all
// user comments and resets field layout, so editing uses the raw [yaml.Node] AST.
//
// Arguments:
//   - file: filesystem path to an existing packages YAML file containing a
//     top-level `packages` sequence.
//   - p: package entry to insert; fails with [ErrPackageExists] if any entry
//     already has the same [Package.Label].
//
// Returns an error wrapping [ErrPackageExists] on duplicate label, or an I/O
// or YAML structure error if reading, parsing, encoding, or writing fails.
// Not safe for concurrent writes to the same file.
//
// Examples:
//
//	err := envkit.AddPackage("packages.yaml", envkit.Package{
//		Name:     "jq",
//		Provider: "brew",
//	})
//	if errors.Is(err, envkit.ErrPackageExists) {
//		// package already declared
//	}
func AddPackage(file string, p Package) error {
	return writePackage(file, p, false)
}

// UpsertPackage replaces the first entry in file whose label matches p.Label()
// or appends p if no match exists, re-sorts the `packages` sequence ascending by
// label, and writes the updated YAML AST back to file.
//
// Purpose: support editing existing entries (`packages edit`, `packages browse`,
// `packages add --force`) while preserving surrounding YAML comments and keys.
//
// Impact: rewrites file in place via [os.WriteFile] (mode 0644, non-atomic).
// Does not call [Config.Validate] and does not rewrite references in other
// packages when a package is renamed.
//
// Arguments:
//   - file: filesystem path to an existing packages YAML file.
//   - p: package entry to insert or replace, matched by [Package.Label].
//
// Returns any read, parse, encode, or write error. Not safe for concurrent
// writes to the same file.
//
// Examples:
//
//	err := envkit.UpsertPackage("packages.yaml", envkit.Package{
//		Name:     "jq",
//		Provider: "brew",
//		Version:  "1.7.1",
//	})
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
	return writeYAML(file, doc)
}

// RemovePackage deletes the first entry in file's `packages` sequence whose
// label matches name and writes the updated YAML AST back to file.
//
// Purpose: remove a package from packages.yaml while keeping surrounding user
// comments, formatting, and top-level keys intact.
//
// Impact: rewrites file in place via [os.WriteFile] (mode 0644, non-atomic).
// Does not remove dangling references to name inside other packages'
// Dependencies lists.
//
// Arguments:
//   - file: filesystem path to an existing packages YAML file.
//   - name: exact [Package.Label] (`name`, or `executable` when `name` is
//     absent) to delete.
//
// Returns an error if name is not found or if reading, parsing, or writing
// fails. Not safe for concurrent writes to the same file.
//
// Examples:
//
//	if err := envkit.RemovePackage("packages.yaml", "jq"); err != nil {
//		return err
//	}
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
	return writeYAML(file, doc)
}

// AddDependencies appends each non-empty dependency in deps to every package
// listed in pkgNames inside file, skipping dependencies already declared on
// that package, and writes the updated YAML AST back to file when changed.
//
// Purpose: persist `--depends-on` flags added during `packages install` without
// reformatting the rest of packages.yaml.
//
// Impact: rewrites file in place (mode 0644, non-atomic) only if at least one
// dependency was added; skips disk I/O entirely when pkgNames or deps is empty.
// Replaces any malformed non-sequence `dependencies` field with a new sequence.
// Does not validate that each dependency exists in file or check for cycles.
//
// Arguments:
//   - file: filesystem path to an existing packages YAML file.
//   - pkgNames: labels of existing packages to update; empty is a no-op.
//   - deps: dependency labels to append; empty strings and duplicates are
//     skipped.
//
// Returns an error before writing if any package in pkgNames is not found, or
// if reading, parsing, encoding, or writing fails. Not safe for concurrent
// writes to the same file.
//
// Examples:
//
//	err := envkit.AddDependencies("packages.yaml", []string{"fzf-tab"}, []string{"git"})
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
	return writeYAML(file, doc)
}

// AddCommands appends each non-empty shell command in cmds to every package
// listed in pkgNames inside file, skipping exact duplicates already declared
// on that package, and writes the updated YAML AST back to file when changed.
//
// Purpose: persist `--command` flags supplied to `packages install` without
// disturbing surrounding YAML comments or keys.
//
// Impact: rewrites file in place (mode 0644, non-atomic) only if at least one
// command was added; skips disk I/O entirely when pkgNames or cmds is empty.
// Replaces any malformed non-sequence `commands` field with a new sequence.
//
// Arguments:
//   - file: filesystem path to an existing packages YAML file.
//   - pkgNames: labels of existing packages to update; empty is a no-op.
//   - cmds: post-install shell command strings to append; empty strings and
//     exact duplicates are skipped.
//
// Returns an error before writing if any package in pkgNames is not found, or
// if reading, parsing, or writing fails. Not safe for concurrent writes to the
// same file.
//
// Examples:
//
//	err := envkit.AddCommands("packages.yaml", []string{"diff-so-fancy"}, []string{
//		`git config --global core.pager "diff-so-fancy | less --tabs=4 -RF"`,
//	})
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
	return writeYAML(file, doc)
}

// AddTags appends each trimmed, non-empty tag in tags to every package listed
// in pkgNames inside file, skipping tags already present (case-insensitive),
// and writes the updated YAML AST back to file when changed.
//
// Purpose: persist `--tags` flags supplied to `packages install` while
// preserving original tag casing on new entries and keeping YAML comments.
//
// Impact: rewrites file in place (mode 0644, non-atomic) only if at least one
// tag was added; skips disk I/O entirely when pkgNames or tags is empty.
// Replaces any malformed non-sequence `tags` field with a new sequence.
//
// Arguments:
//   - file: filesystem path to an existing packages YAML file.
//   - pkgNames: labels of existing packages to update; empty is a no-op.
//   - tags: tag strings to append; trimmed whitespace-only entries and
//     case-insensitive duplicates are skipped.
//
// Returns an error before writing if any package in pkgNames is not found, or
// if reading, parsing, or writing fails. Not safe for concurrent writes to the
// same file.
//
// Examples:
//
//	err := envkit.AddTags("packages.yaml", []string{"kubectl", "k9s"}, []string{"k8s"})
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
	return writeYAML(file, doc)
}

// SetSudo sets `sudo: true` or removes the `sudo` key on every package listed
// in pkgNames inside file and writes the updated YAML AST back to file when
// changed.
//
// Purpose: persist `--sudo` overrides from `packages install` without
// reformatting packages.yaml or leaving redundant `sudo: false` keys behind.
//
// Impact: rewrites file in place (mode 0644, non-atomic) only if at least one
// entry changed; skips disk I/O entirely when pkgNames is empty.
//
// Arguments:
//   - file: filesystem path to an existing packages YAML file.
//   - pkgNames: labels of existing packages to update; empty is a no-op.
//   - sudo: true sets/adds `sudo: true`; false deletes the `sudo` key if
//     present.
//
// Returns an error before writing if any package in pkgNames is not found, or
// if reading, parsing, or writing fails. Not safe for concurrent writes to the
// same file.
//
// Examples:
//
//	err := envkit.SetSudo("packages.yaml", []string{"goto"}, true)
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
	return writeYAML(file, doc)
}

// loadPackagesNode parses file into a yaml.v3 document AST and returns the root
// document node and the top-level `packages` sequence node, failing if the file
// is not a top-level mapping or lacks a sequence-valued `packages` key.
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
// mirroring [Package.Label] (`name` if non-empty, else `executable`, or "").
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

// writeYAML encodes doc with 2-space indentation, re-prepends "---\n" if file
// originally had one (yaml.v3 drops document start markers on encode), and
// overwrites file with mode 0644.
func writeYAML(file string, doc *yaml.Node) error {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(doc); err != nil {
		return err
	}
	if err := enc.Close(); err != nil {
		return err
	}
	// yaml.v3 drops the leading "---" marker; keep it if the file had one.
	out := buf.Bytes()
	if orig, err := os.ReadFile(file); err == nil && bytes.HasPrefix(orig, []byte("---\n")) {
		out = append([]byte("---\n"), out...)
	}
	return os.WriteFile(file, out, 0o644)
}

// Select returns the packages in c.Packages whose [Package.Label] matches
// names, preserving the order (and any duplicates) given in names.
//
// Purpose: resolve user-supplied positional package arguments to manifest
// entries with clear unknown-package errors.
//
// Impact: when names is empty, returns c.Packages directly without copying
// (callers must not mutate the returned slice in place if c remains in use).
// If c.Packages contains duplicate labels, later entries win in the lookup map.
//
// Arguments:
//   - names: package labels to select; empty or nil selects all c.Packages.
//
// Returns the matching slice, or an error naming the first unknown package.
// Safe for concurrent calls on an immutable [Config].
//
// Examples:
//
//	pkgs, err := cfg.Select([]string{"jq", "rg"})
//	all, err := cfg.Select(nil)
func (c *Config) Select(names []string) ([]Package, error) {
	if len(names) == 0 {
		return c.Packages, nil
	}
	byName := make(map[string]Package, len(c.Packages))
	for _, p := range c.Packages {
		byName[p.Label()] = p
	}
	out := make([]Package, 0, len(names))
	for _, n := range names {
		p, ok := byName[n]
		if !ok {
			return nil, fmt.Errorf("unknown package %q", n)
		}
		out = append(out, p)
	}
	return out, nil
}

// SelectWithDeps returns the packages matching names (or all c.Packages when
// names is empty) together with all transitive [Package.Dependencies],
// topologically ordered so every dependency precedes every dependent.
//
// Purpose: compute the minimal install closure for `envkit packages install`
// so installing a subset of packages also installs their prerequisites first.
//
// Value: callers receive a deduplicated, cycle-checked, dependency-ordered
// slice ready to pass directly to [Manager.Install].
//
// Impact: used by `packages install`, `packages add --install`, and
// `packages browse`. Passing expanded results through [topoSort] catches
// dependency cycles even though the initial DFS traversal uses a visited set.
//
// Arguments:
//   - names: package labels to select; empty or nil selects all c.Packages.
//
// Returns the dependency-ordered slice, or an error if any requested label or
// transitive dependency does not exist in c.Packages or if a cycle exists.
// Safe for concurrent calls on an immutable [Config].
//
// Examples:
//
//	// If "a" depends on "b" and "b" depends on "c", returns [c, b, a].
//	pkgs, err := cfg.SelectWithDeps([]string{"a"})
func (c *Config) SelectWithDeps(names []string) ([]Package, error) {
	selected, err := c.Select(names)
	if err != nil {
		return nil, err
	}
	byName := make(map[string]Package, len(c.Packages))
	for _, p := range c.Packages {
		byName[p.Label()] = p
	}
	included := make(map[string]bool, len(selected))
	var expanded []Package
	var collect func(p Package) error
	collect = func(p Package) error {
		label := p.Label()
		if included[label] {
			return nil
		}
		included[label] = true
		for _, dep := range p.Dependencies {
			dp, ok := byName[dep.Name]
			if !ok {
				return fmt.Errorf("%s: unknown dependency %q", label, dep.Name)
			}
			if err := collect(dp); err != nil {
				return err
			}
		}
		expanded = append(expanded, p)
		return nil
	}
	for _, p := range selected {
		if err := collect(p); err != nil {
			return nil, err
		}
	}
	return topoSort(expanded)
}

// topoSort orders pkgs with a 3-color DFS (unvisited/visiting/visited) so
// every dependency also present in pkgs precedes its dependents while keeping
// input order among independent packages. Dependencies absent from pkgs are
// ignored; cycles return an error naming a package in the cycle.
func topoSort(pkgs []Package) ([]Package, error) {
	byName := make(map[string]Package, len(pkgs))
	for _, p := range pkgs {
		byName[p.Label()] = p
	}
	const (
		unvisited = 0
		visiting  = 1
		visited   = 2
	)
	state := make(map[string]int, len(pkgs))
	out := make([]Package, 0, len(pkgs))
	var visit func(label string) error
	visit = func(label string) error {
		switch state[label] {
		case visited:
			return nil
		case visiting:
			return fmt.Errorf("dependency cycle involving %q", label)
		}
		state[label] = visiting
		p := byName[label]
		for _, dep := range p.Dependencies {
			if _, ok := byName[dep.Name]; ok {
				if err := visit(dep.Name); err != nil {
					return err
				}
			}
		}
		state[label] = visited
		out = append(out, p)
		return nil
	}
	for _, p := range pkgs {
		if err := visit(p.Label()); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// HasAnyTag reports whether p declares at least one tag matching any trimmed,
// non-empty entry in tags (case-insensitive). Returns true when tags is empty
// or contains only whitespace-only strings.
func (p Package) HasAnyTag(tags []string) bool {
	if len(tags) == 0 {
		return true
	}
	want := make(map[string]bool, len(tags))
	for _, t := range tags {
		t = strings.ToLower(strings.TrimSpace(t))
		if t != "" {
			want[t] = true
		}
	}
	if len(want) == 0 {
		return true
	}
	for _, pt := range p.Tags {
		if want[strings.ToLower(strings.TrimSpace(pt))] {
			return true
		}
	}
	return false
}

// FilterByTags returns the subset of pkgs declaring at least one tag in tags
// (case-insensitive, trimmed), preserving input order. When tags is empty,
// pkgs is returned directly without copying.
func FilterByTags(pkgs []Package, tags []string) []Package {
	if len(tags) == 0 {
		return pkgs
	}
	out := make([]Package, 0, len(pkgs))
	for _, p := range pkgs {
		if p.HasAnyTag(tags) {
			out = append(out, p)
		}
	}
	return out
}

// FilterByProviders returns the subset of pkgs whose Provider matches any
// trimmed, non-empty entry in providers (case-insensitive), preserving input
// order. When providers is empty or blank-only, pkgs is returned directly.
func FilterByProviders(pkgs []Package, providers []string) []Package {
	if len(providers) == 0 {
		return pkgs
	}
	want := make(map[string]bool, len(providers))
	for _, pr := range providers {
		pr = strings.ToLower(strings.TrimSpace(pr))
		if pr != "" {
			want[pr] = true
		}
	}
	if len(want) == 0 {
		return pkgs
	}
	out := make([]Package, 0, len(pkgs))
	for _, p := range pkgs {
		if want[strings.ToLower(strings.TrimSpace(p.Provider))] {
			out = append(out, p)
		}
	}
	return out
}

// MatchesQuery reports whether trimmed query matches p (case-insensitive):
// substring match against Name, Executable, Provider, URL, Version, Package,
// Tap, Target, Interpreter, Docs, Description, Tags, Dependencies names, or
// Commands, or exact match against "save", "sudo", or "cask" when the
// corresponding boolean field is true (Args is not searched). Returns true
// when trimmed query is empty.
func (p Package) MatchesQuery(query string) bool {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return true
	}
	fields := []string{
		p.Name,
		p.Executable,
		p.Provider,
		p.URL,
		p.Version,
		p.Package,
		p.Tap,
		p.Target,
		p.Interpreter,
		p.Docs,
		p.Description,
	}
	for _, f := range fields {
		if strings.Contains(strings.ToLower(f), q) {
			return true
		}
	}
	for _, t := range p.Tags {
		if strings.Contains(strings.ToLower(t), q) {
			return true
		}
	}
	for _, d := range p.Dependencies {
		if strings.Contains(strings.ToLower(d.Name), q) {
			return true
		}
	}
	for _, c := range p.Commands {
		if strings.Contains(strings.ToLower(c), q) {
			return true
		}
	}
	if p.Save && q == "save" {
		return true
	}
	if p.Sudo && q == "sudo" {
		return true
	}
	if p.Cask && q == "cask" {
		return true
	}
	return false
}

// SearchPackages filters pkgs by tags and query terms, preserving input order.
//
// Purpose: power `envkit packages search` with combined tag filtering and
// free-text matching across package metadata.
//
// Value: applies tag filtering and query matching in one consistent pass
// (logical OR within tags, logical OR within queries, logical AND between the
// two filters).
//
// Arguments:
//   - pkgs: candidate packages to search.
//   - queries: free-text terms tested via [Package.MatchesQuery]; blank entries
//     are ignored, and an empty/blank-only slice disables query filtering.
//   - tags: tag filter passed to [FilterByTags]; empty disables tag filtering.
//
// Returns the matching subset of pkgs (may alias pkgs directly when both
// filters are empty). Safe for concurrent use.
//
// Examples:
//
//	matched := envkit.SearchPackages(cfg.Packages, []string{"grep"}, []string{"search"})
//	matched = envkit.SearchPackages(cfg.Packages, []string{"k8s", "helm"}, nil)
func SearchPackages(pkgs []Package, queries, tags []string) []Package {
	filtered := FilterByTags(pkgs, tags)
	var cleanQueries []string
	for _, q := range queries {
		q = strings.TrimSpace(q)
		if q != "" {
			cleanQueries = append(cleanQueries, q)
		}
	}
	if len(cleanQueries) == 0 {
		return filtered
	}
	out := make([]Package, 0, len(filtered))
	for _, p := range filtered {
		for _, q := range cleanQueries {
			if p.MatchesQuery(q) {
				out = append(out, p)
				break
			}
		}
	}
	return out
}
