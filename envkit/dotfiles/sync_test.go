package dotfiles

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func syncRule(repo string) (*Dotfile, *Rule) {
	rule := &Rule{
		Source: "dev/scripts/test.sh",
		Target: filepath.Join(repo, "..", "demo", "test.sh"),
		Type:   "copy",
	}
	return &Dotfile{Name: "my-dotfiles", Provider: "local", Source: repo, Target: repo}, rule
}

func TestCopyBackCopiesEditedTarget(t *testing.T) {
	clone, _ := makeCloneWithRemote(t)
	d, rule := syncRule(clone)
	write(t, filepath.Join(clone, "dev", "scripts", "test.sh"), "old\n")
	write(t, RuleTargetPath(d, rule), "edited\n")

	changed, err := CopyBack(d, rule, false)
	if err != nil || !changed {
		t.Fatalf("CopyBack = %v, %v; want changed", changed, err)
	}
	if got, _ := os.ReadFile(
		filepath.Join(clone, "dev", "scripts", "test.sh"),
	); string(
		got,
	) != "edited\n" {
		t.Fatalf("source = %q", got)
	}
}

func TestCopyBackSameContentIsNoop(t *testing.T) {
	clone, _ := makeCloneWithRemote(t)
	d, rule := syncRule(clone)
	write(t, filepath.Join(clone, "dev", "scripts", "test.sh"), "same\n")
	write(t, RuleTargetPath(d, rule), "same\n")

	if changed, err := CopyBack(d, rule, false); err != nil || changed {
		t.Fatalf("CopyBack = %v, %v; want no change", changed, err)
	}
}

func TestCopyBackDryRunWritesNothing(t *testing.T) {
	clone, _ := makeCloneWithRemote(t)
	d, rule := syncRule(clone)
	write(t, filepath.Join(clone, "dev", "scripts", "test.sh"), "old\n")
	write(t, RuleTargetPath(d, rule), "edited\n")

	if changed, err := CopyBack(d, rule, true); err != nil || !changed {
		t.Fatalf("CopyBack dry-run = %v, %v", changed, err)
	}
	if got, _ := os.ReadFile(
		filepath.Join(clone, "dev", "scripts", "test.sh"),
	); string(
		got,
	) != "old\n" {
		t.Fatal("dry-run wrote the source")
	}
}

func TestCopyBackSymlinkAndTemplateAreNotCopied(t *testing.T) {
	clone, _ := makeCloneWithRemote(t)
	d, rule := syncRule(clone)
	link := RuleTargetPath(d, rule)
	write(t, filepath.Join(clone, "dev", "scripts", "test.sh"), "x\n")
	if err := os.MkdirAll(filepath.Dir(link), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(clone, "dev", "scripts", "test.sh"), link); err != nil {
		t.Fatal(err)
	}
	if changed, err := CopyBack(d, rule, false); err != nil || changed {
		t.Fatalf("symlink CopyBack = %v, %v", changed, err)
	}

	tpl := &Rule{Source: "dev/scripts/test.sh", Target: link, Type: "copy", Template: true}
	if _, err := CopyBack(d, tpl, false); err != ErrTemplateRule {
		t.Fatalf("template err = %v, want ErrTemplateRule", err)
	}
}

func TestCommitDotfileGeneratesMessageAndPushes(t *testing.T) {
	clone, remote := makeCloneWithRemote(t)
	write(t, filepath.Join(clone, "dev", "scripts", "hello"), "edited\n")
	write(t, filepath.Join(clone, "dev", "new.sh"), "new\n")
	d := &Dotfile{Name: "my-dotfiles", Provider: "local", Source: clone, Target: clone}

	status, err := CommitDotfile(d, CommitOptions{Push: true})
	if err != nil {
		t.Fatalf("CommitDotfile: %v", err)
	}
	if status != CommitPushed {
		t.Fatalf("status = %q", status)
	}
	msg := gitOut(t, remote, "log", "-1", "--format=%B", "main")
	want := "envkit commit\n\nA dev/new.sh\nM dev/scripts/hello"
	if msg != want {
		t.Fatalf("commit message:\n%q\nwant:\n%q", msg, want)
	}
}

func TestCommitDotfileNothingToCommit(t *testing.T) {
	clone, remote := makeCloneWithRemote(t)
	before := gitOut(t, remote, "rev-parse", "main")
	status, err := CommitDotfile(
		&Dotfile{Name: "my-dotfiles", Provider: "local", Source: clone, Target: clone},
		CommitOptions{Push: true},
	)
	if err != nil || status != CommitNothing {
		t.Fatalf("status = %q, %v", status, err)
	}
	if after := gitOut(t, remote, "rev-parse", "main"); after != before {
		t.Fatal("remote changed")
	}
}

func TestCommitDotfileRequiresRepo(t *testing.T) {
	if _, err := CommitDotfile(
		&Dotfile{Name: "my-dotfiles", Provider: "local", Source: t.TempDir(), Target: t.TempDir()},
		CommitOptions{},
	); err == nil ||
		!strings.Contains(err.Error(), "not a git repository") {
		t.Fatalf("err = %v", err)
	}
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
}
