package dotfiles

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/mateothegreat/envkit/envkit"
)

// setupRepo creates a dotfiles repo with dev/scripts/{test.sh,hello} and
// returns its path.
func setupRepo(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	dir := filepath.Join(repo, "dev", "scripts")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "test.sh"), []byte("echo test\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "hello"), []byte("echo hello\n"), 0644); err != nil {
		t.Fatal(err)
	}
	return repo
}

func dotfileWith(repo string, rules ...*envkit.Rule) *envkit.Dotfile {
	return &envkit.Dotfile{
		Name:   "repo",
		Target: repo,
		Profiles: map[string]*envkit.Profile{
			"dev": {Rules: rules},
		},
	}
}

func TestInstallRulesCopyWithMode(t *testing.T) {
	repo := setupRepo(t)
	home := t.TempDir()
	dst := filepath.Join(home, "demo", "test.sh")

	d := dotfileWith(repo, &envkit.Rule{
		Source: "dev/scripts/test.sh",
		Target: dst,
		Type:   "copy",
		Mode:   0755,
	})

	results, err := NewManager(false, false).InstallRules(context.Background(), d, "dev")
	if err != nil {
		t.Fatalf("InstallRules: %v", err)
	}
	if len(results) != 1 || results[0].Status != RuleInstalled {
		t.Fatalf("results = %+v, want one installed rule", results)
	}
	info, err := os.Lstat(dst)
	if err != nil {
		t.Fatalf("target missing: %v", err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		t.Fatal("type copy produced a symlink")
	}
	if info.Mode().Perm() != 0755 {
		t.Fatalf("mode = %o, want 0755", info.Mode().Perm())
	}
}

func TestInstallRulesTypeLinkOverridesLinkFlag(t *testing.T) {
	repo := setupRepo(t)
	dst := filepath.Join(t.TempDir(), "hello")

	d := dotfileWith(repo, &envkit.Rule{
		Source: "dev/scripts/hello",
		Target: dst,
		Type:   "link",
	})

	if _, err := NewManager(false, false).InstallRules(context.Background(), d, "dev"); err != nil {
		t.Fatalf("InstallRules: %v", err)
	}
	info, err := os.Lstat(dst)
	if err != nil {
		t.Fatalf("target missing: %v", err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		t.Fatal("type link did not create a symlink")
	}
}

func TestInstallRulesIntoExistingDirectory(t *testing.T) {
	repo := setupRepo(t)
	dir := filepath.Join(t.TempDir(), "dev")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}

	d := dotfileWith(repo, &envkit.Rule{
		Source: "dev/scripts/hello",
		Target: dir,
		Type:   "link",
	})

	results, err := NewManager(false, false).InstallRules(context.Background(), d, "dev")
	if err != nil {
		t.Fatalf("InstallRules: %v", err)
	}
	want := filepath.Join(dir, "hello")
	if results[0].Target != want {
		t.Fatalf("target = %s, want %s", results[0].Target, want)
	}
	if _, err := os.Lstat(want); err != nil {
		t.Fatalf("expected %s: %v", want, err)
	}
}

func TestInstallRulesSkipsExistingTarget(t *testing.T) {
	repo := setupRepo(t)
	dst := filepath.Join(t.TempDir(), "test.sh")
	if err := os.WriteFile(dst, []byte("mine"), 0644); err != nil {
		t.Fatal(err)
	}

	d := dotfileWith(repo, &envkit.Rule{Source: "dev/scripts/test.sh", Target: dst})
	results, err := NewManager(false, false).InstallRules(context.Background(), d, "dev")
	if err != nil {
		t.Fatalf("InstallRules: %v", err)
	}
	if results[0].Status != RuleSkipped {
		t.Fatalf("status = %s, want skipped", results[0].Status)
	}
	got, _ := os.ReadFile(dst)
	if string(got) != "mine" {
		t.Fatal("existing target was overwritten without backup")
	}
}

func TestInstallRulesBackupReplacesTarget(t *testing.T) {
	repo := setupRepo(t)
	dst := filepath.Join(t.TempDir(), "test.sh")
	if err := os.WriteFile(dst, []byte("mine"), 0644); err != nil {
		t.Fatal(err)
	}

	d := dotfileWith(repo, &envkit.Rule{Source: "dev/scripts/test.sh", Target: dst, Backup: true})
	if _, err := NewManager(false, false).InstallRules(context.Background(), d, "dev"); err != nil {
		t.Fatalf("InstallRules: %v", err)
	}
	if _, err := os.Stat(dst + ".bak"); err != nil {
		t.Fatalf("backup missing: %v", err)
	}
}

func TestInstallRulesDryRunWritesNothing(t *testing.T) {
	repo := setupRepo(t)
	dst := filepath.Join(t.TempDir(), "test.sh")

	d := dotfileWith(repo, &envkit.Rule{Source: "dev/scripts/test.sh", Target: dst})
	results, err := NewManager(true, false).InstallRules(context.Background(), d, "dev")
	if err != nil {
		t.Fatalf("InstallRules: %v", err)
	}
	if results[0].Status != RuleDryRun {
		t.Fatalf("status = %s, want dry-run", results[0].Status)
	}
	if _, err := os.Lstat(dst); !os.IsNotExist(err) {
		t.Fatal("dry-run created the target")
	}
}

func TestInstallRulesMissingSourceReportsError(t *testing.T) {
	repo := setupRepo(t)
	d := dotfileWith(repo, &envkit.Rule{
		Source: "scripts/dev/test.sh",
		Target: filepath.Join(t.TempDir(), "x"),
	})
	results, err := NewManager(false, false).InstallRules(context.Background(), d, "dev")
	if err == nil {
		t.Fatal("expected error for missing source")
	}
	if results[0].Reason != "source not found" {
		t.Fatalf("reason = %q", results[0].Reason)
	}
}

func TestInstallRulesUnknownProfile(t *testing.T) {
	repo := setupRepo(t)
	d := dotfileWith(repo)
	if _, err := NewManager(false, false).InstallRules(context.Background(), d, "prod"); err == nil {
		t.Fatal("expected error for unknown profile")
	}
}

func TestInstallRulesRunsCommands(t *testing.T) {
	repo := setupRepo(t)
	marker := filepath.Join(t.TempDir(), "marker")
	d := dotfileWith(repo, &envkit.Rule{
		Source:   "dev/scripts/test.sh",
		Target:   filepath.Join(t.TempDir(), "test.sh"),
		Commands: []string{"touch " + marker},
	})
	if _, err := NewManager(false, false).InstallRules(context.Background(), d, "dev"); err != nil {
		t.Fatalf("InstallRules: %v", err)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("rule command did not run: %v", err)
	}
}

func TestValidateRuleType(t *testing.T) {
	cfg := func(typ string) *Config {
		return &Config{Dotfiles: []*envkit.Dotfile{{
			Name:   "repo",
			Source: "/tmp/repo",
			Target: "/tmp/repo",
			Profiles: map[string]*envkit.Profile{
				"dev": {Rules: []*envkit.Rule{{Source: "a", Target: "b", Type: typ}}},
			},
		}}}
	}
	for _, ok := range []string{"", "copy", "link"} {
		if err := cfg(ok).Validate(); err != nil {
			t.Errorf("type %q: unexpected error: %v", ok, err)
		}
	}
	if err := cfg("symlink").Validate(); err == nil {
		t.Error("type \"symlink\": expected validation error")
	}
}
