package dotfiles

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// gitOut runs git in dir and returns its trimmed output.
func gitOut(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// makeCloneWithRemote creates a bare remote with one commit on main and a
// clone of it, and returns (clone, remote).
func makeCloneWithRemote(t *testing.T) (string, string) {
	t.Helper()
	seed := makeRemoteRepo(t)
	remote := filepath.Join(t.TempDir(), "remote.git")
	runGit(t, seed, "clone", "--bare", seed, remote)

	clone := filepath.Join(t.TempDir(), "dotfiles")
	runGit(t, seed, "clone", remote, clone)
	runGit(t, clone, "config", "user.name", "test")
	runGit(t, clone, "config", "user.email", "test@example.com")
	return clone, remote
}

// Regression: a `provider: local` dotfile whose source is a git repository
// was never pushed, because only the git and github providers were accepted.
func TestPushDotfileLocalProviderGitRepoCommitsAndPushes(t *testing.T) {
	clone, remote := makeCloneWithRemote(t)
	if err := os.WriteFile(filepath.Join(clone, "new.txt"), []byte("new\n"), 0644); err != nil {
		t.Fatal(err)
	}

	status, err := PushDotfile(
		&Dotfile{Name: "my-dotfiles", Provider: "local", Source: clone, Target: clone},
		PushOptions{Message: "add new"},
	)
	if err != nil {
		t.Fatalf("PushDotfile: %v", err)
	}
	if status != "committed and pushed" {
		t.Fatalf("status = %q, want committed and pushed", status)
	}
	if got := gitOut(t, remote, "log", "-1", "--format=%s", "main"); got != "add new" {
		t.Fatalf("remote head subject = %q, want the new commit", got)
	}
	if got := gitOut(t, remote, "show", "main:new.txt"); got != "new" {
		t.Fatalf("remote new.txt = %q", got)
	}
	if got := gitOut(t, clone, "status", "--porcelain"); got != "" {
		t.Fatalf("clone is not clean after push:\n%s", got)
	}
}

// Regression: with a clean working tree the push step was skipped, so commits
// made by hand stayed local.
func TestPushDotfilePushesExistingCommits(t *testing.T) {
	clone, remote := makeCloneWithRemote(t)
	if err := os.WriteFile(filepath.Join(clone, "new.txt"), []byte("new\n"), 0644); err != nil {
		t.Fatal(err)
	}
	runGit(t, clone, "add", ".")
	runGit(t, clone, "commit", "-m", "by hand")

	status, err := PushDotfile(
		&Dotfile{Name: "my-dotfiles", Provider: "local", Source: clone, Target: clone},
		PushOptions{Message: "unused"},
	)
	if err != nil {
		t.Fatalf("PushDotfile: %v", err)
	}
	if status != "pushed" {
		t.Fatalf("status = %q, want pushed", status)
	}
	if got := gitOut(t, remote, "log", "-1", "--format=%s", "main"); got != "by hand" {
		t.Fatalf("remote head subject = %q, want the hand-made commit", got)
	}
}

func TestPushDotfileUpToDate(t *testing.T) {
	clone, remote := makeCloneWithRemote(t)
	before := gitOut(t, remote, "rev-parse", "main")

	status, err := PushDotfile(
		&Dotfile{Name: "my-dotfiles", Provider: "local", Source: clone, Target: clone},
		PushOptions{Message: "unused"},
	)
	if err != nil {
		t.Fatalf("PushDotfile: %v", err)
	}
	if status != "up to date" {
		t.Fatalf("status = %q, want up to date", status)
	}
	if after := gitOut(t, remote, "rev-parse", "main"); after != before {
		t.Fatal("remote changed although there was nothing to push")
	}
	if got := gitOut(t, clone, "rev-list", "--count", "HEAD"); got != "1" {
		t.Fatalf("clone has %s commits, want no empty commit", got)
	}
}

func TestPushDotfileGitProvider(t *testing.T) {
	clone, remote := makeCloneWithRemote(t)
	if err := os.WriteFile(filepath.Join(clone, "new.txt"), []byte("new\n"), 0644); err != nil {
		t.Fatal(err)
	}
	d := &Dotfile{Name: "repo", Provider: "git", URL: remote, Target: clone}

	status, err := PushDotfile(d, PushOptions{Message: "add new"})
	if err != nil {
		t.Fatalf("PushDotfile: %v", err)
	}
	if status != "committed and pushed" {
		t.Fatalf("status = %q", status)
	}
}

// Only the current branch is pushed; other local branches stay local.
func TestPushDotfilePushesOnlyCurrentBranch(t *testing.T) {
	clone, remote := makeCloneWithRemote(t)
	runGit(t, clone, "branch", "scratch")
	if err := os.WriteFile(filepath.Join(clone, "new.txt"), []byte("new\n"), 0644); err != nil {
		t.Fatal(err)
	}

	if _, err := PushDotfile(
		&Dotfile{Name: "my-dotfiles", Provider: "local", Source: clone, Target: clone},
		PushOptions{Message: "add new"},
	); err != nil {
		t.Fatalf("PushDotfile: %v", err)
	}
	if got := gitOut(t, remote, "branch", "--format=%(refname:short)"); got != "main" {
		t.Fatalf("remote branches = %q, want only main", got)
	}
}

func TestPushDotfileBranchOption(t *testing.T) {
	clone, remote := makeCloneWithRemote(t)
	runGit(t, clone, "checkout", "-b", "feature")
	if err := os.WriteFile(filepath.Join(clone, "new.txt"), []byte("new\n"), 0644); err != nil {
		t.Fatal(err)
	}
	runGit(t, clone, "add", ".")
	runGit(t, clone, "commit", "-m", "feature work")
	runGit(t, clone, "checkout", "main")

	status, err := PushDotfile(
		&Dotfile{Name: "my-dotfiles", Provider: "local", Source: clone, Target: clone},
		PushOptions{Message: "unused", Branch: "feature"},
	)
	if err != nil {
		t.Fatalf("PushDotfile: %v", err)
	}
	if status != "pushed" {
		t.Fatalf("status = %q, want pushed", status)
	}
	if got := gitOut(t, remote, "log", "-1", "--format=%s", "feature"); got != "feature work" {
		t.Fatalf("remote feature subject = %q", got)
	}
}

// A remote that moved ahead rejects the push; that must be an error, not a
// silent success.
func TestPushDotfileRejectedWhenBehind(t *testing.T) {
	clone, remote := makeCloneWithRemote(t)

	other := filepath.Join(t.TempDir(), "other")
	runGit(t, clone, "clone", remote, other)
	runGit(t, other, "config", "user.name", "test")
	runGit(t, other, "config", "user.email", "test@example.com")
	if err := os.WriteFile(filepath.Join(other, "theirs.txt"), []byte("x\n"), 0644); err != nil {
		t.Fatal(err)
	}
	runGit(t, other, "add", ".")
	runGit(t, other, "commit", "-m", "theirs")
	runGit(t, other, "push", "origin", "main")

	if err := os.WriteFile(filepath.Join(clone, "mine.txt"), []byte("y\n"), 0644); err != nil {
		t.Fatal(err)
	}
	_, err := PushDotfile(
		&Dotfile{Name: "my-dotfiles", Provider: "local", Source: clone, Target: clone},
		PushOptions{Message: "mine"},
	)
	if err == nil {
		t.Fatal("push to a remote that is ahead returned no error")
	}
	if got := gitOut(t, remote, "log", "-1", "--format=%s", "main"); got != "theirs" {
		t.Fatalf("remote head subject = %q, want it unchanged", got)
	}
}

// A plain directory under a non-git provider is not an error: it has nothing
// to push.
func TestPushDotfileLocalDirectoryIsSkipped(t *testing.T) {
	dir := t.TempDir()
	status, err := PushDotfile(
		&Dotfile{Name: "my-dotfiles", Provider: "local", Source: dir, Target: dir},
		PushOptions{Message: "x"},
	)
	if err != nil {
		t.Fatalf("PushDotfile: %v", err)
	}
	if !strings.HasPrefix(status, "skipped") || !strings.Contains(status, "not a git repository") {
		t.Fatalf("status = %q, want skipped with the reason", status)
	}
}

// A git provider whose source is not a repository is broken, not skippable.
func TestPushDotfileGitProviderWithoutRepoFails(t *testing.T) {
	d := &Dotfile{Name: "repo", Provider: "git", URL: "unused", Target: t.TempDir()}
	if _, err := PushDotfile(d, PushOptions{Message: "x"}); err == nil {
		t.Fatal("expected an error for a git provider without a repository")
	}
}

func TestPushDotfileMissingSourceFails(t *testing.T) {
	d := &Dotfile{
		Name:     "my-dotfiles",
		Provider: "local",
		Source:   filepath.Join(t.TempDir(), "missing"),
		Target:   filepath.Join(t.TempDir(), "missing"),
	}
	if _, err := PushDotfile(d, PushOptions{Message: "x"}); err == nil {
		t.Fatal("expected an error for a missing source")
	}
}

func TestPushDotfileDryRunChangesNothing(t *testing.T) {
	clone, remote := makeCloneWithRemote(t)
	before := gitOut(t, remote, "rev-parse", "main")
	if err := os.WriteFile(filepath.Join(clone, "new.txt"), []byte("new\n"), 0644); err != nil {
		t.Fatal(err)
	}

	if _, err := PushDotfile(
		&Dotfile{Name: "my-dotfiles", Provider: "local", Source: clone, Target: clone},
		PushOptions{Message: "x", DryRun: true},
	); err != nil {
		t.Fatalf("PushDotfile: %v", err)
	}
	if after := gitOut(t, remote, "rev-parse", "main"); after != before {
		t.Fatal("dry-run pushed to the remote")
	}
	if got := gitOut(t, clone, "status", "--porcelain"); got != "?? new.txt" {
		t.Fatalf("dry-run changed the clone:\n%s", got)
	}
}

// Files ignored through the user's global excludes file (core.excludesfile),
// such as editor swap files, must not be committed and pushed.
func TestPushDotfileHonorsGlobalExcludes(t *testing.T) {
	clone, remote := makeCloneWithRemote(t)

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	excludes := filepath.Join(home, "global-ignore")
	if err := os.WriteFile(excludes, []byte("*.swp\n"), 0644); err != nil {
		t.Fatal(err)
	}
	gitconfig := "[core]\n\texcludesfile = " + excludes + "\n"
	if err := os.WriteFile(filepath.Join(home, ".gitconfig"), []byte(gitconfig), 0644); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(clone, ".hello.swp"), []byte("swap"), 0644); err != nil {
		t.Fatal(err)
	}
	if got := gitOut(t, clone, "status", "--porcelain"); got != "" {
		t.Fatalf("fixture broken: git does not ignore the swap file:\n%s", got)
	}

	status, err := PushDotfile(
		&Dotfile{Name: "my-dotfiles", Provider: "local", Source: clone, Target: clone},
		PushOptions{Message: "junk"},
	)
	if err != nil {
		t.Fatalf("PushDotfile: %v", err)
	}
	if status != PushUpToDate {
		t.Fatalf("status = %q, want up to date", status)
	}
	if got := gitOut(
		t,
		remote,
		"ls-tree",
		"-r",
		"--name-only",
		"main",
	); strings.Contains(
		got,
		".swp",
	) {
		t.Fatalf("globally ignored file was pushed:\n%s", got)
	}
}

