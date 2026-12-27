// Package dotfiles profile deletion: permanently removes the target directories
// of a profile's rules after they were uninstalled, and removes the profile from
// dotfiles.yaml.
package dotfiles

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// DirResult describes what DeleteProfileDirs did for one target directory.
type DirResult struct {
	Dir    string
	Status RuleStatus
	Reason string
}

// DeleteProfileDirs permanently deletes the target directory of every rule that
// UninstallRules just removed. The target directory is the parent of the rule's
// target path (for a directory target, the directory the rule installed into).
//
// Only rules with status RuleRemoved or RuleDryRun are considered. Rules that
// were skipped (for example a link target that is a real file the user owns)
// never have their directory deleted. A rule that restored a backup keeps its
// directory, because that directory now holds the restored file.
//
// Directories that are unsafe to delete are reported as skipped instead:
// the home directory, the root, any ancestor of home, and any directory that
// contains one of the protected paths (for example the dotfiles repository, a
// rule source, or the dotfiles.yaml file). Symlinked directories are never
// followed or deleted.
//
// protected lists paths that must survive; home is always protected. Errors
// from individual directories are collected and returned together.
func (m *Manager) DeleteProfileDirs(results []RuleResult, protected ...string) ([]DirResult, error) {
	home, _ := os.UserHomeDir()
	guards := append([]string{home}, protected...)

	var out []DirResult
	var errs []error
	seen := make(map[string]bool)
	for _, r := range results {
		if r.Status != RuleRemoved && r.Status != RuleDryRun {
			continue
		}
		dir := filepath.Dir(r.Target)
		if seen[dir] {
			continue
		}
		seen[dir] = true

		if r.Reason == ReasonRestoredBackup {
			out = append(out, DirResult{Dir: dir, Status: RuleSkipped, Reason: "backup restored; directory kept"})
			continue
		}
		if reason := refuseDelete(dir, guards); reason != "" {
			out = append(out, DirResult{Dir: dir, Status: RuleSkipped, Reason: reason})
			continue
		}
		if IsSymlink(dir) {
			out = append(out, DirResult{Dir: dir, Status: RuleSkipped, Reason: "is a symlink; not deleted"})
			continue
		}
		if !IsDirectory(dir) {
			out = append(out, DirResult{Dir: dir, Status: RuleSkipped, Reason: "directory not found"})
			continue
		}
		if m.DryRun {
			out = append(out, DirResult{Dir: dir, Status: RuleDryRun})
			continue
		}
		if err := os.RemoveAll(dir); err != nil {
			errs = append(errs, fmt.Errorf("delete %s: %w", dir, err))
			out = append(out, DirResult{Dir: dir, Status: RuleSkipped, Reason: err.Error()})
			continue
		}
		out = append(out, DirResult{Dir: dir, Status: RuleRemoved})
	}
	return out, errors.Join(errs...)
}

// refuseDelete returns a non-empty reason when dir must not be deleted: it is
// the root, or it is equal to or an ancestor of one of guards.
func refuseDelete(dir string, guards []string) string {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return fmt.Sprintf("cannot resolve path: %v", err)
	}
	if abs == string(filepath.Separator) {
		return "refusing to delete the filesystem root"
	}
	for _, g := range guards {
		if g == "" {
			continue
		}
		gAbs, err := filepath.Abs(g)
		if err != nil {
			continue
		}
		if isWithin(gAbs, abs) {
			return fmt.Sprintf("contains protected path %s; not deleted", gAbs)
		}
	}
	return ""
}

// isWithin reports whether child equals parent or lies beneath it.
func isWithin(child, parent string) bool {
	rel, err := filepath.Rel(parent, child)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

// RemoveProfile deletes profile from the entry named dotfileName in the
// dotfiles.yaml at file. The YAML AST is edited in place so comments and
// formatting survive. When the dotfile has no profiles left, the profiles key
// is removed as well. It returns false, and writes nothing, when the entry or
// the profile is not found.
func RemoveProfile(file, dotfileName, profile string) (bool, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return false, fmt.Errorf("read %s: %w", file, err)
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return false, fmt.Errorf("parse %s: %w", file, err)
	}

	root := &doc
	if root.Kind == yaml.DocumentNode && len(root.Content) > 0 {
		root = root.Content[0]
	}
	seq := mappingValue(root, "dotfiles")
	if seq == nil || seq.Kind != yaml.SequenceNode {
		return false, nil
	}

	for _, entry := range seq.Content {
		if scalarValue(mappingValue(entry, "name")) != dotfileName {
			continue
		}
		profiles := mappingValue(entry, "profiles")
		if profiles == nil || profiles.Kind != yaml.MappingNode {
			return false, nil
		}
		found := false
		for i := 0; i+1 < len(profiles.Content); i += 2 {
			if profiles.Content[i].Value == profile {
				profiles.Content = append(profiles.Content[:i], profiles.Content[i+2:]...)
				found = true
				break
			}
		}
		if !found {
			return false, nil
		}
		if len(profiles.Content) == 0 {
			removeKey(entry, "profiles")
		}
		return true, writeYAMLDoc(file, &doc)
	}
	return false, nil
}

// removeKey deletes the key/value pair for key from a mapping node.
func removeKey(m *yaml.Node, key string) {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			m.Content = append(m.Content[:i], m.Content[i+2:]...)
			return
		}
	}
}

// writeYAMLDoc encodes doc with two-space indentation and writes it to file,
// keeping the file's permissions and its leading "---" marker when present.
func writeYAMLDoc(file string, doc *yaml.Node) error {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(doc); err != nil {
		return fmt.Errorf("encode %s: %w", file, err)
	}
	if err := enc.Close(); err != nil {
		return fmt.Errorf("encode %s: %w", file, err)
	}
	out := buf.Bytes()
	perm := os.FileMode(0o644)
	if info, err := os.Stat(file); err == nil {
		perm = info.Mode().Perm()
		if orig, err := os.ReadFile(file); err == nil && bytes.HasPrefix(orig, []byte("---\n")) {
			out = append([]byte("---\n"), out...)
		}
	}
	if err := os.WriteFile(file, out, perm); err != nil {
		return fmt.Errorf("write %s: %w", file, err)
	}
	return nil
}
