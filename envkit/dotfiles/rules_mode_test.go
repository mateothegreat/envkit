package dotfiles

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/mateothegreat/envkit/envkit"
)

func modeOf(t *testing.T, path string) os.FileMode {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.Mode().Perm()
}

func TestInstallRulesAppliesModeToExistingCopyTarget(t *testing.T) {
	repo := setupRepo(t)
	dst := filepath.Join(t.TempDir(), "test.sh")
	if err := os.WriteFile(dst, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	d := dotfileWith(repo, &envkit.Rule{Source: "dev/scripts/test.sh", Target: dst, Mode: 0o755})

	results, err := NewManager(false, false).InstallRules(context.Background(), d, "dev")
	if err != nil {
		t.Fatalf("InstallRules: %v", err)
	}
	if results[0].Status != RuleSkipped {
		t.Fatalf("status = %q, want skipped", results[0].Status)
	}
	if got := modeOf(t, dst); got != 0o755 {
		t.Fatalf("mode = %o, want 755", got)
	}
	if b, _ := os.ReadFile(dst); string(b) != "old" {
		t.Fatalf("content changed: %q", b)
	}
}

func TestInstallRulesModeDryRunLeavesExistingTarget(t *testing.T) {
	repo := setupRepo(t)
	dst := filepath.Join(t.TempDir(), "test.sh")
	if err := os.WriteFile(dst, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	d := dotfileWith(repo, &envkit.Rule{Source: "dev/scripts/test.sh", Target: dst, Mode: 0o755})

	if _, err := NewManager(true, false).InstallRules(context.Background(), d, "dev"); err != nil {
		t.Fatalf("InstallRules: %v", err)
	}
	if got := modeOf(t, dst); got != 0o600 {
		t.Fatalf("dry-run changed mode to %o", got)
	}
}

func TestInstallRulesNeverChmodsExistingSymlink(t *testing.T) {
	repo := setupRepo(t)
	src := filepath.Join(repo, "dev", "scripts", "hello")
	if err := os.Chmod(src, 0o644); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(t.TempDir(), "hello")
	if err := os.Symlink(src, dst); err != nil {
		t.Fatal(err)
	}
	d := dotfileWith(repo, &envkit.Rule{Source: "dev/scripts/hello", Target: dst, Mode: 0o755})

	if _, err := NewManager(false, false).InstallRules(context.Background(), d, "dev"); err != nil {
		t.Fatalf("InstallRules: %v", err)
	}
	if got := modeOf(t, src); got != 0o644 {
		t.Fatalf("repo source chmodded to %o through symlink", got)
	}
}
