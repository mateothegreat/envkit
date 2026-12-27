// Package dotfiles profile reporting: builds a read-only summary of the profiles
// declared in dotfiles.yaml, including per-rule on-disk state and aggregate stats.
package dotfiles

import (
	"fmt"
	"os"
	"sort"

	"gopkg.in/yaml.v3"
)

// RuleState describes whether a profile rule's source and target exist on disk.
type RuleState string

const (
	// RuleStateInstalled means the rule's source exists and its target exists.
	RuleStateInstalled RuleState = "installed"

	// RuleStatePending means the rule's source exists but its target does not.
	RuleStatePending RuleState = "pending"

	// RuleStateMissing means the rule's source does not exist (for example a
	// git repository that has not been cloned yet).
	RuleStateMissing RuleState = "missing"
)

// knownRuleKeys lists the YAML keys decoded into [Rule]. Any other key is
// silently ignored by the YAML decoder, so the report flags it.
var knownRuleKeys = map[string]bool{
	"source":   true,
	"target":   true,
	"link":     true,
	"type":     true,
	"mode":     true,
	"commands": true,
	"backup":   true,
}

// knownProfileKeys lists the YAML keys decoded into [Profile].
var knownProfileKeys = map[string]bool{
	"rules": true,
}

// ProfileRule is one rule of a profile together with its resolved paths and state.
type ProfileRule struct {
	// Rule is the rule as declared in dotfiles.yaml.
	Rule *Rule

	// Source is the resolved absolute (or ~-expanded) source path.
	Source string

	// Target is the expanded destination path.
	Target string

	// State is the on-disk state of the rule.
	State RuleState
}

// ProfileEntry groups the rules that one dotfile defines for one profile name.
type ProfileEntry struct {
	// Dotfile is the dotfile that declares the profile.
	Dotfile *Dotfile

	// Name is the profile name (for example "dev").
	Name string

	// Rules are the profile's rules in declaration order.
	Rules []ProfileRule

	// Commands is the total number of commands across the profile's rules.
	Commands int
}

// ProfileStats aggregates counts across every entry in a [ProfileReport].
type ProfileStats struct {
	// Dotfiles is the number of dotfiles in scope.
	Dotfiles int

	// DotfilesWithProfiles is the number of dotfiles in scope that declare at least one profile.
	DotfilesWithProfiles int

	// Profiles is the number of distinct profile names in scope.
	Profiles int

	// ProfileInstances is the number of (dotfile, profile) pairs in scope.
	ProfileInstances int

	// EmptyProfiles is the number of (dotfile, profile) pairs with no rules.
	EmptyProfiles int

	// Rules is the total number of rules in scope.
	Rules int

	// Link is the number of rules that symlink their source.
	Link int

	// Copy is the number of rules that copy their source.
	Copy int

	// Backup is the number of rules that back up an existing target.
	Backup int

	// Commands is the total number of rule commands in scope.
	Commands int

	// Installed, Pending, and Missing count rules per [RuleState].
	Installed int
	Pending   int
	Missing   int
}

// ProfileReport is the result of [BuildProfileReport].
type ProfileReport struct {
	// Entries holds one entry per (dotfile, profile) pair in config order, with
	// profile names sorted within each dotfile.
	Entries []ProfileEntry

	// Names is the sorted list of distinct profile names in scope.
	Names []string

	// Stats holds aggregate counts for the entries.
	Stats ProfileStats

	// Warnings holds non-fatal problems found in the configuration.
	Warnings []string
}

// ProfileFilter restricts a report to the named dotfiles and profiles. An empty
// slice means no restriction on that axis.
type ProfileFilter struct {
	Dotfiles []string
	Profiles []string
}

// UnknownKey is a YAML key inside a profile or rule that is not recognized.
type UnknownKey struct {
	// Dotfile is the owning dotfile name.
	Dotfile string

	// Profile is the owning profile name.
	Profile string

	// Rule is the zero-based rule index, or -1 when the key is on the profile itself.
	Rule int

	// Key is the unrecognized key.
	Key string

	// Line is the 1-based line number of the key in the file.
	Line int
}

// BuildProfileReport summarizes the profiles in cfg, restricted by filter.
//
// Each rule's source and target are resolved and checked on disk to produce its
// [RuleState]. Config-level problems (failed validation, empty profiles, and,
// when configPath is non-empty, unrecognized rule keys) are reported as
// warnings rather than errors so the report still renders.
func BuildProfileReport(cfg *Config, configPath string, filter ProfileFilter) (*ProfileReport, error) {
	report := &ProfileReport{}
	wantDotfile := toSet(filter.Dotfiles)
	wantProfile := toSet(filter.Profiles)
	names := make(map[string]bool)

	if err := cfg.Validate(); err != nil {
		report.Warnings = append(report.Warnings, fmt.Sprintf("validation: %v", err))
	}

	for _, d := range cfg.Dotfiles {
		if len(wantDotfile) > 0 && !wantDotfile[d.Name] {
			continue
		}
		report.Stats.Dotfiles++
		if len(d.Profiles) > 0 {
			report.Stats.DotfilesWithProfiles++
		}

		for _, profileName := range sortedKeys(d.Profiles) {
			if len(wantProfile) > 0 && !wantProfile[profileName] {
				continue
			}
			entry := buildEntry(d, profileName, d.Profiles[profileName])
			report.Entries = append(report.Entries, entry)
			names[profileName] = true
			addEntryStats(&report.Stats, entry)

			if len(entry.Rules) == 0 {
				report.Warnings = append(report.Warnings,
					fmt.Sprintf("%s[%s]: profile has no rules", d.Name, profileName))
			}
			for i, r := range entry.Rules {
				if r.Rule.IsLink() && r.Rule.Mode != 0 {
					report.Warnings = append(report.Warnings,
						fmt.Sprintf("%s[%s] rule[%d]: mode %s is ignored for link rules", d.Name, profileName, i, r.Rule.Mode))
				}
			}
		}
	}

	report.Names = sortedKeys(names)
	report.Stats.Profiles = len(report.Names)

	if configPath != "" {
		unknown, err := findUnknownKeys(configPath)
		if err != nil {
			return nil, err
		}
		for _, u := range unknown {
			if !inScope(u, wantDotfile, wantProfile) {
				continue
			}
			report.Warnings = append(report.Warnings, formatUnknownKey(u))
		}
	}

	return report, nil
}

