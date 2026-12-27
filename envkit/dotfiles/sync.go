// Package dotfiles sync: copy installed targets back into the dotfiles
// repository and commit the result.
package dotfiles

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/go-git/go-git/v5"
)

// CommitTitle is the first line of every commit made by CommitDotfile.
const CommitTitle = "envkit commit"

var (
	// ErrTemplateRule means a template rule's target is rendered output, so
	// it cannot be copied back to the template source.
	ErrTemplateRule = errors.New("template rule: target is rendered, not copied back")
	// ErrDirectoryRule means a rule's target is a directory. Directories are
	// not copied back.
	ErrDirectoryRule = errors.New("directory rule: not copied back")
)

// RuleTargetPath returns the path where rule is installed. It mirrors
// installRule: an existing directory target receives the source inside it.
func RuleTargetPath(d *Dotfile, rule *Rule) string {
	dst := ExpandPath(rule.Target)
	if IsDirectory(dst) {
		dst = filepath.Join(dst, filepath.Base(RuleSourcePath(d, rule)))
	}
	return dst
}

// CopyBack copies the content of an installed copy rule's target to the
// rule's source in the dotfiles repository. It reports whether the source
// changed.
//
// A symlink target is left alone and reports false: its edits already land in
// the source. A template target is never copied back. In dry-run mode nothing
// is written; a change that would be copied reports true.
func CopyBack(d *Dotfile, rule *Rule, dryRun bool) (bool, error) {
	if rule.Template {
		return false, ErrTemplateRule
	}
	dst := RuleTargetPath(d, rule)
	if IsSymlink(dst) {
		return false, nil
	}
	info, err := os.Lstat(dst)
	if err != nil {
		return false, fmt.Errorf("target: %w", err)
	}
	if info.IsDir() {
		return false, ErrDirectoryRule
	}

	src := RuleSourcePath(d, rule)
	if PathExists(src) && FileHash(src) == FileHash(dst) {
		return false, nil
	}
	if dryRun {
		return true, nil
	}

	data, err := os.ReadFile(dst)
	if err != nil {
		return false, fmt.Errorf("read target: %w", err)
	}
	if err := EnsureDir(filepath.Dir(src)); err != nil {
		return false, err
	}
	if err := os.WriteFile(src, data, info.Mode().Perm()); err != nil {
		return false, fmt.Errorf("write source: %w", err)
	}
	return true, nil
}

// CommitOptions controls CommitDotfile.
type CommitOptions struct {
	DryRun bool
	// Push sends the commit to origin after committing.
	Push bool
}

// Statuses returned by CommitDotfile.
const (
	CommitNothing   = "nothing to commit"
	CommitCommitted = "committed"
	CommitPushed    = "committed and pushed"
)

// CommitDotfile stages every change in the dotfile's repository and commits
// it. The commit message is generated: CommitTitle, a blank line, then one
// line per changed file in the form "M path" (modified), "A path" (added), or
// "D path" (deleted). With opts.Push the commit is pushed to origin.
//
// The source must be a git repository. Like push, the commit covers every
// change in the repository, not only the files that were copied.
func CommitDotfile(d *Dotfile, opts CommitOptions) (string, error) {
	sourcePath := ExpandPath(d.SourceOrTarget())
	if !IsDirectory(filepath.Join(sourcePath, ".git")) {
		return "", fmt.Errorf("not a git repository: %s", sourcePath)
	}

	changes, err := changedPaths(sourcePath)
	if err != nil {
		return "", err
	}
	if len(changes) == 0 {
		return CommitNothing, nil
	}
	message := commitMessage(changes)

	if opts.DryRun {
		fmt.Printf("[dry-run] git commit -m %q\n", message)
		if opts.Push {
			fmt.Println("[dry-run] git push")
			return CommitPushed, nil
		}
		return CommitCommitted, nil
	}

	if err := gitAdd(sourcePath, false); err != nil {
		return "", fmt.Errorf("git add failed: %w", err)
	}
	if err := gitCommit(sourcePath, message, false); err != nil {
		return "", fmt.Errorf("git commit failed: %w", err)
	}
	if !opts.Push {
		return CommitCommitted, nil
	}
	if _, err := gitPush(sourcePath, "", false, false); err != nil {
		return "", fmt.Errorf("git push failed: %w", err)
	}
	return CommitPushed, nil
}

// commitMessage joins CommitTitle and the change lines.
func commitMessage(changes []string) string {
	return CommitTitle + "\n\n" + strings.Join(changes, "\n") + "\n"
}

// changedPaths lists the files that differ from HEAD, sorted by path, as
// "M path", "A path", or "D path". Files ignored by git are not listed.
func changedPaths(sourcePath string) ([]string, error) {
	repo, err := git.PlainOpen(sourcePath)
	if err != nil {
		return nil, fmt.Errorf("failed to open repository: %w", err)
	}
	worktree, err := repo.Worktree()
	if err != nil {
		return nil, fmt.Errorf("failed to get worktree: %w", err)
	}
	loadUserExcludes(worktree)
	status, err := worktree.Status()
	if err != nil {
		return nil, fmt.Errorf("failed to get status: %w", err)
	}

	paths := make([]string, 0, len(status))
	for path, s := range status {
		if s.Staging != git.Unmodified || s.Worktree != git.Unmodified {
			paths = append(paths, path)
		}
	}
	sort.Strings(paths)

	lines := make([]string, 0, len(paths))
	for _, path := range paths {
		s := status[path]
		code := "M"
		switch {
		case s.Staging == git.Untracked, s.Worktree == git.Untracked, s.Staging == git.Added:
			code = "A"
		case s.Staging == git.Deleted, s.Worktree == git.Deleted:
			code = "D"
		}
		lines = append(lines, code+" "+path)
	}
	return lines, nil
}
