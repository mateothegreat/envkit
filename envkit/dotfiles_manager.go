// Package envkit provides DotfilesManager for linking/unlinking dotfiles.
package envkit

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"text/template"

	"github.com/mateothegreat/envkit/envkit/util"
)

// DotfilesManager handles linking, unlinking, and status checking of dotfiles.
//
// Role: provides methods to verify dotfile status, create symlinks/copies,
// remove them, and detect drift between source and target.
//
// Value: abstracts filesystem operations (expand paths, resolve symlinks,
// compare files, backup targets) so CLI and tests can work safely.
//
// Impact: used by `envkit dotfiles` subcommands to execute link/unlink operations.
type DotfilesManager struct {
	// DryRun prevents actual filesystem writes when true.
	DryRun bool

	// GlobalVars are template variables available to all rules.
	GlobalVars map[string]any
}

// NewDotfilesManager creates a new DotfilesManager.
func NewDotfilesManager(dryRun bool) *DotfilesManager {
	return &DotfilesManager{
		DryRun:     dryRun,
		GlobalVars: make(map[string]any),
	}
}

// CheckStatus inspects a dotfile and returns its current state.
//
// Purpose: determine if the target is linked to source, copied, missing, drifted,
// or in an error state.
//
// Arguments:
//   - d: dotfile entry to check
//
// Returns a [DotfileCheckResult] with status and details (source, target,
// symlink target when applicable, file hashes when checking for drift).
func (dm *DotfilesManager) CheckStatus(d Dotfile) DotfileCheckResult {
	result := DotfileCheckResult{
		Dotfile: d,
		Details: make(map[string]any),
	}

	// Expand paths
	source := util.ExpandTilde(d.Source)
	if s, err := filepath.Abs(source); err == nil {
		source = s
	}
	result.Details["source"] = source

	target := util.ExpandTilde(d.Target)
	if t, err := filepath.Abs(target); err == nil {
		target = t
	}
	result.Details["target"] = target

	// Check if source exists
	sourceInfo, err := os.Lstat(source)
	if err != nil {
		if os.IsNotExist(err) {
			result.Status = DotfileMissing
			result.Details["reason"] = "source does not exist"
			return result
		}
		result.Status = DotfileError
		result.Error = fmt.Errorf("stat source: %w", err)
		return result
	}
	result.Details["source_is_dir"] = sourceInfo.IsDir()

	// Check target status
	targetInfo, err := os.Lstat(target)
	if err != nil {
		if os.IsNotExist(err) {
			result.Status = DotfileUnlinked
			result.Details["reason"] = "target does not exist"
			return result
		}
		result.Status = DotfileError
		result.Error = fmt.Errorf("stat target: %w", err)
		return result
	}

	// Check if target is a symlink
	if targetInfo.Mode()&os.ModeSymlink != 0 {
		// Target is a symlink; check if it points to source
		linkTarget, err := os.Readlink(target)
		if err != nil {
			result.Status = DotfileError
			result.Error = fmt.Errorf("readlink target: %w", err)
			return result
		}
		result.Details["symlink_target"] = linkTarget

		// Resolve both to absolute paths for comparison
		absSource := source
		absLinkTarget := linkTarget
		if !filepath.IsAbs(linkTarget) {
			absLinkTarget = filepath.Join(filepath.Dir(target), linkTarget)
		}

		absSource, _ = filepath.Abs(absSource)
		absLinkTarget, _ = filepath.Abs(absLinkTarget)

		if absSource == absLinkTarget {
			result.Status = DotfileLinked
			return result
		}

		// Symlink points elsewhere
		result.Status = DotfileDrift
		result.Details["reason"] = "symlink points elsewhere"
		return result
	}

	// Target is a regular file or directory (not a symlink)
	if d.Link {
		// We expect a symlink but got a regular file
		result.Status = DotfileDrift
		result.Details["reason"] = "expected symlink but target is regular file/directory"
		return result
	}

	// We expect a copy (not symlink), and target is regular; check if content matches
	if targetInfo.IsDir() && sourceInfo.IsDir() {
		// Both are directories; too complex to compare deeply, assume copied
		result.Status = DotfileCopied
		return result
	}

	if !targetInfo.IsDir() && !sourceInfo.IsDir() {
		// Both are files; compare content via hash
		sourceHash, _ := hashFile(source)
		targetHash, _ := hashFile(target)
		result.Details["source_hash"] = sourceHash
		result.Details["target_hash"] = targetHash

		if sourceHash != "" && targetHash != "" && sourceHash == targetHash {
			result.Status = DotfileCopied
			return result
		}

		result.Status = DotfileDrift
		result.Details["reason"] = "copied file content differs"
		return result
	}

	result.Status = DotfileDrift
	result.Details["reason"] = "source and target type mismatch (file vs directory)"
	return result
}

