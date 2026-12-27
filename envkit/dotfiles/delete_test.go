package dotfiles

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mateothegreat/envkit/envkit"
)

// After uninstall, a directory still holding a user file is kept by uninstall;
// DeleteProfileDirs removes it permanently.
func TestDeleteProfileDirsRemovesTargetDirectory(t *testing.T) {
	repo := setupRepo(t)
	home := t.TempDir()
	dir := filepath.Join(home, "demo", "dev")
	d := dotfileWith(repo, &envkit.Rule{Source: "dev/scripts/test.sh", Target: filepath.Join(dir, "test.sh")})
	mgr := NewManager(false, false)
	if _, err := mgr.InstallRules(context.Background(), d, "dev"); err != nil {
		t.Fatalf("InstallRules: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "user.txt"), []byte("keep?"), 0644); err != nil {
		t.Fatal(err)
	}

	results, err := mgr.UninstallRules(context.Background(), d, "dev")
	if err != nil {
		t.Fatalf("UninstallRules: %v", err)
	}
	dirs, err := mgr.DeleteProfileDirs(results, repo)
	if err != nil {
		t.Fatalf("DeleteProfileDirs: %v", err)
	}
	if len(dirs) != 1 || dirs[0].Status != RuleRemoved || dirs[0].Dir != dir {
		t.Fatalf("dirs = %+v, want one removed %s", dirs, dir)
	}
	if PathExists(dir) {
		t.Fatal("target directory still exists")
	}
}

func TestDeleteProfileDirsDryRunDeletesNothing(t *testing.T) {
	repo := setupRepo(t)
	home := t.TempDir()
	dir := filepath.Join(home, "demo")
	d := dotfileWith(repo, &envkit.Rule{Source: "dev/scripts/test.sh", Target: filepath.Join(dir, "test.sh")})
	if _, err := NewManager(false, false).InstallRules(context.Background(), d, "dev"); err != nil {
		t.Fatalf("InstallRules: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "user.txt"), []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}

	mgr := NewManager(true, false)
	results, err := mgr.UninstallRules(context.Background(), d, "dev")
	if err != nil {
		t.Fatalf("UninstallRules: %v", err)
	}
	dirs, err := mgr.DeleteProfileDirs(results, repo)
	if err != nil {
		t.Fatalf("DeleteProfileDirs: %v", err)
	}
	if len(dirs) != 1 || dirs[0].Status != RuleDryRun {
		t.Fatalf("dirs = %+v, want one dry-run", dirs)
	}
	if !PathExists(filepath.Join(dir, "user.txt")) {
		t.Fatal("dry-run deleted the directory")
	}
}

// A link target that is a real file the user owns is skipped by uninstall, so
// its directory must survive.
func TestDeleteProfileDirsKeepsDirectoryOfSkippedRule(t *testing.T) {
	repo := setupRepo(t)
	home := t.TempDir()
	dir := filepath.Join(home, "demo")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, "hello")
	if err := os.WriteFile(dst, []byte("user file"), 0644); err != nil {
		t.Fatal(err)
	}
	d := dotfileWith(repo, &envkit.Rule{Source: "dev/scripts/hello", Target: dst, Type: "link"})

	mgr := NewManager(false, false)
	results, err := mgr.UninstallRules(context.Background(), d, "dev")
	if err != nil {
		t.Fatalf("UninstallRules: %v", err)
	}
	dirs, err := mgr.DeleteProfileDirs(results, repo)
	if err != nil {
		t.Fatalf("DeleteProfileDirs: %v", err)
	}
	if len(dirs) != 0 {
		t.Fatalf("dirs = %+v, want none for skipped rule", dirs)
	}
	if b, _ := os.ReadFile(dst); string(b) != "user file" {
		t.Fatalf("user file was modified or removed: %q", b)
	}
}

// A copy rule with a file target directly in home would make the directory
// home. It must never be deleted.
func TestDeleteProfileDirsRefusesHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	repo := setupRepo(t)
	dst := filepath.Join(home, "test.sh")
	d := dotfileWith(repo, &envkit.Rule{Source: "dev/scripts/test.sh", Target: dst})

	mgr := NewManager(false, false)
	if _, err := mgr.InstallRules(context.Background(), d, "dev"); err != nil {
		t.Fatalf("InstallRules: %v", err)
	}
	results, err := mgr.UninstallRules(context.Background(), d, "dev")
	if err != nil {
		t.Fatalf("UninstallRules: %v", err)
	}
	dirs, err := mgr.DeleteProfileDirs(results, repo)
	if err != nil {
		t.Fatalf("DeleteProfileDirs: %v", err)
	}
	if len(dirs) != 1 || dirs[0].Status != RuleSkipped {
		t.Fatalf("dirs = %+v, want one skipped", dirs)
	}
	if !PathExists(home) {
		t.Fatal("home directory was deleted")
	}
}

// A directory that contains the dotfiles repository must never be deleted.
func TestDeleteProfileDirsRefusesDirectoryContainingProtectedPath(t *testing.T) {
	outer := t.TempDir()
	repo := filepath.Join(outer, "dots")
	if err := os.MkdirAll(filepath.Join(repo, "dev", "scripts"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "dev", "scripts", "test.sh"), []byte("echo\n"), 0644); err != nil {
		t.Fatal(err)
	}
	// A removed rule whose target directory is outer, which contains repo.
	results := []RuleResult{{
		Source: filepath.Join(repo, "dev", "scripts", "test.sh"),
		Target: filepath.Join(outer, "x.sh"),
		Status: RuleRemoved,
	}}
	dirs, err := NewManager(false, false).DeleteProfileDirs(results, repo)
	if err != nil {
		t.Fatalf("DeleteProfileDirs: %v", err)
	}
	if len(dirs) != 1 || dirs[0].Status != RuleSkipped || !strings.Contains(dirs[0].Reason, "protected") {
		t.Fatalf("dirs = %+v, want protected skip", dirs)
	}
	if !PathExists(repo) {
		t.Fatal("repository was deleted")
	}
}

func TestDeleteProfileDirsKeepsDirectoryOfRestoredBackup(t *testing.T) {
	repo := setupRepo(t)
	home := t.TempDir()
	dir := filepath.Join(home, "demo")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, "test.sh")
	if err := os.WriteFile(dst, []byte("original"), 0644); err != nil {
		t.Fatal(err)
	}
	d := dotfileWith(repo, &envkit.Rule{Source: "dev/scripts/test.sh", Target: dst, Backup: true})

	mgr := NewManager(false, false)
	if _, err := mgr.InstallRules(context.Background(), d, "dev"); err != nil {
		t.Fatalf("InstallRules: %v", err)
	}
	results, err := mgr.UninstallRules(context.Background(), d, "dev")
	if err != nil {
		t.Fatalf("UninstallRules: %v", err)
	}
	dirs, err := mgr.DeleteProfileDirs(results, repo)
	if err != nil {
		t.Fatalf("DeleteProfileDirs: %v", err)
	}
	if len(dirs) != 1 || dirs[0].Status != RuleSkipped {
		t.Fatalf("dirs = %+v, want one skipped", dirs)
	}
	if b, _ := os.ReadFile(dst); string(b) != "original" {
		t.Fatalf("restored backup was deleted, got %q", b)
	}
}