// Without core.excludesfile, git reads $XDG_CONFIG_HOME/git/ignore.
func TestPushDotfileHonorsDefaultGlobalIgnoreFile(t *testing.T) {
	clone, remote := makeCloneWithRemote(t)

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	ignore := filepath.Join(home, ".config", "git", "ignore")
	if err := os.MkdirAll(filepath.Dir(ignore), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ignore, []byte("# editors\n\n.DS_Store\n"), 0644); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(clone, ".DS_Store"), []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	if got := gitOut(t, clone, "status", "--porcelain"); got != "" {
		t.Fatalf("fixture broken: git does not ignore the file:\n%s", got)
	}

	status, err := PushDotfile(
		&Dotfile{Name: "my-dotfiles", Provider: "local", Source: clone, Target: clone},
		PushOptions{Message: "junk"},
	)
	if err != nil {
		t.Fatalf("PushDotfile: %v", err)
	}
	if status != PushUpToDate {
		t.Fatalf("status = %q, want up to date", status)
	}
	if got := gitOut(
		t,
		remote,
		"ls-tree",
		"-r",
		"--name-only",
		"main",
	); strings.Contains(
		got,
		".DS_Store",
	) {
		t.Fatalf("globally ignored file was pushed:\n%s", got)
	}
}

// A repository .gitignore is honored, and deletions are staged.
func TestPushDotfileStagesDeletionsAndHonorsGitignore(t *testing.T) {
	clone, remote := makeCloneWithRemote(t)
	if err := os.WriteFile(filepath.Join(clone, ".gitignore"), []byte("*.log\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(clone, "debug.log"), []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(clone, "dev", "scripts", "hello")); err != nil {
		t.Fatal(err)
	}

	status, err := PushDotfile(
		&Dotfile{Name: "my-dotfiles", Provider: "local", Source: clone, Target: clone},
		PushOptions{Message: "cleanup"},
	)
	if err != nil {
		t.Fatalf("PushDotfile: %v", err)
	}
	if status != PushCommittedAndPushed {
		t.Fatalf("status = %q", status)
	}
	if got := gitOut(t, remote, "ls-tree", "-r", "--name-only", "main"); got != ".gitignore" {
		t.Fatalf("remote files = %q, want only .gitignore", got)
	}
}
