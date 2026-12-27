// Package dotfiles provides Push operations for dotfiles repositories.
package dotfiles

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/go-git/go-billy/v5/osfs"
	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/format/gitignore"
	"github.com/go-git/go-git/v5/plumbing/object"
)

// PushOptions holds configuration for push operations.
type PushOptions struct {
	DryRun  bool
	Force   bool
	Branch  string
	Message string
}

// Statuses returned by PushDotfile.
const (
	// PushCommittedAndPushed means changes were committed and sent to the remote.
	PushCommittedAndPushed = "committed and pushed"
	// PushPushed means there was nothing to commit, but commits that were
	// only local were sent to the remote.
	PushPushed = "pushed"
	// PushUpToDate means there was nothing to commit and nothing to send.
	PushUpToDate = "up to date"
	// PushSkippedPrefix starts the status of a dotfile that was not pushed. The
	// rest of the status gives the reason.
	PushSkippedPrefix = "skipped"
)

// PushDotfile stages and commits every change in the dotfile's repository and
// pushes the branch to the "origin" remote.
//
// Whether a dotfile can be pushed depends on its source being a git
// repository, not on its provider: a `provider: local` entry that points at a
// clone the user manages is pushed like a git or github entry. A source that
// is not a repository is skipped, except for the git and github providers,
// where a missing repository is an error.
//
// The push runs even when there is nothing to commit, so commits made outside
// envkit reach the remote too. Only one branch is pushed: opts.Branch, or the
// checked-out branch when opts.Branch is empty.
//
// It returns one of the Push* statuses, or a status starting with
// PushSkippedPrefix.
func PushDotfile(dotfile *Dotfile, opts PushOptions) (string, error) {
	sourcePath := ExpandPath(dotfile.SourceOrTarget())

	if !PathExists(sourcePath) {
		return "", fmt.Errorf("source not found: %s", sourcePath)
	}

	if !IsDirectory(filepath.Join(sourcePath, ".git")) {
		if p := dotfile.ProviderOrDefault(); p == "git" || p == "github" {
			return "", fmt.Errorf("not a git repository: %s (no .git directory)", sourcePath)
		}
		return PushSkippedPrefix + ": " + sourcePath + " is not a git repository", nil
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

	if hasChanges {
		if err := gitCommit(sourcePath, opts.Message, opts.DryRun); err != nil {
			return "", fmt.Errorf("git commit failed: %w", err)
		}
	}

	// Push even without a new commit: earlier commits may be unpushed.
	sent, err := gitPush(sourcePath, opts.Branch, opts.Force, opts.DryRun)
	if err != nil {
		return "", fmt.Errorf("git push failed: %w", err)
	}

	switch {
	case hasChanges:
		return PushCommittedAndPushed, nil
	case sent:
		return PushPushed, nil
	}
	return PushUpToDate, nil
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

	loadUserExcludes(worktree)
	if err := worktree.AddWithOptions(&git.AddOptions{All: true}); err != nil {
		return fmt.Errorf("failed to add changes: %w", err)
	}

	return nil
}

// loadUserExcludes adds the ignore patterns that git applies from outside the
// repository to worktree: the system and global core.excludesfile, or, when
// no global core.excludesfile is set, the default global file
// $XDG_CONFIG_HOME/git/ignore (~/.config/git/ignore).
//
// go-git reads only the repository's own .gitignore files. Without these
// patterns, files the user ignores globally, such as editor swap files, would
// be staged, committed, and pushed.
func loadUserExcludes(worktree *git.Worktree) {
	root := osfs.New("/")
	if patterns, err := gitignore.LoadSystemPatterns(root); err == nil {
		worktree.Excludes = append(worktree.Excludes, patterns...)
	}
	if patterns, err := gitignore.LoadGlobalPatterns(root); err == nil {
		worktree.Excludes = append(worktree.Excludes, patterns...)
	}

	// git reads the default global file only when core.excludesfile is unset.
	if cfg, err := config.LoadConfig(config.GlobalScope); err == nil &&
		cfg.Raw.Section("core").Option("excludesfile") != "" {
		return
	}

	configHome := os.Getenv("XDG_CONFIG_HOME")
	if configHome == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return
		}
		configHome = filepath.Join(home, ".config")
	}
	data, err := os.ReadFile(filepath.Join(configHome, "git", "ignore"))
	if err != nil {
		return
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimRight(line, "\r")
		if strings.TrimSpace(line) == "" || strings.HasPrefix(line, "#") {
			continue
		}
		worktree.Excludes = append(worktree.Excludes, gitignore.ParsePattern(line, nil))
	}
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

	loadUserExcludes(worktree)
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

// gitPush pushes one branch to the "origin" remote: branch, or the checked-out
// branch when branch is empty. It reports whether the remote received anything;
// false means the remote was already up to date.
func gitPush(sourcePath, branch string, force, dryRun bool) (bool, error) {
	if dryRun {
		args := []string{"push"}
		if force {
			args = append(args, "--force")
		}
		if branch != "" {
			args = append(args, "origin", branch)
		}
		fmt.Printf("[dry-run] git %v\n", args)
		return true, nil
	}

	repo, err := git.PlainOpen(sourcePath)
	if err != nil {
		return false, fmt.Errorf("failed to open repository: %w", err)
	}

	ref := plumbing.NewBranchReferenceName(branch)
	if branch == "" {
		head, err := repo.Head()
		if err != nil {
			return false, fmt.Errorf("failed to read HEAD: %w", err)
		}
		if !head.Name().IsBranch() {
			return false, fmt.Errorf("HEAD is not on a branch; check out a branch or pass --branch")
		}
		ref = head.Name()
	}

	err = repo.Push(&git.PushOptions{
		RemoteName: "origin",
		RefSpecs:   []config.RefSpec{config.RefSpec(ref + ":" + ref)},
		Force:      force,
	})
	if err == git.NoErrAlreadyUpToDate {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("failed to push changes: %w", err)
	}

	return true, nil
}
