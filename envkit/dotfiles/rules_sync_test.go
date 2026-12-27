package dotfiles

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/mateothegreat/envkit/envkit"
)

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(data)
}

func mustWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
}

// InstallRules skips an existing copy target, so it cannot propagate a source
// change. This is why a watch re-install printed "target already exists".
func TestInstallRulesDoesNotPropagateSourceChange(t *testing.T) {
	repo := setupRepo(t)
	dst := filepath.Join(t.TempDir(), "test.sh")
	d := dotfileWith(repo, &envkit.Rule{Source: "dev/scripts/test.sh", Target: dst, Type: "copy"})
	mgr := NewManager(false, false)

	if _, err := mgr.InstallRules(context.Background(), d, "dev"); err != nil {
		t.Fatalf("InstallRules: %v", err)
	}
	mustWrite(t, filepath.Join(repo, "dev", "scripts", "test.sh"), "echo changed\n")

	results, err := mgr.InstallRules(context.Background(), d, "dev")
	if err != nil {
		t.Fatalf("InstallRules: %v", err)
	}
	if results[0].Status != RuleSkipped {
		t.Fatalf("status = %s, want skipped", results[0].Status)
	}
	if got := readFile(t, dst); got != "echo test\n" {
		t.Fatalf("target = %q, want the old content", got)
	}
}

func TestSyncRuleOverwritesCopyTarget(t *testing.T) {
	repo := setupRepo(t)
	dst := filepath.Join(t.TempDir(), "test.sh")
	marker := filepath.Join(t.TempDir(), "marker")
	rule := &envkit.Rule{
		Source:   "dev/scripts/test.sh",
		Target:   dst,
		Type:     "copy",
		Mode:     0755,
		Commands: []string{"echo run >> " + marker},
	}
	d := dotfileWith(repo, rule)
	mgr := NewManager(false, false)

	if _, err := mgr.InstallRules(context.Background(), d, "dev"); err != nil {
		t.Fatalf("InstallRules: %v", err)
	}
	mustWrite(t, filepath.Join(repo, "dev", "scripts", "test.sh"), "echo changed\n")

	res, err := mgr.SyncRule(context.Background(), d, rule)
	if err != nil {
		t.Fatalf("SyncRule: %v", err)
	}
	if res.Status != RuleInstalled {
		t.Fatalf("status = %s (%s), want installed", res.Status, res.Reason)
	}
	if got := readFile(t, dst); got != "echo changed\n" {
		t.Fatalf("target = %q, want the new source content", got)
	}
	info, err := os.Stat(dst)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0755 {
		t.Fatalf("mode = %o, want 0755", info.Mode().Perm())
	}
	if got := readFile(t, marker); got != "run\nrun\n" {
		t.Fatalf("commands ran %q, want once per install and sync", got)
	}
}

func TestSyncRuleInstallsMissingTarget(t *testing.T) {
	repo := setupRepo(t)
	dst := filepath.Join(t.TempDir(), "new", "test.sh")
	rule := &envkit.Rule{Source: "dev/scripts/test.sh", Target: dst, Type: "copy"}
	d := dotfileWith(repo, rule)

	res, err := NewManager(false, false).SyncRule(context.Background(), d, rule)
	if err != nil {
		t.Fatalf("SyncRule: %v", err)
	}
	if res.Status != RuleInstalled {
		t.Fatalf("status = %s, want installed", res.Status)
	}
	if got := readFile(t, dst); got != "echo test\n" {
		t.Fatalf("target = %q", got)
	}
}