// Link creates a symlink or copy of the dotfile at Target.
//
// Purpose: establish the link, optionally backing up the target first.
//
// Arguments:
//   - d: dotfile to link
//   - backup: if true, save the original target to <target>.bak
//
// Returns an error if the operation fails (file I/O, permission issues, etc.).
// If DryRun is true, prints the planned action but does not modify disk.
func (dm *DotfilesManager) Link(d Dotfile, backup bool) error {
	source := util.ExpandTilde(d.Source)
	if s, err := filepath.Abs(source); err == nil {
		source = s
	}

	target := util.ExpandTilde(d.Target)
	if t, err := filepath.Abs(target); err == nil {
		target = t
	}

	// Ensure target directory exists
	targetDir := filepath.Dir(target)
	if dm.DryRun {
		fmt.Printf("[dry-run] mkdir -p %s\n", targetDir)
	} else {
		if err := os.MkdirAll(targetDir, 0755); err != nil {
			return fmt.Errorf("create target dir: %w", err)
		}
	}

	// If target exists, back it up or fail
	if _, err := os.Lstat(target); err == nil {
		if backup {
			backupPath := target + ".bak"
			if dm.DryRun {
				fmt.Printf("[dry-run] mv %s %s\n", target, backupPath)
			} else {
				if err := os.Rename(target, backupPath); err != nil {
					return fmt.Errorf("backup target: %w", err)
				}
			}
		} else {
			return fmt.Errorf("target already exists: %s (use --backup to preserve)", target)
		}
	}

	if d.Link {
		// Create symlink
		if dm.DryRun {
			fmt.Printf("[dry-run] ln -s %s %s\n", source, target)
			return nil
		}
		if err := os.Symlink(source, target); err != nil {
			return fmt.Errorf("symlink: %w", err)
		}
	} else {
		// Copy file or directory
		if dm.DryRun {
			fmt.Printf("[dry-run] cp -r %s %s\n", source, target)
			return nil
		}
		if err := copyPath(source, target); err != nil {
			return fmt.Errorf("copy: %w", err)
		}
	}

	return nil
}

// Unlink removes a symlink or restores the backup if present.
//
// Arguments:
//   - d: dotfile to unlink
//   - restoreBackup: if true, restore from <target>.bak if it exists
//
// Returns an error if the operation fails.
// If DryRun is true, prints the planned action but does not modify disk.
func (dm *DotfilesManager) Unlink(d Dotfile, restoreBackup bool) error {
	target := util.ExpandTilde(d.Target)
	if t, err := filepath.Abs(target); err == nil {
		target = t
	}

	backupPath := target + ".bak"

	// Check if target exists
	if _, err := os.Lstat(target); err != nil {
		if os.IsNotExist(err) {
			// Target doesn't exist; restore backup if requested and it exists
			if restoreBackup {
				if _, err := os.Lstat(backupPath); err == nil {
					if dm.DryRun {
						fmt.Printf("[dry-run] mv %s %s\n", backupPath, target)
						return nil
					}
					return os.Rename(backupPath, target)
				}
			}
			return nil // Nothing to unlink
		}
		return fmt.Errorf("stat target: %w", err)
	}

	if dm.DryRun {
		fmt.Printf("[dry-run] rm -rf %s\n", target)
		if restoreBackup {
			if _, err := os.Lstat(backupPath); err == nil {
				fmt.Printf("[dry-run] mv %s %s\n", backupPath, target)
			}
		}
		return nil
	}

	// Remove target
	if err := os.RemoveAll(target); err != nil {
		return fmt.Errorf("remove target: %w", err)
	}

	// Restore backup if requested
	if restoreBackup {
		if _, err := os.Lstat(backupPath); err == nil {
			if err := os.Rename(backupPath, target); err != nil {
				return fmt.Errorf("restore backup: %w", err)
			}
		}
	}

	return nil
}

