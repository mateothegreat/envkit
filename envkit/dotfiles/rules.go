// Package dotfiles profile rule installation and shell command execution.
package dotfiles

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"text/template"
)

// RuleStatus describes what InstallRules did for one rule.
type RuleStatus string

const (
	RuleInstalled RuleStatus = "installed"
	RuleSkipped   RuleStatus = "skipped"
	RuleDryRun    RuleStatus = "dry-run"
	RuleRemoved   RuleStatus = "removed"
)

// ReasonRestoredBackup is the RuleResult.Reason set when uninstall put a
// "<target>.bak" back in place of the removed target.
const ReasonRestoredBackup = "restored backup"

// RuleResult is the outcome of installing one profile rule.
type RuleResult struct {
	Source string
	Target string
	Status RuleStatus
	Reason string
}

// InstallRules installs every rule of dotfile's profile. Each rule's source is
// resolved relative to the dotfile's repository (SourceOrTarget) unless it is
// absolute or starts with "~". The source is copied to the target, or symlinked
// when the rule has Link set, and then the rule's commands run.
//
// A target that already exists is skipped unless the rule sets Backup, in which
// case the existing target is renamed to "<target>.bak" first.
//
// If a rule has Template set to true, the source file is processed as a Go
// template using vars from the rule and global manager vars (rule vars override).
//
// Errors from individual rules are collected and returned together; the
// remaining rules still run.
func (m *Manager) InstallRules(ctx context.Context, dotfile *Dotfile, profile string) ([]RuleResult, error) {
	p, ok := dotfile.Profiles[profile]
	if !ok || p == nil {
		return nil, fmt.Errorf("dotfile %q has no profile %q", dotfile.Name, profile)
	}

	if _, err := EnsureSource(ctx, dotfile, m.DryRun); err != nil {
		return nil, fmt.Errorf("fetch %s: %w", dotfile.Name, err)
	}

	repo := ExpandPath(dotfile.SourceOrTarget())
	var results []RuleResult
	var errs []error
	for _, rule := range p.Rules {
		res, err := m.installRule(ctx, repo, rule, false)
		results = append(results, res)
		if err != nil {
			errs = append(errs, fmt.Errorf("rule %q: %w", rule.Source, err))
		}
	}
	return results, errors.Join(errs...)
}

// SyncRule re-applies one rule after its source changed, so the target matches
// the source again. It is what watch mode runs for a changed source.
//
// Unlike InstallRules, an existing target does not cause a skip:
//   - A copy rule overwrites the target with the current source (rendered
//     when the rule is a template) and applies the rule's mode.
//   - A link rule whose target already points at the source writes nothing,
//     because the symlink already shows the new content.
//
// In both cases the rule's commands run afterwards. A missing target is
// installed as InstallRules would. No backup is taken, so the backup from the
// first install is not replaced by every later change.
//
// Targets that SyncRule could not have created are left alone and reported as
// skipped: a symlink at a copy rule's target, and anything other than the
// expected symlink at a link rule's target.
func (m *Manager) SyncRule(ctx context.Context, dotfile *Dotfile, rule *Rule) (RuleResult, error) {
	return m.installRule(ctx, ExpandPath(dotfile.SourceOrTarget()), rule, true)
}

// RuleSourcePath returns the path a rule's source refers to: relative sources
// are resolved against the dotfile's repository, while absolute and "~" sources
// are used as-is (after expansion).
func RuleSourcePath(dotfile *Dotfile, rule *Rule) string {
	return resolveRuleSource(ExpandPath(dotfile.SourceOrTarget()), rule)
}

// resolveRuleSource resolves rule.Source against an already expanded repo path.
func resolveRuleSource(repo string, rule *Rule) string {
	// Only "~" and absolute sources escape the repo; ExpandPath would make a
	// relative path absolute against the working directory, so check first.
	src := ExpandPath(rule.Source)
	if !filepath.IsAbs(rule.Source) && !strings.HasPrefix(rule.Source, "~") {
		src = filepath.Join(repo, rule.Source)
	}
	return src
}

