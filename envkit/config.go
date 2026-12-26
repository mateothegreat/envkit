// Package envkit loads, validates, edits, and manages tool installations
// declared in a packages.yaml file.
//
// Each entry in packages.yaml names a package provider (such as asdf, brew,
// go, npm, pnpm, curl, or helm). Package envkit defines the core data types,
// configuration operations, command runner abstraction, and concurrency
// orchestrator ([Manager]), while concrete provider implementations live in
// the sibling package github.com/mateothegreat/envkit/envkit/providers so they can be
// injected via [Manager.Providers] without creating an import cycle.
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

	"gopkg.in/yaml.v3"
)

// Dependency references another package (by its [Package.Label]) that must be
// installed before the declaring package.
type Dependency struct {
	// Name is the label of the required package in packages.yaml.
	Name string `yaml:"name"`
}

// Package represents a single tool entry under the `plugins` list in
// packages.yaml.
//
// Not every field applies to every provider: for example, `URL` is required by
// go, curl, and helm, optional for asdf (when adding a non-default plugin
// repo), and rejected by brew, npm, and pnpm (which use registry/formula names
// instead). Use [Config.Validate] to check provider-specific field rules.
type Package struct {
	// Name is the primary human-readable identifier used on the CLI (for
	// example `envkit packages install <name>`). When empty,
	// [Package.Label] falls back to Executable.
	Name string `yaml:"name,omitempty"`
	// Executable is the binary name placed on PATH by the package (for
	// example `rg` for `ripgrep`). Used by PATH-based status checks and by
	// providers that locate installed binaries on disk.
	Executable string `yaml:"executable,omitempty"`
	// Provider names the package manager responsible for this entry (such as
	// "asdf", "brew", "go", "npm", "pnpm", "curl", or "helm"). An empty
	// provider causes [Manager] actions to skip the entry rather than fail.
	Provider string `yaml:"provider,omitempty"`
	// URL is the provider-specific installation source: a Go module path
	// without scheme for `go`, an HTTP(S) binary URL for `curl`, a plugin URL
	// for `helm`, or a git plugin repository URL for `asdf`. Human-facing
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
	// ensures is tapped before installing or upgrading the formula.
	Tap string `yaml:"tap,omitempty"`
	// Cask, when true on a `brew` package, passes `--cask` to Homebrew install,
	// upgrade, uninstall, and status commands instead of treating the entry as
	// a formula.
	Cask bool `yaml:"cask,omitempty"`
	// Target overrides the destination directory for binary-installing
	// providers (`github` and `curl`), taking precedence over
	// [Config.InstallPath] (for example "/usr/local/bin"). A leading "~" is
	// expanded to the user's home directory.
	Target string `yaml:"target,omitempty"`
	// Interpreter, when set on a `curl` package, causes the downloaded URL to
	// be executed via `<interpreter> <downloaded-script>` instead of being
	// saved directly as an executable binary.
	Interpreter string `yaml:"interpreter,omitempty"`
	// Args lists arguments passed to the installer script of a `curl` package
	// that sets Interpreter, as `<interpreter> <script> <args...>`. Use it to
	// make installers non-interactive (for example "--yes"), because envkit
	// cannot answer prompts an installer reads from the terminal.
	Args []string `yaml:"args,omitempty"`
	// Save, when true on a `git` package, keeps the cloned repository at Target
	// (or `<InstallPath>/<label>`). When false, `git` clones into a temporary
	// directory, runs any post-install Commands inside that checkout, and
	// deletes the temporary directory afterward.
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

// Config is the top-level YAML structure of a packages.yaml file.
type Config struct {
	// InstallPath is the destination directory for binaries downloaded by the
	// `curl` provider. A leading "~" is expanded to the user's home directory.
	// When empty, the curl provider defaults to "~/.local/bin".
	InstallPath string `yaml:"install_path,omitempty"`
	// Plugins is the ordered list of packages managed by envkit.
	Plugins []Package `yaml:"plugins"`
}

// Label returns the canonical name used to address p on the command line and
// in progress output. If Name is empty, it falls back to Executable so minimal
// entries that only declare an executable still have a usable identifier.
func (p Package) Label() string {
	if p.Name != "" {
		return p.Name
	}
	return p.Executable
}

// VersionOrLatest returns p.Version when set, or "latest" when p.Version is
// empty. Providers call this instead of reading Version directly so omitted
// versions behave consistently across all providers.
func (p Package) VersionOrLatest() string {
	if p.Version == "" {
		return "latest"
	}
	return p.Version
}

// PkgName returns the package identifier passed to provider commands (such as
// `brew install` or `npm install -g`). It prefers p.Package when set and falls
// back to [Package.Label].
func (p Package) PkgName() string {
	if p.Package != "" {
		return p.Package
	}
	return p.Label()
}

// BinName returns the executable filename installed by p. It prefers
// p.Executable when set; otherwise it derives the binary name from the last
// path segment of p.URL (stripping any "@version" suffix), which matches how
// `go install` names compiled binaries.
func (p Package) BinName() string {
	if p.Executable != "" {
		return p.Executable
	}
	return path.Base(strings.SplitN(p.URL, "@", 2)[0])
}

// Load reads and unmarshals the YAML file at path file into a [Config].
//
// Parameters:
//   - file: filesystem path to the packages YAML file (for example "packages.yaml").
//
// Returns the parsed [Config], or an error wrapped with file context if
// reading or YAML decoding fails. Load does not run [Config.Validate].
func Load(file string) (*Config, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", file, err)
	}
	var cfg Config
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("parse %s: %w", file, err)
	}
	return &cfg, nil
}

