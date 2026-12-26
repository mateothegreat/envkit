// Package dotfiles provides Pull operations for dotfiles repositories.
package dotfiles

import (
	"fmt"
	"os/exec"
)

// PullOptions holds configuration for pull operations.
type PullOptions struct {
	DryRun bool
	Branch string
}

// PullDotfile handles pull logic for a single dotfile.
// Returns status string (pulled, nothing to pull, skipped) or error.
//
// This is the library function that handles the actual git operations.
func PullDotfile(dotfile *Dotfile, opts PullOptions) (string, error) {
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

	// Pull from remote
	if err := gitPull(sourcePath, opts.Branch, opts.DryRun); err != nil {
		return "", fmt.Errorf("git pull failed: %w", err)
	}

	return "pulled", nil
}

// gitPull pulls commits from the remote repository.
func gitPull(sourcePath, branch string, dryRun bool) error {
	pullArgs := []string{"-C", sourcePath, "pull"}

	if branch != "" {
		pullArgs = append(pullArgs, "origin", branch)
	}

	if dryRun {
		fmt.Printf("[dry-run] git %v\n", pullArgs)
		return nil
	}

	gitCmd := exec.Command("git", pullArgs...)
	if output, err := gitCmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%s", string(output))
	}

	return nil
}