func TestSyncRuleRendersTemplate(t *testing.T) {
	repo := setupRepo(t)
	src := filepath.Join(repo, "dev", "scripts", "hello.tmpl")
	mustWrite(t, src, "hello {{.name}}\n")
	dst := filepath.Join(t.TempDir(), "hello.out")
	rule := &envkit.Rule{
		Source:   "dev/scripts/hello.tmpl",
		Target:   dst,
		Type:     "copy",
		Template: true,
		Vars:     map[string]any{"name": "dev"},
	}
	d := dotfileWith(repo, rule)
	mgr := NewManager(false, false)

	if _, err := mgr.InstallRules(context.Background(), d, "dev"); err != nil {
		t.Fatalf("InstallRules: %v", err)
	}
	mustWrite(t, src, "goodbye {{.name}}\n")

	if _, err := mgr.SyncRule(context.Background(), d, rule); err != nil {
		t.Fatalf("SyncRule: %v", err)
	}
	if got := readFile(t, dst); got != "goodbye dev\n" {
		t.Fatalf("target = %q, want re-rendered template", got)
	}
}

// A link target already shows the new content, so sync only runs the commands.
func TestSyncRuleLinkRunsCommandsOnly(t *testing.T) {
	repo := setupRepo(t)
	dir := filepath.Join(t.TempDir(), "dev")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(t.TempDir(), "marker")
	rule := &envkit.Rule{
		Source:   "dev/scripts/hello",
		Target:   dir, // existing directory: the link is created inside it
		Type:     "link",
		Commands: []string{"echo run >> " + marker},
	}
	d := dotfileWith(repo, rule)
	mgr := NewManager(false, false)

	if _, err := mgr.InstallRules(context.Background(), d, "dev"); err != nil {
		t.Fatalf("InstallRules: %v", err)
	}
	src := filepath.Join(repo, "dev", "scripts", "hello")
	mustWrite(t, src, "echo changed\n")

	res, err := mgr.SyncRule(context.Background(), d, rule)
	if err != nil {
		t.Fatalf("SyncRule: %v", err)
	}
	link := filepath.Join(dir, "hello")
	if res.Status != RuleInstalled || res.Target != link {
		t.Fatalf("result = %+v, want installed at %s", res, link)
	}
	if !IsSymlink(link) {
		t.Fatal("link target is no longer a symlink")
	}
	if got := readFile(t, link); got != "echo changed\n" {
		t.Fatalf("link content = %q", got)
	}
	if got := readFile(t, marker); got != "run\nrun\n" {
		t.Fatalf("commands ran %q, want once per install and sync", got)
	}
}

// A real file at a link rule's target was not created by envkit.
func TestSyncRuleLinkLeavesForeignFileAlone(t *testing.T) {
	repo := setupRepo(t)
	dst := filepath.Join(t.TempDir(), "hello")
	mustWrite(t, dst, "mine")
	marker := filepath.Join(t.TempDir(), "marker")
	rule := &envkit.Rule{
		Source:   "dev/scripts/hello",
		Target:   dst,
		Type:     "link",
		Commands: []string{"touch " + marker},
	}
	d := dotfileWith(repo, rule)

	res, err := NewManager(false, false).SyncRule(context.Background(), d, rule)
	if err != nil {
		t.Fatalf("SyncRule: %v", err)
	}
	if res.Status != RuleSkipped {
		t.Fatalf("status = %s, want skipped", res.Status)
	}
	if got := readFile(t, dst); got != "mine" {
		t.Fatalf("foreign file changed to %q", got)
	}
	if PathExists(marker) {
		t.Fatal("commands ran for a skipped rule")
	}
}

// Copying through a symlink at the target would overwrite the file it points
// to, which can be the source itself.
func TestSyncRuleCopyLeavesSymlinkTargetAlone(t *testing.T) {
	repo := setupRepo(t)
	other := filepath.Join(t.TempDir(), "other")
	mustWrite(t, other, "other")
	dst := filepath.Join(t.TempDir(), "test.sh")
	if err := os.Symlink(other, dst); err != nil {
		t.Fatal(err)
	}
	rule := &envkit.Rule{Source: "dev/scripts/test.sh", Target: dst, Type: "copy", Mode: 0755}
	d := dotfileWith(repo, rule)

	res, err := NewManager(false, false).SyncRule(context.Background(), d, rule)
	if err != nil {
		t.Fatalf("SyncRule: %v", err)
	}
	if res.Status != RuleSkipped {
		t.Fatalf("status = %s, want skipped", res.Status)
	}
	if got := readFile(t, other); got != "other" {
		t.Fatalf("symlink destination changed to %q", got)
	}
}