// URLChecker is an optional interface implemented by a [Provider] that imposes
// rules on [Package.URL] (for example requiring a module path without scheme,
// requiring an http(s) URL, or disallowing URLs altogether). [Config.Validate]
// type-asserts each provider to URLChecker when validating entries.
type URLChecker interface {
	// CheckURL inspects p.URL and returns a descriptive error if p violates
	// the provider's URL requirements, or nil when valid.
	CheckURL(p Package) error
}

// Validate checks every entry in c.Plugins for configuration mistakes that
// would otherwise fail mid-run: missing names/executables, duplicate package
// labels, unknown provider names, and provider-specific URL errors via
// [URLChecker].
//
// Entries with an empty Provider are permitted and skipped during validation
// because [Manager] intentionally skips provider-less entries at runtime.
//
// Parameters:
//   - providers: registry mapping provider names to [Provider] implementations
//     (typically providers.All()).
//
// Returns all discovered problems combined via [errors.Join], or nil if valid.
func (c *Config) Validate(providers map[string]Provider) error {
	var errs []error
	seen := make(map[string]bool, len(c.Plugins))
	for i, p := range c.Plugins {
		label := p.Label()
		if label == "" {
			errs = append(errs, fmt.Errorf("plugins[%d]: needs a name or executable", i))
		} else if seen[label] {
			errs = append(errs, fmt.Errorf("duplicate package %q", label))
		}
		seen[label] = true
		if p.Provider == "" {
			continue
		}
		prov, ok := providers[p.Provider]
		if !ok {
			errs = append(errs, fmt.Errorf("plugins[%d] %q: unknown provider %q", i, label, p.Provider))
			continue
		}
		if checker, ok := prov.(URLChecker); ok {
			if err := checker.CheckURL(p); err != nil {
				errs = append(errs, fmt.Errorf("plugins[%d] %q: %w", i, label, err))
			}
		}
		if p.Interpreter != "" && p.Provider != "curl" {
			errs = append(errs, fmt.Errorf("plugins[%d] %q: interpreter is only supported for curl provider", i, label))
		}
		if len(p.Args) > 0 && (p.Provider != "curl" || p.Interpreter == "") {
			errs = append(errs, fmt.Errorf("plugins[%d] %q: args is only supported for curl provider with interpreter", i, label))
		}
		if p.Save && p.Provider != "git" {
			errs = append(errs, fmt.Errorf("plugins[%d] %q: save is only supported for git provider", i, label))
		}
		if p.Cask && p.Provider != "brew" {
			errs = append(errs, fmt.Errorf("plugins[%d] %q: cask is only supported for brew provider", i, label))
		}
		if p.Tap != "" && p.Provider != "brew" {
			errs = append(errs, fmt.Errorf("plugins[%d] %q: tap is only supported for brew provider", i, label))
		}
		for _, tag := range p.Tags {
			if strings.TrimSpace(tag) == "" {
				errs = append(errs, fmt.Errorf("plugins[%d] %q: tag cannot be empty", i, label))
			}
		}
	}
	for i, p := range c.Plugins {
		label := p.Label()
		for _, dep := range p.Dependencies {
			if dep.Name == "" {
				errs = append(errs, fmt.Errorf("plugins[%d] %q: dependency needs a name", i, label))
			} else if !seen[dep.Name] {
				errs = append(errs, fmt.Errorf("plugins[%d] %q: unknown dependency %q", i, label, dep.Name))
			}
		}
	}
	if _, err := topoSort(c.Plugins); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// ErrPackageExists is wrapped by [AddPackage] when a package with the same
// label is already present in the packages file.
var ErrPackageExists = errors.New("already exists")

// AddPackage appends p to the `plugins` sequence in file, sorts all entries
// ascending by label (case-insensitive, with case-sensitive tie-breaking), and
// writes the result back to file.
//
// It manipulates the raw yaml.v3 AST ([yaml.Node]) rather than round-tripping
// through [Config] so comments, top-level keys (like `install_path`), and
// existing field ordering are preserved.
//
// Parameters:
//   - file: filesystem path to the packages YAML file to modify in place.
//   - p: package entry to insert; fails if another entry already has the same
//     [Package.Label].
//
// Returns an error wrapping [ErrPackageExists] if the package already exists,
// or an error if the file cannot be read or parsed, the `plugins` key is
// missing/malformed, or writing fails.
func AddPackage(file string, p Package) error {
	return writePackage(file, p, false)
}

// UpsertPackage replaces the existing entry in file whose label matches
// p.Label() or appends p when no matching entry exists, keeps the `plugins`
// sequence sorted ascending by label, and writes the result back to file.
//
// Parameters:
//   - file: filesystem path to the packages YAML file to modify in place.
//   - p: package entry to insert or replace.
func UpsertPackage(file string, p Package) error {
	return writePackage(file, p, true)
}

func writePackage(file string, p Package, replace bool) error {
	cfg, err := Load(file)
	if err != nil {
		return err
	}
	if !replace {
		for _, existing := range cfg.Plugins {
			if existing.Label() == p.Label() {
				return fmt.Errorf("package %q %w in %s", p.Label(), ErrPackageExists, file)
			}
		}
	}

	doc, seq, err := loadPluginsNode(file)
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

// RemovePackage deletes the first entry in file's `plugins` sequence whose
// label matches name and writes the updated YAML AST back to file.
//
// Using [yaml.Node] preserves surrounding comments, formatting, and top-level
// keys in the file.
//
// Parameters:
//   - file: filesystem path to the packages YAML file to modify in place.
//   - name: package label (matching `name`, or `executable` when `name` is absent)
//     to remove.
//
// Returns an error if name is not found or if reading, parsing, or writing
// fails.
func RemovePackage(file, name string) error {
	doc, seq, err := loadPluginsNode(file)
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

// AddDependencies appends each dependency in deps to every package listed in
// pkgNames inside file, skipping dependencies already declared on a package,
// and writes the updated YAML AST back to file.
//
// Using [yaml.Node] preserves surrounding comments, formatting, and top-level
// keys in the file.
//
// Parameters:
//   - file: filesystem path to the packages YAML file to modify in place.
//   - pkgNames: labels of existing packages in file to update.
//   - deps: dependency package labels to append to each target package.
//
// Returns an error if any target package is not found or if reading, parsing,
// encoding, or writing fails.
func AddDependencies(file string, pkgNames, deps []string) error {
	if len(pkgNames) == 0 || len(deps) == 0 {
		return nil
	}
	doc, seq, err := loadPluginsNode(file)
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

// AddCommands appends each shell command in cmds to every package listed in
// pkgNames inside file, skipping commands already declared on a package, and
// writes the updated YAML AST back to file.
//
// Using [yaml.Node] preserves surrounding comments, formatting, and top-level
// keys in the file.
//
// Parameters:
//   - file: filesystem path to the packages YAML file to modify in place.
//   - pkgNames: labels of existing packages in file to update.
//   - cmds: post-install shell commands to append to each target package.
//
// Returns an error if any target package is not found or if reading, parsing,
// or writing fails.
func AddCommands(file string, pkgNames, cmds []string) error {
	if len(pkgNames) == 0 || len(cmds) == 0 {
		return nil
	}
	doc, seq, err := loadPluginsNode(file)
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

// AddTags appends each tag in tags to every package listed in pkgNames inside
// file, skipping tags already declared on a package (case-insensitive), and
// writes the updated YAML AST back to file.
//
// Parameters:
//   - file: filesystem path to the packages YAML file to modify in place.
//   - pkgNames: labels of existing packages in file to update.
//   - tags: tag strings to append to each target package.
func AddTags(file string, pkgNames, tags []string) error {
	if len(pkgNames) == 0 || len(tags) == 0 {
		return nil
	}
	doc, seq, err := loadPluginsNode(file)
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

// SetSudo sets or clears the `sudo` flag on every package listed in pkgNames
// inside file and writes the updated YAML AST back to file.
//
// Parameters:
//   - file: filesystem path to the packages YAML file to modify in place.
//   - pkgNames: labels of existing packages in file to update.
//   - sudo: whether to set `sudo: true` (or remove the key when false).
func SetSudo(file string, pkgNames []string, sudo bool) error {
	if len(pkgNames) == 0 {
		return nil
	}
	doc, seq, err := loadPluginsNode(file)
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

// loadPluginsNode parses file into a yaml.v3 document AST and locates the
// sequence node stored under the top-level `plugins` key.
//
// Parameters:
//   - file: path to the YAML file to parse.
//
// Returns the root document node, the `plugins` sequence node, or an error if
// the file is unreadable, invalid YAML, not a top-level mapping, or lacks a
// sequence-valued `plugins` key.
func loadPluginsNode(file string) (*yaml.Node, *yaml.Node, error) {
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
	root := doc.Content[0]
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value == "plugins" {
			seq := root.Content[i+1]
			if seq.Kind != yaml.SequenceNode {
				return nil, nil, fmt.Errorf("%s: plugins must be a list", file)
			}
			return &doc, seq, nil
		}
	}
	return nil, nil, fmt.Errorf("%s: no plugins key", file)
}

// nodeLabel extracts the package label from a YAML mapping node, mirroring
// [Package.Label]: it returns the non-empty `name` scalar if present, and
// otherwise falls back to `executable` (or "" for non-mapping nodes).
//
// Parameters:
//   - n: a single element node from the `plugins` YAML sequence.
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

// writeYAML encodes doc with 2-space indentation and writes it to file.
// Because yaml.v3 omits a leading "---\n" document start marker on encode,
// writeYAML checks the existing file and re-prepends "---\n" when it was
// originally present so diffs stay clean.
//
// Parameters:
//   - file: destination path to overwrite.
//   - doc: root [yaml.Node] document to serialize.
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

// Select filters c.Plugins to the packages whose [Package.Label] matches names,
// preserving the order given in names.
//
// Parameters:
//   - names: package labels to select. When empty, all entries in c.Plugins
//     are returned unchanged.
//
// Returns the selected slice, or an error on the first name that does not
// exist in c.Plugins.
func (c *Config) Select(names []string) ([]Package, error) {
	if len(names) == 0 {
		return c.Plugins, nil
	}
	byName := make(map[string]Package, len(c.Plugins))
	for _, p := range c.Plugins {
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

// SelectWithDeps returns the packages matching names (or all packages in
// c.Plugins when names is empty) together with all transitive dependencies,
// ordered topologically so every dependency appears before any package that
// requires it.
//
// Parameters:
//   - names: package labels to select; empty selects all entries in c.Plugins.
//
// Returns the dependency-ordered slice, or an error if any requested package
// or dependency is unknown or if a dependency cycle exists.
func (c *Config) SelectWithDeps(names []string) ([]Package, error) {
	selected, err := c.Select(names)
	if err != nil {
		return nil, err
	}
	byName := make(map[string]Package, len(c.Plugins))
	for _, p := range c.Plugins {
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

// topoSort orders pkgs so any dependency also present in pkgs precedes every
// package that depends on it, preserving input order among independent
// packages. It returns an error if a dependency cycle is detected.
//
// Parameters:
//   - pkgs: slice of packages to order.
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

// HasAnyTag reports whether p declares at least one tag matching any non-empty
// entry in tags (case-insensitive, surrounding whitespace ignored).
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

// FilterByTags returns the subset of pkgs that declare at least one tag in
// tags (case-insensitive), preserving input order. When tags is empty, pkgs is
// returned unchanged.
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
// non-empty entry in providers (case-insensitive), preserving input order.
// When providers is empty, pkgs is returned unchanged.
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

// MatchesQuery reports whether query (case-insensitive substring) appears in
// any field of p (name, executable, provider, url, version, package, tap,
// target, interpreter, docs, description, tags, dependencies, or commands).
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

// SearchPackages filters pkgs by tags (matching any given tag when non-empty)
// and queries (matching any given query substring across package fields when
// non-empty), preserving input order.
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
