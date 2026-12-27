// Package dotfiles manager for linking, unlinking, and status checking dotfiles.
package dotfiles

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
)

// Manager handles dotfile operations using providers.
type Manager struct {
	DryRun     bool
	Verbose    bool
	GlobalVars map[string]any
}

// NewManager creates a new dotfiles manager.
func NewManager(dryRun, verbose bool) *Manager {
	return &Manager{
		DryRun:     dryRun,
		Verbose:    verbose,
		GlobalVars: make(map[string]any),
	}
}

// Status represents the current state of a dotfile.
type Status string

const (
	StatusLinked   Status = "linked"
	StatusCopied   Status = "copied"
	StatusUnlinked Status = "unlinked"
	StatusMissing  Status = "missing"
	StatusDrift    Status = "drift"
	StatusError    Status = "error"
)

// CheckResult holds the result of a status check.
type CheckResult struct {
	Dotfile *Dotfile
	Status  Status
	Details map[string]interface{}
	Error   error
}

// Check inspects a dotfile and returns its current state.
func (m *Manager) Check(ctx context.Context, dotfile *Dotfile) *CheckResult {
	result := &CheckResult{
		Dotfile: dotfile,
		Details: make(map[string]interface{}),
	}

	// Expand paths
	sourcePath := ExpandPath(dotfile.SourceOrTarget())
	targetPath := ExpandPath(dotfile.Target)
	result.Details["source"] = sourcePath
	result.Details["target"] = targetPath

	// Check if source exists
	if !PathExists(sourcePath) {
		result.Status = StatusMissing
		result.Details["reason"] = "source not found"
		return result
	}

	// Check if target exists
	if !PathExists(targetPath) {
		result.Status = StatusUnlinked
		result.Details["reason"] = "target not linked"
		return result
	}

	// If we expect a symlink
	if dotfile.Link {
		if !IsSymlink(targetPath) {
			result.Status = StatusDrift
			result.Details["reason"] = "expected symlink but got regular file"
			return result
		}

		// Check if symlink points to source
		targetResolved, _ := ResolvePath(targetPath)
		sourceResolved, _ := ResolvePath(sourcePath)
		if targetResolved != sourceResolved {
			result.Status = StatusDrift
			result.Details["reason"] = "symlink points elsewhere"
			result.Details["symlink_target"] = SymlinkTarget(targetPath)
			return result
		}

		result.Status = StatusLinked
		return result
	}

	// We expect a copy (not symlink)
	if IsSymlink(targetPath) {
		result.Status = StatusDrift
		result.Details["reason"] = "expected copy but got symlink"
		return result
	}

	// Compare file hashes
	sourceHash := FileHash(sourcePath)
	targetHash := FileHash(targetPath)
	result.Details["source_hash"] = sourceHash
	result.Details["target_hash"] = targetHash

	if sourceHash == "" || targetHash == "" {
		result.Status = StatusDrift
		result.Details["reason"] = "unable to compute hash"
		return result
	}

	if sourceHash == targetHash {
		result.Status = StatusCopied
		return result
	}

	result.Status = StatusDrift
	result.Details["reason"] = "content mismatch"
	return result
}

// Link creates a symlink or copy of the dotfile at target.
func (m *Manager) Link(ctx context.Context, dotfile *Dotfile) error {
	if _, err := EnsureSource(ctx, dotfile, m.DryRun); err != nil {
		return fmt.Errorf("fetch %s: %w", dotfile.Name, err)
	}

	sourcePath := ExpandPath(dotfile.SourceOrTarget())
	targetPath := ExpandPath(dotfile.Target)

	if m.Verbose {
		fmt.Printf("Linking %s\n", dotfile.Name)
		fmt.Printf("  Source: %s\n", sourcePath)
		fmt.Printf("  Target: %s\n", targetPath)
		fmt.Printf("  Mode:   %v\n", map[bool]string{true: "symlink", false: "copy"}[dotfile.Link])
	}

	// Ensure source exists
	if !PathExists(sourcePath) {
		return fmt.Errorf("source not found: %s", sourcePath)
	}

	// Ensure target directory exists
	targetDir := filepath.Dir(targetPath)
	if err := EnsureDir(targetDir); err != nil {
		return err
	}

	// Back up existing target if requested
	if dotfile.Backup && PathExists(targetPath) {
		backupPath, err := BackupFile(targetPath)
		if err != nil {
			return err
		}
		if m.Verbose {
			fmt.Printf("  Backed up to: %s\n", backupPath)
		}
	} else if PathExists(targetPath) {
		return fmt.Errorf("target already exists: %s (use --backup to preserve)", targetPath)
	}

	if m.DryRun {
		fmt.Printf("[dry-run] link %s -> %s\n", targetPath, sourcePath)
		return nil
	}

	// Create symlink or copy
	if dotfile.Link {
		if err := os.Symlink(sourcePath, targetPath); err != nil {
			return fmt.Errorf("symlink: %w", err)
		}
	} else {
		if err := CopyPath(sourcePath, targetPath); err != nil {
			return fmt.Errorf("copy: %w", err)
		}
	}

	// Execute post-link commands
	if err := m.runCommands(ctx, dotfile.Commands); err != nil {
		return err
	}

	return nil
}

// Uninstall removes a dotfile link or copy.
func (m *Manager) Uninstall(ctx context.Context, dotfile *Dotfile) error {
	targetPath := ExpandPath(dotfile.Target)

	if m.Verbose {
		fmt.Printf("Uninstalling %s\n", dotfile.Name)
		fmt.Printf("  Target: %s\n", targetPath)
	}

	if !PathExists(targetPath) {
		if m.Verbose {
			fmt.Printf("  (target does not exist)\n")
		}
		return nil
	}

	if m.DryRun {
		fmt.Printf("[dry-run] uninstall %s\n", targetPath)
		return nil
	}

	// Try to restore backup if present
	backupPath := targetPath + ".bak"
	if PathExists(backupPath) {
		if err := RestoreBackup(targetPath); err != nil {
			return err
		}
		if m.Verbose {
			fmt.Printf("  Restored from: %s\n", backupPath)
		}
		return nil
	}

	// Otherwise just remove the target
	if err := RemovePath(targetPath); err != nil {
		return err
	}

	return nil
}

// Search finds dotfiles by name, provider, or tag.
// Returns all matching dotfiles.
func Search(dotfiles []*Dotfile, query string) []*Dotfile {
	var results []*Dotfile

	for _, d := range dotfiles {
		// Match name
		if d.Name == query {
			results = append(results, d)
			continue
		}

		// Match provider
		if d.Provider == query {
			results = append(results, d)
			continue
		}

		// Match tags
		for _, tag := range d.Tags {
			if tag == query {
				results = append(results, d)
				break
			}
		}
	}

	return results
}