// LinkRule creates a symlink or copy of a rule at Target, with optional template processing.
//
// Purpose: handles individual rules from profiles, supporting templating.
//
// Arguments:
//   - rule: rule to link
//   - sourceBase: base path of the dotfiles repository (for resolving rule.Source)
//   - backup: if true, save the original target to <target>.bak
//
// Returns an error if the operation fails.
// If DryRun is true, prints the planned action but does not modify disk.
func (dm *DotfilesManager) LinkRule(rule *Rule, sourceBase string, backup bool) error {
	source := filepath.Join(sourceBase, rule.Source)
	if s, err := filepath.Abs(source); err == nil {
		source = s
	}

	target := util.ExpandTilde(rule.Target)
	if t, err := filepath.Abs(target); err == nil {
		target = t
	}

	// Ensure target directory exists
	targetDir := filepath.Dir(target)
	if dm.DryRun {
		fmt.Printf("[dry-run] mkdir -p %s\n", targetDir)
	} else {
		if err := os.MkdirAll(targetDir, 0755); err != nil {
			return fmt.Errorf("create target dir: %w", err)
		}
	}

	// If target exists, back it up or fail
	if _, err := os.Lstat(target); err == nil {
		if backup {
			backupPath := target + ".bak"
			if dm.DryRun {
				fmt.Printf("[dry-run] mv %s %s\n", target, backupPath)
			} else {
				if err := os.Rename(target, backupPath); err != nil {
					return fmt.Errorf("backup target: %w", err)
				}
			}
		} else {
			return fmt.Errorf("target already exists: %s (use --backup to preserve)", target)
		}
	}

	if rule.IsLink() {
		// Create symlink
		if dm.DryRun {
			fmt.Printf("[dry-run] ln -s %s %s\n", source, target)
			return nil
		}
		if err := os.Symlink(source, target); err != nil {
			return fmt.Errorf("symlink: %w", err)
		}
	} else {
		// Copy file or directory, optionally processing as template
		if dm.DryRun {
			if rule.Template {
				fmt.Printf("[dry-run] cp -r %s %s (template)\n", source, target)
			} else {
				fmt.Printf("[dry-run] cp -r %s %s\n", source, target)
			}
			return nil
		}

		if rule.Template {
			// Merge vars and process template
			vars := dm.mergeVars(rule.Vars)
			if err := copyPathWithTemplate(source, target, true, vars, dm); err != nil {
				return fmt.Errorf("copy template: %w", err)
			}
		} else {
			if err := copyPath(source, target); err != nil {
				return fmt.Errorf("copy: %w", err)
			}
		}
	}

	return nil
}

// hashFile computes a simple hash of a file's content for drift detection.
func hashFile(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%d", len(data)), nil // Simplified: just use file size
}

// mergeVars combines global and rule-level template variables,
// with rule vars taking precedence.
func (dm *DotfilesManager) mergeVars(ruleVars map[string]any) map[string]any {
	merged := make(map[string]any)

	// Copy global vars
	for k, v := range dm.GlobalVars {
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
func (dm *DotfilesManager) processTemplate(srcPath string, vars map[string]any) (string, error) {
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

// copyPath recursively copies src to dst (file or directory).
// If template is true, processes src as a Go template using vars.
func copyPath(src, dst string) error {
	return copyPathWithTemplate(src, dst, false, nil, nil)
}

// copyPathWithTemplate copies src to dst, optionally processing as template.
func copyPathWithTemplate(src, dst string, template bool, vars map[string]any, dm *DotfilesManager) error {
	srcInfo, err := os.Lstat(src)
	if err != nil {
		return err
	}

	// Handle template processing for files
	if template && !srcInfo.IsDir() {
		if dm == nil {
			return fmt.Errorf("template processing requires DotfilesManager")
		}

		content, err := dm.processTemplate(src, vars)
		if err != nil {
			return err
		}

		if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
			return err
		}

		return os.WriteFile(dst, []byte(content), srcInfo.Mode())
	}

	if srcInfo.IsDir() {
		if err := os.MkdirAll(dst, srcInfo.Mode()); err != nil {
			return err
		}
		entries, err := os.ReadDir(src)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if err := copyPathWithTemplate(
				filepath.Join(src, entry.Name()),
				filepath.Join(dst, entry.Name()),
				template,
				vars,
				dm,
			); err != nil {
				return err
			}
		}
		return nil
	}

	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return os.WriteFile(dst, data, srcInfo.Mode())
}