// buildEntry resolves every rule of one profile.
func buildEntry(d *Dotfile, name string, p *Profile) ProfileEntry {
	entry := ProfileEntry{Dotfile: d, Name: name}
	if p == nil {
		return entry
	}

	repo := ExpandPath(d.SourceOrTarget())
	for _, rule := range p.Rules {
		if rule == nil {
			continue
		}
		src := resolveRuleSource(repo, rule)
		dst := ExpandPath(rule.Target)

		state := RuleStatePending
		switch {
		case !PathExists(src):
			state = RuleStateMissing
		case PathExists(dst):
			state = RuleStateInstalled
		}

		entry.Rules = append(entry.Rules, ProfileRule{
			Rule:   rule,
			Source: src,
			Target: dst,
			State:  state,
		})
		entry.Commands += len(rule.Commands)
	}
	return entry
}

// addEntryStats folds one entry's rules into stats.
func addEntryStats(s *ProfileStats, e ProfileEntry) {
	s.ProfileInstances++
	if len(e.Rules) == 0 {
		s.EmptyProfiles++
	}
	s.Commands += e.Commands
	for _, r := range e.Rules {
		s.Rules++
		if r.Rule.IsLink() {
			s.Link++
		} else {
			s.Copy++
		}
		if r.Rule.Backup {
			s.Backup++
		}
		switch r.State {
		case RuleStateInstalled:
			s.Installed++
		case RuleStatePending:
			s.Pending++
		case RuleStateMissing:
			s.Missing++
		}
	}
}

// findUnknownKeys parses the raw YAML at path and reports keys under
// dotfiles[].profiles[].rules[] (and profile-level keys) that the config struct
// does not decode.
func findUnknownKeys(path string) ([]UnknownKey, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}

	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}

	root := &doc
	if root.Kind == yaml.DocumentNode && len(root.Content) > 0 {
		root = root.Content[0]
	}

	var unknown []UnknownKey
	dotfiles := mappingValue(root, "dotfiles")
	if dotfiles == nil || dotfiles.Kind != yaml.SequenceNode {
		return nil, nil
	}

	for _, dn := range dotfiles.Content {
		name := scalarValue(mappingValue(dn, "name"))
		profiles := mappingValue(dn, "profiles")
		if profiles == nil || profiles.Kind != yaml.MappingNode {
			continue
		}

		for i := 0; i+1 < len(profiles.Content); i += 2 {
			profileName := profiles.Content[i].Value
			pn := profiles.Content[i+1]
			if pn.Kind != yaml.MappingNode {
				continue
			}

			for j := 0; j+1 < len(pn.Content); j += 2 {
				if key := pn.Content[j]; !knownProfileKeys[key.Value] {
					unknown = append(unknown, UnknownKey{
						Dotfile: name, Profile: profileName, Rule: -1,
						Key: key.Value, Line: key.Line,
					})
				}
			}

			rules := mappingValue(pn, "rules")
			if rules == nil || rules.Kind != yaml.SequenceNode {
				continue
			}
			for ri, rn := range rules.Content {
				if rn.Kind != yaml.MappingNode {
					continue
				}
				for j := 0; j+1 < len(rn.Content); j += 2 {
					if key := rn.Content[j]; !knownRuleKeys[key.Value] {
						unknown = append(unknown, UnknownKey{
							Dotfile: name, Profile: profileName, Rule: ri,
							Key: key.Value, Line: key.Line,
						})
					}
				}
			}
		}
	}
	return unknown, nil
}

// formatUnknownKey renders an UnknownKey as a human-readable warning.
func formatUnknownKey(u UnknownKey) string {
	if u.Rule < 0 {
		return fmt.Sprintf("%s[%s] line %d: unknown key %q is ignored", u.Dotfile, u.Profile, u.Line, u.Key)
	}
	return fmt.Sprintf("%s[%s] rule[%d] line %d: unknown key %q is ignored", u.Dotfile, u.Profile, u.Rule, u.Line, u.Key)
}

// inScope reports whether u belongs to a dotfile and profile selected by the filter.
func inScope(u UnknownKey, wantDotfile, wantProfile map[string]bool) bool {
	if len(wantDotfile) > 0 && !wantDotfile[u.Dotfile] {
		return false
	}
	if len(wantProfile) > 0 && !wantProfile[u.Profile] {
		return false
	}
	return true
}

// mappingValue returns the value node for key in a mapping node, or nil.
func mappingValue(n *yaml.Node, key string) *yaml.Node {
	if n == nil || n.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return n.Content[i+1]
		}
	}
	return nil
}

// scalarValue returns the text of a scalar node, or "" for other nodes.
func scalarValue(n *yaml.Node) string {
	if n == nil || n.Kind != yaml.ScalarNode {
		return ""
	}
	return n.Value
}

// toSet converts a slice into a membership set.
func toSet(values []string) map[string]bool {
	set := make(map[string]bool, len(values))
	for _, v := range values {
		set[v] = true
	}
	return set
}

// sortedKeys returns the keys of m in sorted order.
func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
