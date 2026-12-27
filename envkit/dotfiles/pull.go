// Package dotfiles provides Pull operations for dotfiles repositories.
package dotfiles

import (
	"context"
	"fmt"

	"github.com/go-git/go-git/v5"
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
	sourcePath := ExpandPath(dotfile.SourceOrTarget())

	// First pull on this machine: clone instead of pulling
	cloned, err := EnsureSource(context.Background(), dotfile, opts.DryRun)
	if err != nil {
		return "", err
	}
	if cloned {
		return "cloned", nil
	}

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
	if dryRun {
		args := []string{"pull"}
		if branch != "" {
			args = append(args, "origin", branch)
		}
		fmt.Printf("[dry-run] git %v\n", args)
		return nil
	}

	repo, err := git.PlainOpen(sourcePath)
	if err != nil {
		return fmt.Errorf("failed to open repository: %w", err)
	}

	worktree, err := repo.Worktree()
	if err != nil {
		return fmt.Errorf("failed to get worktree: %w", err)
	}

	opts := &git.PullOptions{
		RemoteName:        "origin",
		RecurseSubmodules: git.DefaultSubmoduleRecursionDepth,
		Force:             true,
	}

	err = worktree.Pull(opts)
	if err != nil && err != git.NoErrAlreadyUpToDate {
		return fmt.Errorf("failed to pull changes: %w", err)
	}

	return nil
}
