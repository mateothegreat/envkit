package dotfiles

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	dfpkg "github.com/mateothegreat/envkit/envkit/dotfiles"
)

// End to end: an installed copy target edited by the user is copied to the
// repository, committed with the generated message, and pushed.
func TestSyncCopiesCommitsAndPushes(t *testing.T) {
	clone, remote := cloneWithRemote(t)
	write(t, filepath.Join(clone, "dev", "scripts", "test.sh"), "echo test\n")
	demo := filepath.Join(t.TempDir(), "demo")
	target := filepath.Join(demo, "test.sh")
	write(t, target, "echo test\n")

	d := &dfpkg.Dotfile{
		Name: "my-dotfiles", Provider: "local", Source: clone, Target: clone,
		Profiles: map[string]*dfpkg.Profile{"dev": {Rules: []*dfpkg.Rule{
			{Source: "dev/scripts/test.sh", Target: target, Type: "copy"},
		}}},
	}
	entries := installedEntries([]*dfpkg.Dotfile{d})
	if len(entries) != 1 {
		t.Fatalf("entries = %d, want 1", len(entries))
	}

	var buf syncBuffer
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- watchSync(ctx, newPrinter(&buf), entries, syncMode{commit: true, push: true})
	}()
	eventually(t, "watch to start", func() bool { return strings.Contains(buf.String(), "sync enabled") })

	write(t, target, "echo edited\n")
	eventually(t, "the commit to reach the remote", func() bool {
		return git(t, remote, "log", "-1", "--format=%s", "main") == "envkit commit"
	})
	cancel()
	<-done

	if got := git(t, remote, "show", "main:dev/scripts/test.sh"); got != "echo edited" {
		t.Fatalf("remote file = %q", got)
	}
	if got := git(t, remote, "log", "-1", "--format=%B", "main"); !strings.Contains(got, "A dev/scripts/test.sh") {
		t.Fatalf("commit body lacks the change list:\n%s", got)
	}
}

func TestSyncDryRunWritesNothing(t *testing.T) {
	clone, _ := cloneWithRemote(t)
	write(t, filepath.Join(clone, "dev", "scripts", "test.sh"), "echo test\n")
	target := filepath.Join(t.TempDir(), "test.sh")
	write(t, target, "echo edited\n")
	d := &dfpkg.Dotfile{Name: "r", Provider: "local", Source: clone, Target: clone,
		Profiles: map[string]*dfpkg.Profile{"dev": {Rules: []*dfpkg.Rule{
			{Source: "dev/scripts/test.sh", Target: target, Type: "copy"},
		}}}}

	var buf bytes.Buffer
	handleSyncBatch(newPrinter(&buf), installedEntries([]*dfpkg.Dotfile{d}), []string{target},
		syncMode{commit: true, dryRun: true})
	if got, _ := os.ReadFile(filepath.Join(clone, "dev", "scripts", "test.sh")); string(got) != "echo test\n" {
		t.Fatal("dry-run changed the repository")
	}
	if !strings.Contains(buf.String(), "[dry-run] copy") {
		t.Fatalf("output:\n%s", buf.String())
	}
}

func TestSyncFlagValidation(t *testing.T) {
	cmd := newSyncCmd(&Options{Config: &dfpkg.Config{}})
	cmd.SetArgs([]string{"--push"})
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), "--push requires --commit") {
		t.Fatalf("err = %v", err)
	}
}
