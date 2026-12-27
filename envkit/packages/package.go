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
	return util.WriteYAML(file, doc)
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
	return util.WriteYAML(file, doc)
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
	return util.WriteYAML(file, doc)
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
	return util.WriteYAML(file, doc)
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
	return util.WriteYAML(file, doc)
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
	return util.WriteYAML(file, doc)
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
