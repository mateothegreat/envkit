package dotfiles

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	dfpkg "github.com/mateothegreat/envkit/envkit/dotfiles"
)

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// cloneWithRemote creates a bare remote with one commit on main and a clone of
// it, and returns (clone, remote).
func cloneWithRemote(t *testing.T) (string, string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	seed := t.TempDir()
	write(t, filepath.Join(seed, "README"), "dotfiles\n")
	git(t, seed, "init", "-b", "main")
	git(t, seed, "add", ".")
	git(t, seed, "-c", "user.name=test", "-c", "user.email=test@example.com", "commit", "-m", "init")

	remote := filepath.Join(t.TempDir(), "remote.git")
	git(t, seed, "clone", "--bare", seed, remote)
	clone := filepath.Join(t.TempDir(), "dotfiles")
	git(t, seed, "clone", remote, clone)
	git(t, clone, "config", "user.name", "test")
	git(t, clone, "config", "user.email", "test@example.com")
	return clone, remote
}

// runPush runs `envkit dotfiles push` with args against cfg and returns its
// output and error.
func runPush(t *testing.T, cfg *dfpkg.Config, args ...string) (string, error) {
	t.Helper()
	cmd := newPushCmd(&Options{Config: cfg})
	var buf bytes.Buffer
	cmd.SetOut(&buf)
	cmd.SetErr(&buf)
	cmd.SetArgs(args)
	err := cmd.Execute()
	return buf.String(), err
}

// Regression: the reported case. The only dotfile uses `provider: local` and
// points at a git clone. `push` selected nothing and printed
// "0 pushed, 0 committed, 0 skipped, 0 error".
func TestPushCmdPushesLocalProviderGitRepo(t *testing.T) {
	clone, remote := cloneWithRemote(t)
	write(t, filepath.Join(clone, "new.txt"), "new\n")
	cfg := &dfpkg.Config{Dotfiles: []*dfpkg.Dotfile{
		{Name: "my-dotfiles", Provider: "local", Source: clone, Target: clone},
	}}

	out, err := runPush(t, cfg, "--message", "asdf")
	if err != nil {
		t.Fatalf("push: %v\n%s", err, out)
	}
	if !strings.Contains(out, "✓ my-dotfiles: committed and pushed") {
		t.Fatalf("output does not report the push:\n%s", out)
	}
	if !strings.Contains(out, "Summary: 1 pushed, 0 up to date, 0 skipped, 0 failed") {
		t.Fatalf("wrong summary:\n%s", out)
	}
	if got := git(t, remote, "log", "-1", "--format=%s", "main"); got != "asdf" {
		t.Fatalf("remote head subject = %q, want asdf", got)
	}
}

func TestPushCmdReportsEveryOutcome(t *testing.T) {
	changed, _ := cloneWithRemote(t)
	write(t, filepath.Join(changed, "new.txt"), "new\n")
	clean, _ := cloneWithRemote(t)
	plain := t.TempDir()
	missing := filepath.Join(t.TempDir(), "missing")

	cfg := &dfpkg.Config{Dotfiles: []*dfpkg.Dotfile{
		{Name: "changed", Provider: "local", Source: changed, Target: changed},
		{Name: "clean", Provider: "local", Source: clean, Target: clean},
		{Name: "plain", Provider: "local", Source: plain, Target: plain},
		{Name: "missing", Provider: "local", Source: missing, Target: missing},
	}}

	out, err := runPush(t, cfg, "-m", "msg")
	if err == nil {
		t.Fatalf("push returned no error although one dotfile failed:\n%s", out)
	}
	for _, want := range []string{
		"✓ changed: committed and pushed",
		"clean: up to date",
		"- plain: skipped: " + plain + " is not a git repository",
		"✗ missing: source not found",
		"Summary: 1 pushed, 1 up to date, 1 skipped, 1 failed",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
}

func TestPushCmdNamesSelectDotfiles(t *testing.T) {
	first, firstRemote := cloneWithRemote(t)
	second, secondRemote := cloneWithRemote(t)
	write(t, filepath.Join(first, "new.txt"), "new\n")
	write(t, filepath.Join(second, "new.txt"), "new\n")
	cfg := &dfpkg.Config{Dotfiles: []*dfpkg.Dotfile{
		{Name: "first", Provider: "local", Source: first, Target: first},
		{Name: "second", Provider: "local", Source: second, Target: second},
	}}

	out, err := runPush(t, cfg, "second", "-m", "only second")
	if err != nil {
		t.Fatalf("push: %v\n%s", err, out)
	}
	if got := git(t, secondRemote, "log", "-1", "--format=%s", "main"); got != "only second" {
		t.Fatalf("second remote subject = %q", got)
	}
	if got := git(t, firstRemote, "log", "-1", "--format=%s", "main"); got != "init" {
		t.Fatalf("first remote subject = %q, want it untouched", got)
	}
}

func TestPushCmdUnknownNameFails(t *testing.T) {
	clone, _ := cloneWithRemote(t)
	cfg := &dfpkg.Config{Dotfiles: []*dfpkg.Dotfile{
		{Name: "my-dotfiles", Provider: "local", Source: clone, Target: clone},
	}}
	out, err := runPush(t, cfg, "typo", "-m", "msg")
	if err == nil || !strings.Contains(err.Error(), "unknown dotfile(s): typo") {
		t.Fatalf("err = %v, want unknown dotfile error\n%s", err, out)
	}
}

func TestPushCmdRequiresMessage(t *testing.T) {
	clone, _ := cloneWithRemote(t)
	cfg := &dfpkg.Config{Dotfiles: []*dfpkg.Dotfile{
		{Name: "my-dotfiles", Provider: "local", Source: clone, Target: clone},
	}}
	if _, err := runPush(t, cfg); err == nil {
		t.Fatal("push without --message returned no error")
	}
}

func TestPushCmdDryRunChangesNothing(t *testing.T) {
	clone, remote := cloneWithRemote(t)
	write(t, filepath.Join(clone, "new.txt"), "new\n")
	before := git(t, remote, "rev-parse", "main")

	cmd := newPushCmd(&Options{
		DryRun: true,
		Config: &dfpkg.Config{Dotfiles: []*dfpkg.Dotfile{
			{Name: "my-dotfiles", Provider: "local", Source: clone, Target: clone},
		}},
	})
	var buf bytes.Buffer
	cmd.SetOut(&buf)
	cmd.SetErr(&buf)
	cmd.SetArgs([]string{"-m", "msg"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("push: %v\n%s", err, buf.String())
	}
	if !strings.Contains(buf.String(), "[dry-run] my-dotfiles: would commit and push") ||
		strings.Contains(buf.String(), "✓") {
		t.Fatalf("dry-run output claims a real push:\n%s", buf.String())
	}
	if after := git(t, remote, "rev-parse", "main"); after != before {
		t.Fatal("dry-run pushed to the remote")
	}
	if _, err := os.Stat(filepath.Join(clone, "new.txt")); err != nil {
		t.Fatal(err)
	}
	if got := git(t, clone, "status", "--porcelain"); got != "?? new.txt" {
		t.Fatalf("dry-run changed the clone:\n%s", got)
	}
}
