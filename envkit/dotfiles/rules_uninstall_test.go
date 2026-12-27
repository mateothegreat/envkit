package dotfiles

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/mateothegreat/envkit/envkit"
)

func TestUninstallRulesRemovesInstalledLinkAndCopy(t *testing.T) {
	repo := setupRepo(t)
	home := t.TempDir()
	linkDst := filepath.Join(home, "sub", "hello-link")
	copyDst := filepath.Join(home, "sub", "test.sh")
	d := dotfileWith(repo,
		&envkit.Rule{Source: "dev/scripts/hello", Target: linkDst, Type: "link"},
		&envkit.Rule{Source: "dev/scripts/test.sh", Target: copyDst},
	)
	mgr := NewManager(false, false)
	if _, err := mgr.InstallRules(context.Background(), d, "dev"); err != nil {
		t.Fatalf("InstallRules: %v", err)
	}

	results, err := mgr.UninstallRules(context.Background(), d, "dev")
	if err != nil {
		t.Fatalf("UninstallRules: %v", err)
	}
	for _, r := range results {
		if r.Status != RuleRemoved {
			t.Errorf("rule %s status = %q, want removed", r.Target, r.Status)
		}
	}
	for _, p := range []string{linkDst, copyDst} {
		if PathExists(p) || IsSymlink(p) {
			t.Errorf("%s still exists after uninstall", p)
		}
	}
	// install created home/sub; it is empty now and should be pruned.
	if PathExists(filepath.Join(home, "sub")) {
		t.Error("empty directory created by install was not pruned")
	}
}

func TestUninstallRulesLeavesUnrelatedLinkTargetAlone(t *testing.T) {
	repo := setupRepo(t)
	home := t.TempDir()
	dst := filepath.Join(home, "hello")
	if err := os.WriteFile(dst, []byte("user file"), 0644); err != nil {
		t.Fatal(err)
	}
	d := dotfileWith(repo, &envkit.Rule{Source: "dev/scripts/hello", Target: dst, Type: "link"})

	results, err := NewManager(false, false).UninstallRules(context.Background(), d, "dev")
	if err != nil {
		t.Fatalf("UninstallRules: %v", err)
	}
	if results[0].Status != RuleSkipped {
		t.Fatalf("status = %q, want skipped", results[0].Status)
	}
	if b, _ := os.ReadFile(dst); string(b) != "user file" {
		t.Fatalf("user file was modified: %q", b)
	}
}

func TestUninstallRulesRestoresBackup(t *testing.T) {
	repo := setupRepo(t)
	home := t.TempDir()
	dst := filepath.Join(home, "test.sh")
	if err := os.WriteFile(dst, []byte("original"), 0644); err != nil {
		t.Fatal(err)
	}
	d := dotfileWith(repo, &envkit.Rule{Source: "dev/scripts/test.sh", Target: dst, Backup: true})
	mgr := NewManager(false, false)
	if _, err := mgr.InstallRules(context.Background(), d, "dev"); err != nil {
		t.Fatalf("InstallRules: %v", err)
	}
	if _, err := mgr.UninstallRules(context.Background(), d, "dev"); err != nil {
		t.Fatalf("UninstallRules: %v", err)
	}
	if b, _ := os.ReadFile(dst); string(b) != "original" {
		t.Fatalf("backup not restored, got %q", b)
	}
	if PathExists(dst + ".bak") {
		t.Fatal(".bak still present after restore")
	}
}

func TestUninstallRulesDryRunWritesNothing(t *testing.T) {
	repo := setupRepo(t)
	home := t.TempDir()
	dst := filepath.Join(home, "test.sh")
	d := dotfileWith(repo, &envkit.Rule{Source: "dev/scripts/test.sh", Target: dst})
	if _, err := NewManager(false, false).InstallRules(context.Background(), d, "dev"); err != nil {
		t.Fatalf("InstallRules: %v", err)
	}

	results, err := NewManager(true, false).UninstallRules(context.Background(), d, "dev")
	if err != nil {
		t.Fatalf("UninstallRules: %v", err)
	}
	if results[0].Status != RuleDryRun || !PathExists(dst) {
		t.Fatalf("dry-run removed target: status=%q exists=%v", results[0].Status, PathExists(dst))
	}
}

func TestUninstallRulesUnknownProfile(t *testing.T) {
	d := dotfileWith(setupRepo(t))
	if _, err := NewManager(false, false).UninstallRules(context.Background(), d, "nope"); err == nil {
		t.Fatal("expected error for unknown profile")
	}
}