// installRule installs one rule. With sync set it re-applies the rule over an
// existing target instead of skipping it; see SyncRule.
func (m *Manager) installRule(ctx context.Context, repo string, rule *Rule, sync bool) (RuleResult, error) {
	src := resolveRuleSource(repo, rule)
	dst := ExpandPath(rule.Target)
	// A target that is an existing directory receives the source inside it,
	// like `cp src dir/`.
	if IsDirectory(dst) {
		inner := filepath.Join(dst, filepath.Base(src))
		// On sync, a directory source that was first copied to dst itself
		// (dst did not exist then) must go to dst again, not be nested in it.
		if !sync || !IsDirectory(src) || PathExists(inner) {
			dst = inner
		}
	}
	res := RuleResult{Source: src, Target: dst}

	if !PathExists(src) {
		res.Status = RuleSkipped
		res.Reason = "source not found"
		return res, fmt.Errorf("source not found: %s", src)
	}

	if sync && PathExists(dst) {
		return m.syncExisting(ctx, rule, src, dst, res)
	}

	if PathExists(dst) && !rule.Backup {
		res.Status = RuleSkipped
		res.Reason = "target already exists"
		// The content is left as it is, but a copy target still gets the
		// declared mode. Symlinks are never chmodded: that would change the
		// permissions of the repository file they point to.
		if !rule.IsLink() && rule.Mode != 0 && !IsSymlink(dst) {
			if m.DryRun {
				res.Reason = "target already exists; mode would be set"
				return res, nil
			}
			if err := os.Chmod(dst, rule.Mode.Perm()); err != nil {
				return res, fmt.Errorf("chmod: %w", err)
			}
			res.Reason = "target already exists; mode set"
		}
		return res, nil
	}

	if m.DryRun {
		res.Status = RuleDryRun
		return res, nil
	}

	if err := EnsureDir(filepath.Dir(dst)); err != nil {
		return res, err
	}
	if rule.Backup && PathExists(dst) {
		if _, err := BackupFile(dst); err != nil {
			return res, err
		}
	}

	if rule.IsLink() {
		if err := os.Symlink(src, dst); err != nil {
			return res, fmt.Errorf("symlink: %w", err)
		}
	} else if err := m.writeCopy(rule, src, dst); err != nil {
		return res, err
	}

	res.Status = RuleInstalled
	if err := m.runCommands(ctx, rule.Commands); err != nil {
		res.Reason = "installed, command failed"
		return res, err
	}
	return res, nil
}

// writeCopy writes a copy rule's source to dst, rendering it first when the
// rule is a template, and applies the rule's mode. An existing dst is
// overwritten.
func (m *Manager) writeCopy(rule *Rule, src, dst string) error {
	if rule.Template {
		content, err := m.processTemplate(src, m.mergeVars(rule.Vars))
		if err != nil {
			return fmt.Errorf("process template: %w", err)
		}
		if err := os.WriteFile(dst, []byte(content), 0644); err != nil {
			return fmt.Errorf("write template: %w", err)
		}
	} else if err := CopyPath(src, dst); err != nil {
		return fmt.Errorf("copy: %w", err)
	}
	if rule.Mode != 0 {
		if err := os.Chmod(dst, rule.Mode.Perm()); err != nil {
			return fmt.Errorf("chmod: %w", err)
		}
	}
	return nil
}

// syncExisting brings an existing target up to date with a changed source.
// See SyncRule for the behavior.
func (m *Manager) syncExisting(ctx context.Context, rule *Rule, src, dst string, res RuleResult) (RuleResult, error) {
	switch {
	case rule.IsLink() && !(IsSymlink(dst) && PathsMatch(dst, src)):
		res.Status = RuleSkipped
		res.Reason = "target exists and is not a link to the source, left alone"
		return res, nil
	case !rule.IsLink() && IsSymlink(dst):
		// Writing through the symlink would change whatever it points to.
		res.Status = RuleSkipped
		res.Reason = "target is a symlink, left alone"
		return res, nil
	}

	if m.DryRun {
		res.Status = RuleDryRun
		return res, nil
	}

	if !rule.IsLink() {
		if err := m.writeCopy(rule, src, dst); err != nil {
			return res, err
		}
	}

	res.Status = RuleInstalled
	if err := m.runCommands(ctx, rule.Commands); err != nil {
		res.Reason = "installed, command failed"
		return res, err
	}
	return res, nil
}

// mergeVars combines global and rule-level template variables,
// with rule vars taking precedence.
func (m *Manager) mergeVars(ruleVars map[string]any) map[string]any {
	merged := make(map[string]any)

	// Copy global vars
	for k, v := range m.GlobalVars {
		merged[k] = v
	}

	// Override with rule-specific vars
	for k, v := range ruleVars {
		merged[k] = v
	}

	return merged
}

