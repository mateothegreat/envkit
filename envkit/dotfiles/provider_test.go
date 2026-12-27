package dotfiles

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/mateothegreat/envkit/envkit"
)

// makeRemoteRepo creates a git repo on branch main with dev/scripts/hello and
// returns its path, which works as a clone URL.
func makeRemoteRepo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}

	repo := t.TempDir()
	dir := filepath.Join(repo, "dev", "scripts")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "hello"), []byte("echo hello\n"), 0644); err != nil {
		t.Fatal(err)
	}

	runGit(t, repo, "init", "-b", "main")
	runGit(t, repo, "add", ".")
	runGit(t, repo, "-c", "user.name=test", "-c", "user.email=test@example.com", "commit", "-m", "init")
	return repo
}

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func gitDotfile(url, target string) *envkit.Dotfile {
	return &envkit.Dotfile{
		Name:     "repo",
		Provider: "git",
		URL:      url,
		Target:   target,
		Profiles: map[string]*envkit.Profile{
			"dev": {Rules: []*envkit.Rule{{
				Source: "dev/scripts/hello",
				Target: filepath.Join(target, "..", "installed-hello"),
			}}},
		},
	}
}

func TestEnsureSourceClonesKeepsGitDir(t *testing.T) {
	url := makeRemoteRepo(t)
	clone := filepath.Join(t.TempDir(), "dotfiles")
	d := gitDotfile(url, clone)

	cloned, err := EnsureSource(context.Background(), d, false)
	if err != nil {
		t.Fatalf("EnsureSource: %v", err)
	}
	if !cloned {
		t.Fatal("EnsureSource: cloned = false, want true")
	}
	if _, err := os.Stat(filepath.Join(clone, ".git")); err != nil {
		t.Fatalf(".git missing after clone: %v", err)
	}
	runGit(t, clone, "status")
}

func TestEnsureSourceDryRunDoesNotClone(t *testing.T) {
	url := makeRemoteRepo(t)
	clone := filepath.Join(t.TempDir(), "dotfiles")
	d := gitDotfile(url, clone)

	cloned, err := EnsureSource(context.Background(), d, true)
	if err != nil {
		t.Fatalf("EnsureSource: %v", err)
	}
	if cloned {
		t.Fatal("EnsureSource in dry-run: cloned = true, want false")
	}
	if _, err := os.Stat(clone); !os.IsNotExist(err) {
		t.Fatalf("dry-run created %s (err=%v)", clone, err)
	}
}

func TestEnsureSourceSkipsExisting(t *testing.T) {
	url := makeRemoteRepo(t)
	clone := filepath.Join(t.TempDir(), "dotfiles")
	d := gitDotfile(url, clone)

	if _, err := EnsureSource(context.Background(), d, false); err != nil {
		t.Fatalf("first EnsureSource: %v", err)
	}
	cloned, err := EnsureSource(context.Background(), d, false)
	if err != nil {
		t.Fatalf("second EnsureSource: %v", err)
	}
	if cloned {
		t.Fatal("second EnsureSource: cloned = true, want false for existing source")
	}
}

func TestInstallRulesClonesMissingGitSource(t *testing.T) {
	url := makeRemoteRepo(t)
	clone := filepath.Join(t.TempDir(), "dotfiles")
	d := gitDotfile(url, clone)

	results, err := NewManager(false, false).InstallRules(context.Background(), d, "dev")
	if err != nil {
		t.Fatalf("InstallRules: %v", err)
	}
	if len(results) != 1 || results[0].Status != RuleInstalled {
		t.Fatalf("results = %+v, want one installed rule", results)
	}
	if _, err := os.Stat(filepath.Join(clone, ".git")); err != nil {
		t.Fatalf(".git missing after install: %v", err)
	}
	got, err := os.ReadFile(d.Profiles["dev"].Rules[0].Target)
	if err != nil {
		t.Fatalf("installed file missing: %v", err)
	}
	if string(got) != "echo hello\n" {
		t.Fatalf("installed content = %q", got)
	}
}