func TestRemoveProfileKeepsCommentsAndOtherProfiles(t *testing.T) {
	file := filepath.Join(t.TempDir(), "dotfiles.yaml")
	src := `# top comment
dotfiles:
  - name: my-dotfiles
    target: ~/.dotfiles
    profiles:
      # dev rules
      dev:
        rules:
          - source: dev/a
            target: ~/a
      prod:
        rules:
          - source: prod/a
            target: ~/b
`
	if err := os.WriteFile(file, []byte(src), 0644); err != nil {
		t.Fatal(err)
	}

	found, err := RemoveProfile(file, "my-dotfiles", "dev")
	if err != nil || !found {
		t.Fatalf("RemoveProfile = %v, %v; want true, nil", found, err)
	}
	got, _ := os.ReadFile(file)
	s := string(got)
	if strings.Contains(s, "dev/a") {
		t.Fatalf("dev profile still present:\n%s", s)
	}
	for _, want := range []string{"# top comment", "prod/a", "profiles:"} {
		if !strings.Contains(s, want) {
			t.Errorf("output missing %q:\n%s", want, s)
		}
	}
}

func TestRemoveProfileDropsEmptyProfilesKey(t *testing.T) {
	file := filepath.Join(t.TempDir(), "dotfiles.yaml")
	src := "dotfiles:\n  - name: my-dotfiles\n    target: ~/.dotfiles\n    profiles:\n      dev:\n        rules: []\n"
	if err := os.WriteFile(file, []byte(src), 0644); err != nil {
		t.Fatal(err)
	}

	if found, err := RemoveProfile(file, "my-dotfiles", "dev"); err != nil || !found {
		t.Fatalf("RemoveProfile = %v, %v; want true, nil", found, err)
	}
	got, _ := os.ReadFile(file)
	if strings.Contains(string(got), "profiles") {
		t.Fatalf("empty profiles key kept:\n%s", got)
	}
}

func TestRemoveProfileNotFoundWritesNothing(t *testing.T) {
	file := filepath.Join(t.TempDir(), "dotfiles.yaml")
	src := "dotfiles:\n  - name: my-dotfiles\n    target: ~/.dotfiles\n"
	if err := os.WriteFile(file, []byte(src), 0644); err != nil {
		t.Fatal(err)
	}

	found, err := RemoveProfile(file, "my-dotfiles", "dev")
	if err != nil || found {
		t.Fatalf("RemoveProfile = %v, %v; want false, nil", found, err)
	}
	if got, _ := os.ReadFile(file); string(got) != src {
		t.Fatalf("file changed:\n%s", got)
	}
}
