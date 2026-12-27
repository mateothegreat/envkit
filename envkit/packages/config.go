// Package packages loads, validates, edits, and manages tool installations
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
package packages

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/mateothegreat/envkit/envkit/util"
	"gopkg.in/yaml.v3"
)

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
//
// builtinProviders lists the built-in provider names accepted when
// [Config.Validate] is called without an explicit provider registry.
var builtinProviders = map[string]bool{
	"asdf":     true,
	"brew":     true,
	"go":       true,
	"npm":      true,
	"pnpm":     true,
	"curl":     true,
	"github":   true,
	"git":      true,
	"helm":     true,
	"macports": true,
	"pip":      true,
	"uvx":      true,
}

func (c *Config) Validate(providers ...map[string]Provider) error {
	var provMap map[string]Provider
	hasProviderMap := len(providers) > 0
	if hasProviderMap {
		provMap = providers[0]
	}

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
		if hasProviderMap {
			prov, ok := provMap[p.Provider]
			if !ok {
				errs = append(errs, fmt.Errorf("packages[%d] %q: unknown provider %q", i, label, p.Provider))
				continue
			}
			if checker, ok := prov.(URLChecker); ok {
				if err := checker.CheckURL(p); err != nil {
					errs = append(errs, fmt.Errorf("packages[%d] %q: %w", i, label, err))
				}
			}
		} else if !builtinProviders[p.Provider] {
			errs = append(errs, fmt.Errorf("packages[%d] %q: unknown provider %q", i, label, p.Provider))
			continue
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

	return errors.Join(errs...)
}