func TestSyncRuleDoesNotReplaceBackup(t *testing.T) {
	repo := setupRepo(t)
	dst := filepath.Join(t.TempDir(), "test.sh")
	mustWrite(t, dst, "mine")
	rule := &envkit.Rule{Source: "dev/scripts/test.sh", Target: dst, Type: "copy", Backup: true}
	d := dotfileWith(repo, rule)
	mgr := NewManager(false, false)

	if _, err := mgr.InstallRules(context.Background(), d, "dev"); err != nil {
		t.Fatalf("InstallRules: %v", err)
	}
	mustWrite(t, filepath.Join(repo, "dev", "scripts", "test.sh"), "echo changed\n")
	if _, err := mgr.SyncRule(context.Background(), d, rule); err != nil {
		t.Fatalf("SyncRule: %v", err)
	}

	if got := readFile(t, dst); got != "echo changed\n" {
		t.Fatalf("target = %q", got)
	}
	if got := readFile(t, dst+".bak"); got != "mine" {
		t.Fatalf("backup = %q, want the user's original file", got)
	}
}

func TestSyncRuleDirectorySourceIsNotNested(t *testing.T) {
	repo := setupRepo(t)
	dst := filepath.Join(t.TempDir(), "scripts")
	rule := &envkit.Rule{Source: "dev/scripts", Target: dst, Type: "copy"}
	d := dotfileWith(repo, rule)
	mgr := NewManager(false, false)

	if _, err := mgr.InstallRules(context.Background(), d, "dev"); err != nil {
		t.Fatalf("InstallRules: %v", err)
	}
	mustWrite(t, filepath.Join(repo, "dev", "scripts", "hello"), "echo changed\n")

	res, err := mgr.SyncRule(context.Background(), d, rule)
	if err != nil {
		t.Fatalf("SyncRule: %v", err)
	}
	if res.Target != dst {
		t.Fatalf("target = %s, want %s", res.Target, dst)
	}
	if got := readFile(t, filepath.Join(dst, "hello")); got != "echo changed\n" {
		t.Fatalf("copied file = %q", got)
	}
	if PathExists(filepath.Join(dst, "scripts")) {
		t.Fatal("directory source was nested inside its own target")
	}
}

func TestSyncRuleDryRunWritesNothing(t *testing.T) {
	repo := setupRepo(t)
	dst := filepath.Join(t.TempDir(), "test.sh")
	mustWrite(t, dst, "old")
	rule := &envkit.Rule{Source: "dev/scripts/test.sh", Target: dst, Type: "copy"}
	d := dotfileWith(repo, rule)

	res, err := NewManager(true, false).SyncRule(context.Background(), d, rule)
	if err != nil {
		t.Fatalf("SyncRule: %v", err)
	}
	if res.Status != RuleDryRun {
		t.Fatalf("status = %s, want dry-run", res.Status)
	}
	if got := readFile(t, dst); got != "old" {
		t.Fatalf("dry-run changed the target to %q", got)
	}
}

func TestSyncRuleMissingSourceReportsError(t *testing.T) {
	repo := setupRepo(t)
	rule := &envkit.Rule{Source: "dev/scripts/gone", Target: filepath.Join(t.TempDir(), "x")}
	d := dotfileWith(repo, rule)

	res, err := NewManager(false, false).SyncRule(context.Background(), d, rule)
	if err == nil {
		t.Fatal("expected error for missing source")
	}
	if res.Status != RuleSkipped || res.Reason != "source not found" {
		t.Fatalf("result = %+v", res)
	}
}
