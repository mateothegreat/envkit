// Package dotfiles provides Push operations for dotfiles repositories.
package dotfiles

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

// PushOptions holds configuration for push operations.
type PushOptions struct {
	DryRun bool
	Force  bool
	Branch string
	Message string
}

// PushDotfile handles push logic for a single dotfile.
// Returns status string (committed and pushed, nothing to commit, skipped) or error.
//
// This is the library function that handles the actual git operations.
func PushDotfile(dotfile *Dotfile, opts PushOptions) (string, error) {
	provider := dotfile.ProviderOrDefault()

	// Skip non-git providers
	if provider != "git" && provider != "github" {
		return "skipped", nil
	}

	// Get source path - defaults to Target if Source is empty
	sourcePath := dotfile.Source
	if sourcePath == "" {
		sourcePath = dotfile.Target
	}
	sourcePath = ExpandPath(sourcePath)

	// Verify source exists
	if !PathExists(sourcePath) {
		return "", fmt.Errorf("source not found: %s", sourcePath)
	}

	// Verify it's a git repository
	if err := isGitRepository(sourcePath, opts.DryRun); err != nil {
		return "", err
	}

	// Stage changes
	if err := gitAdd(sourcePath, opts.DryRun); err != nil {
		return "", fmt.Errorf("git add failed: %w", err)
	}

	// Check if there's anything to commit
	hasChanges, err := hasChangesInIndex(sourcePath, opts.DryRun)
	if err != nil {
		return "", fmt.Errorf("check status failed: %w", err)
	}

	if !hasChanges {
		return "nothing to commit", nil
	}

	// Commit changes
	if err := gitCommit(sourcePath, opts.Message, opts.DryRun); err != nil {
		return "", fmt.Errorf("git commit failed: %w", err)
	}

	// Push to remote
	if err := gitPush(sourcePath, opts.Branch, opts.Force, opts.DryRun); err != nil {
		return "", fmt.Errorf("git push failed: %w", err)
	}

	return "committed and pushed", nil
}

// isGitRepository checks if a directory is a git repository.
func isGitRepository(sourcePath string, dryRun bool) error {
	gitDir := filepath.Join(sourcePath, ".git")
	if dryRun {
		// In dry-run mode, just validate the path exists
		if !PathExists(sourcePath) {
			return fmt.Errorf("source path does not exist: %s", sourcePath)
		}
		return nil
	}
	// Check if .git directory exists
	info, err := os.Stat(gitDir)
	if err != nil {
		return fmt.Errorf("not a git repository: %s (no .git directory)", sourcePath)
	}
	if !info.IsDir() {
		return fmt.Errorf("not a git repository: %s (.git is not a directory)", sourcePath)
	}
	return nil
}

// gitAdd stages all changes in the working directory, including untracked files.
// Uses 'git add -A' to stage everything for commit.
func gitAdd(sourcePath string, dryRun bool) error {
	addArgs := []string{"-C", sourcePath, "add", "-A"}

	if dryRun {
		fmt.Printf("[dry-run] git %v\n", addArgs)
		return nil
	}

	gitCmd := exec.Command("git", addArgs...)
	if output, err := gitCmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%s", string(output))
	}

	return nil
}

// hasChangesInIndex checks if there are staged changes to commit.
func hasChangesInIndex(sourcePath string, dryRun bool) (bool, error) {
	if dryRun {
		return true, nil
	}

	// Use git diff --cached to check for staged changes
	diffCmd := exec.Command("git", "-C", sourcePath, "diff", "--cached", "--exit-code")
	err := diffCmd.Run()
	if err == nil {
		// exit code 0 means no changes
		return false, nil
	}

	// Check if it's the expected "no changes" exit code (1)
	if exitErr, ok := err.(*exec.ExitError); ok && exitErr.ExitCode() == 1 {
		// exit code 1 means there are changes
		return true, nil
	}

	// Any other error
	return false, err
}

// gitCommit creates a commit with the given message.
func gitCommit(sourcePath, message string, dryRun bool) error {
	commitArgs := []string{"-C", sourcePath, "commit", "-m", message}

	if dryRun {
		fmt.Printf("[dry-run] git %v\n", commitArgs)
		return nil
	}

	gitCmd := exec.Command("git", commitArgs...)
	if output, err := gitCmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%s", string(output))
	}

	return nil
}

// gitPush pushes commits to the remote repository.
func gitPush(sourcePath, branch string, force, dryRun bool) error {
	pushArgs := []string{"-C", sourcePath, "push"}

	if force {
		pushArgs = append(pushArgs, "--force")
	}

	if branch != "" {
		pushArgs = append(pushArgs, "origin", branch)
	}

	if dryRun {
		fmt.Printf("[dry-run] git %v\n", pushArgs)
		return nil
	}

	gitCmd := exec.Command("git", pushArgs...)
	if output, err := gitCmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%s", string(output))
	}

	return nil
}
