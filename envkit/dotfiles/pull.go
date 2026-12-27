// Package dotfiles provides Pull operations for dotfiles repositories.
package dotfiles

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/plumbing/storer"
)

// PullOptions holds configuration for pull operations.
type PullOptions struct {
	DryRun bool
	Branch string
}

// Statuses returned by PullDotfile.
const (
	// PullCloned means the source did not exist and was cloned.
	PullCloned = "cloned"
	// PullUpToDate means the remote had no new commits.
	PullUpToDate = "up to date"
	// PullPulled means new commits were fast-forwarded into the checkout.
	PullPulled = "pulled"
	// PullSkippedPrefix starts the status of a dotfile that was not pulled.
	PullSkippedPrefix = "skipped"
)

// PullResult describes what PullDotfile did.
type PullResult struct {
	// Status is one of the Pull* constants, or starts with PullSkippedPrefix.
	Status string
	// Head is the short hash of HEAD after the pull.
	Head string
	// Commits lists the new commits, newest first, as "<short hash> <subject>".
	Commits []string
}

// PullDotfile fast-forwards the dotfile's repository from origin.
//
// As for push, the provider does not decide: any source that is a git
// repository is pulled, including a `provider: local` clone. A source that is
// not a repository is skipped, except for the git and github providers, where
// it is cloned first.
//
// The pull only fast-forwards. If the local branch has commits the remote does
// not, or the remote changed files that have local edits, the pull fails and
// nothing is overwritten.
func PullDotfile(dotfile *Dotfile, opts PullOptions) (PullResult, error) {
	if p := dotfile.ProviderOrDefault(); p == "git" || p == "github" {
		// First pull on this machine: clone instead of pulling.
		cloned, err := EnsureSource(context.Background(), dotfile, opts.DryRun)
		if err != nil {
			return PullResult{}, err
		}
		if cloned {
			return PullResult{Status: PullCloned}, nil
		}
	}

	sourcePath := ExpandPath(dotfile.SourceOrTarget())
	if !PathExists(sourcePath) {
		return PullResult{}, fmt.Errorf("source not found: %s", sourcePath)
	}
	if !IsDirectory(filepath.Join(sourcePath, ".git")) {
		if p := dotfile.ProviderOrDefault(); p == "git" || p == "github" {
			return PullResult{}, fmt.Errorf("not a git repository: %s (no .git directory)", sourcePath)
		}
		return PullResult{Status: PullSkippedPrefix + ": " + sourcePath + " is not a git repository"}, nil
	}

	if opts.DryRun {
		if _, err := gitPull(sourcePath, opts.Branch, true); err != nil {
			return PullResult{}, err
		}
		return PullResult{Status: PullPulled + " (dry run)"}, nil
	}

	result, err := gitPull(sourcePath, opts.Branch, false)
	if err != nil {
		return PullResult{}, fmt.Errorf("git pull failed: %w", err)
	}
	return result, nil
}

// gitPull fast-forwards the checked-out branch from origin, or the branch named
// by branch. It returns the commits that arrived.
func gitPull(sourcePath, branch string, dryRun bool) (PullResult, error) {
	if dryRun {
		args := []string{"pull"}
		if branch != "" {
			args = append(args, "origin", branch)
		}
		fmt.Printf("[dry-run] git %v\n", args)
		return PullResult{}, nil
	}

	repo, err := git.PlainOpen(sourcePath)
	if err != nil {
		return PullResult{}, fmt.Errorf("failed to open repository: %w", err)
	}
	worktree, err := repo.Worktree()
	if err != nil {
		return PullResult{}, fmt.Errorf("failed to get worktree: %w", err)
	}
	before, err := repo.Head()
	if err != nil {
		return PullResult{}, fmt.Errorf("failed to read HEAD: %w", err)
	}

	pullOpts := &git.PullOptions{
		RemoteName:        "origin",
		RecurseSubmodules: git.DefaultSubmoduleRecursionDepth,
	}
	if branch != "" {
		pullOpts.ReferenceName = plumbing.NewBranchReferenceName(branch)
	}
	err = worktree.Pull(pullOpts)
	if err == git.NoErrAlreadyUpToDate {
		return PullResult{Status: PullUpToDate, Head: shortHash(before.Hash())}, nil
	}
	if err != nil {
		return PullResult{}, err
	}

	after, err := repo.Head()
	if err != nil {
		return PullResult{}, fmt.Errorf("failed to read HEAD: %w", err)
	}
	commits, err := commitsBetween(repo, after.Hash(), before.Hash())
	if err != nil {
		return PullResult{}, err
	}
	return PullResult{Status: PullPulled, Head: shortHash(after.Hash()), Commits: commits}, nil
}

// commitsBetween lists the commits reachable from head but not from base,
// newest first, as "<short hash> <subject>".
func commitsBetween(repo *git.Repository, head, base plumbing.Hash) ([]string, error) {
	iter, err := repo.Log(&git.LogOptions{From: head})
	if err != nil {
		return nil, fmt.Errorf("failed to read log: %w", err)
	}
	defer iter.Close()

	var lines []string
	err = iter.ForEach(func(c *object.Commit) error {
		if c.Hash == base {
			return storer.ErrStop
		}
		subject, _, _ := strings.Cut(c.Message, "\n")
		lines = append(lines, shortHash(c.Hash)+" "+subject)
		return nil
	})
	if err != nil && err != storer.ErrStop {
		return nil, fmt.Errorf("failed to read log: %w", err)
	}
	return lines, nil
}

// shortHash returns the first seven characters of h, as git prints them.
func shortHash(h plumbing.Hash) string {
	return h.String()[:7]
}