// processTemplate renders a source file as a Go template using provided vars,
// returning the rendered content.
func (m *Manager) processTemplate(srcPath string, vars map[string]any) (string, error) {
	// Read template file
	content, err := os.ReadFile(srcPath)
	if err != nil {
		return "", fmt.Errorf("read template: %w", err)
	}

	// Parse and execute template
	tmpl, err := template.New(filepath.Base(srcPath)).Parse(string(content))
	if err != nil {
		return "", fmt.Errorf("parse template: %w", err)
	}

	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, vars); err != nil {
		return "", fmt.Errorf("execute template: %w", err)
	}

	return buf.String(), nil
}

// UninstallRules removes the targets that InstallRules created for dotfile's
// profile. A link rule is removed only when its target is a symlink to the
// rule's source, so a real file the user placed there is never deleted. A copy
// rule's target is removed. When the rule sets Backup and a "<target>.bak"
// exists, it is restored in place of the removed target.
//
// Post-install commands are not reversed. Errors are collected and returned
// together; the remaining rules still run.
func (m *Manager) UninstallRules(_ context.Context, dotfile *Dotfile, profile string) ([]RuleResult, error) {
	p, ok := dotfile.Profiles[profile]
	if !ok || p == nil {
		return nil, fmt.Errorf("dotfile %q has no profile %q", dotfile.Name, profile)
	}

	repo := ExpandPath(dotfile.SourceOrTarget())
	var results []RuleResult
	var errs []error
	for _, rule := range p.Rules {
		res, err := m.uninstallRule(repo, rule)
		results = append(results, res)
		if err != nil {
			errs = append(errs, fmt.Errorf("rule %q: %w", rule.Source, err))
		}
	}
	return results, errors.Join(errs...)
}

func (m *Manager) uninstallRule(repo string, rule *Rule) (RuleResult, error) {
	src := resolveRuleSource(repo, rule)
	dst := ExpandPath(rule.Target)
	// Mirror installRule: a directory target received the source inside it.
	if IsDirectory(dst) {
		if inner := filepath.Join(dst, filepath.Base(src)); PathExists(inner) {
			dst = inner
		}
	}
	res := RuleResult{Source: src, Target: dst}

	if !PathExists(dst) && !IsSymlink(dst) {
		res.Status = RuleSkipped
		res.Reason = "target not found"
		return res, nil
	}

	if rule.IsLink() {
		if !IsSymlink(dst) {
			res.Status = RuleSkipped
			res.Reason = "target is not a symlink, left alone"
			return res, nil
		}
		if !PathsMatch(dst, src) {
			res.Status = RuleSkipped
			res.Reason = "symlink points elsewhere, left alone"
			return res, nil
		}
	}

	if m.DryRun {
		res.Status = RuleDryRun
		return res, nil
	}

	if err := RemovePath(dst); err != nil {
		return res, err
	}
	if rule.Backup && PathExists(dst+".bak") {
		if err := RestoreBackup(dst); err != nil {
			return res, err
		}
		res.Reason = ReasonRestoredBackup
	} else {
		pruneEmptyParents(dst)
	}
	res.Status = RuleRemoved
	return res, nil
}

// pruneEmptyParents removes the directories that install created for path
// (via EnsureDir) once they are empty. It walks upward from path's parent,
// stopping at the first directory that is not empty, at the home directory,
// or at the filesystem root. os.Remove only deletes empty directories, so
// nothing that still holds files is touched.
func pruneEmptyParents(path string) {
	home, _ := os.UserHomeDir()
	for dir := filepath.Dir(path); dir != home && dir != "/" && dir != "."; dir = filepath.Dir(dir) {
		if err := os.Remove(dir); err != nil {
			return
		}
	}
}

// runCommands executes each command with `sh -c`, streaming its output to the
// process stdout and stderr. In dry-run mode the commands are only printed.
func (m *Manager) runCommands(ctx context.Context, commands []string) error {
	for _, c := range commands {
		if m.DryRun {
			fmt.Printf("[dry-run] run: %s\n", c)
			continue
		}
		if m.Verbose {
			fmt.Printf("  Running: %s\n", c)
		}
		cmd := exec.CommandContext(ctx, "sh", "-c", c)
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("command %q: %w", c, err)
		}
	}
	return nil
}
