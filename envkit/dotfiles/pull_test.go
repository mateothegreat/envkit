package dotfiles

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// pushFromOther commits a file on the remote through a second clone, so the
// clone under test falls behind.
func pushFromOther(t *testing.T, remote, name string) {
	t.Helper()
	other := filepath.Join(t.TempDir(), "other")
	runGit(t, remote, "clone", remote, other)
	runGit(t, other, "config", "user.name", "test")
	runGit(t, other, "config", "user.email", "test@example.com")
	if err := os.WriteFile(filepath.Join(other, name), []byte("x\n"), 0644); err != nil {
		t.Fatal(err)
	}
	runGit(t, other, "add", ".")
	runGit(t, other, "commit", "-m", "remote: "+name)
	runGit(t, other, "push", "origin", "main")
}

func TestPullDotfileLocalProviderPullsNewCommits(t *testing.T) {
	clone, remote := makeCloneWithRemote(t)
	pushFromOther(t, remote, "a.txt")
	pushFromOther(t, remote, "b.txt")

	res, err := PullDotfile(
		&Dotfile{Name: "my-dotfiles", Provider: "local", Source: clone, Target: clone},
		PullOptions{},
	)
	if err != nil {
		t.Fatalf("PullDotfile: %v", err)
	}
	if res.Status != PullPulled {
		t.Fatalf("status = %q, want pulled", res.Status)
	}
	if len(res.Commits) != 2 || !strings.HasSuffix(res.Commits[0], "remote: b.txt") ||
		!strings.HasSuffix(res.Commits[1], "remote: a.txt") {
		t.Fatalf("commits = %q, want two remote commits, newest first", res.Commits)
	}
	if res.Head != gitOut(t, clone, "rev-parse", "--short=7", "HEAD") {
		t.Fatalf("head = %s", res.Head)
	}
	if _, err := os.Stat(filepath.Join(clone, "b.txt")); err != nil {
		t.Fatalf("pulled file missing: %v", err)
	}
}

func TestPullDotfileUpToDate(t *testing.T) {
	clone, _ := makeCloneWithRemote(t)
	res, err := PullDotfile(
		&Dotfile{Name: "my-dotfiles", Provider: "local", Source: clone, Target: clone},
		PullOptions{},
	)
	if err != nil {
		t.Fatalf("PullDotfile: %v", err)
	}
	if res.Status != PullUpToDate || len(res.Commits) != 0 {
		t.Fatalf("result = %+v, want up to date", res)
	}
}

func TestPullDotfileNonRepoSkipped(t *testing.T) {
	res, err := PullDotfile(
		&Dotfile{Name: "my-dotfiles", Provider: "local", Source: t.TempDir(), Target: t.TempDir()},
		PullOptions{},
	)
	if err != nil {
		t.Fatalf("PullDotfile: %v", err)
	}
	if !strings.HasPrefix(res.Status, PullSkippedPrefix) ||
		!strings.Contains(res.Status, "not a git repository") {
		t.Fatalf("status = %q, want skipped with reason", res.Status)
	}
}

// A local branch with its own commit cannot fast-forward; the pull must fail
// and leave the clone as it was.
func TestPullDotfileDivergedFailsWithoutOverwriting(t *testing.T) {
	clone, remote := makeCloneWithRemote(t)
	pushFromOther(t, remote, "theirs.txt")
	write(t, filepath.Join(clone, "mine.txt"), "mine\n")
	runGit(t, clone, "add", ".")
	runGit(t, clone, "commit", "-m", "local")
	before := gitOut(t, clone, "rev-parse", "HEAD")

	if _, err := PullDotfile(
		&Dotfile{Name: "my-dotfiles", Provider: "local", Source: clone, Target: clone},
		PullOptions{},
	); err == nil {
		t.Fatal("diverged pull returned no error")
	}
	if after := gitOut(t, clone, "rev-parse", "HEAD"); after != before {
		t.Fatal("failed pull moved HEAD")
	}
	if _, err := os.Stat(filepath.Join(clone, "mine.txt")); err != nil {
		t.Fatal("local commit was lost")
	}
}

func TestPullDotfileDryRunChangesNothing(t *testing.T) {
	clone, remote := makeCloneWithRemote(t)
	pushFromOther(t, remote, "a.txt")
	before := gitOut(t, clone, "rev-parse", "HEAD")

	if _, err := PullDotfile(
		&Dotfile{Name: "my-dotfiles", Provider: "local", Source: clone, Target: clone},
		PullOptions{DryRun: true},
	); err != nil {
		t.Fatalf("PullDotfile dry-run: %v", err)
	}
	if after := gitOut(t, clone, "rev-parse", "HEAD"); after != before {
		t.Fatal("dry-run pulled")
	}
}
