// Package packages loads, validates, edits, and manages tool installations
// declared in a packages.yaml manifest.
package packages

import (
	"fmt"
	"strings"
)

// Select returns the packages matching names (or all c.Packages when
// names is empty), in the order they appear in names.
//
// Purpose: resolve package labels (from CLI or programmatic callers) to
// [Package] entries before passing to [Manager] methods.
//
// Value: uniform name resolution across CLI and library callers.
//
// Arguments:
//   - names: package labels to select; empty or nil selects all c.Packages.
//
// Returns the packages in the order requested, or an error if any name does
// not exist. Safe for concurrent calls on an immutable [Config].
//
// Examples:
//
//	pkgs, err := cfg.Select([]string{"jq", "ripgrep"})
//	pkgs, err := cfg.Select(nil) // all packages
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
