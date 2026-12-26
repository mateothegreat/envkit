// Package dotfiles provides Push operations for dotfiles repositories.
package dotfiles

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing/object"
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
// Uses go-git worktree.Add to stage everything for commit.
func gitAdd(sourcePath string, dryRun bool) error {
	if dryRun {
		fmt.Printf("[dry-run] git add -A\n")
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

	_, err = worktree.Add(".")
	if err != nil {
		return fmt.Errorf("failed to add changes: %w", err)
	}

	return nil
}

// hasChangesInIndex checks if there are staged changes to commit.
func hasChangesInIndex(sourcePath string, dryRun bool) (bool, error) {
	if dryRun {
		return true, nil
	}

	repo, err := git.PlainOpen(sourcePath)
	if err != nil {
		return false, fmt.Errorf("failed to open repository: %w", err)
	}

	worktree, err := repo.Worktree()
	if err != nil {
		return false, fmt.Errorf("failed to get worktree: %w", err)
	}

	status, err := worktree.Status()
	if err != nil {
		return false, fmt.Errorf("failed to get status: %w", err)
	}

	// Check if any files are staged (not Unmodified and not Untracked in worktree)
	for _, change := range status {
		if change.Staging != git.Unmodified {
			return true, nil
		}
	}

	return false, nil
}

// gitCommit creates a commit with the given message.
func gitCommit(sourcePath, message string, dryRun bool) error {
	if dryRun {
		fmt.Printf("[dry-run] git commit -m %q\n", message)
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

	// Get git user info from system config
	name, email, err := getGitUserInfo(sourcePath)
	if err != nil {
		// Use defaults if we can't read config
		name = "dotfiles"
		email = "dotfiles@localhost"
	}

	signature := &object.Signature{
		Name:  name,
		Email: email,
		When:  time.Now(),
	}

	_, err = worktree.Commit(message, &git.CommitOptions{
		All:       false,
		Author:    signature,
		Committer: signature,
	})
	if err != nil {
		return fmt.Errorf("failed to commit changes: %w", err)
	}

	return nil
}

// getGitUserInfo retrieves git user name and email from git config
func getGitUserInfo(path string) (name, email string, err error) {
	repo, err := git.PlainOpen(path)
	if err != nil {
		return "", "", err
	}

	cfg, err := repo.Config()
	if err == nil && cfg != nil {
		if user := cfg.User.Name; user != "" {
			name = user
		}
		if mail := cfg.User.Email; mail != "" {
			email = mail
		}
	}

	return name, email, nil
}

// gitPush pushes commits to the remote repository.
func gitPush(sourcePath, branch string, force, dryRun bool) error {
	if dryRun {
		args := []string{"push"}
		if force {
			args = append(args, "--force")
		}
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

	opts := &git.PushOptions{
		RemoteName: "origin",
		Force:      force,
	}

	err = repo.Push(opts)
	if err != nil {
		if err == git.NoErrAlreadyUpToDate {
			return nil
		}
		return fmt.Errorf("failed to push changes: %w", err)
	}

	return nil
}
