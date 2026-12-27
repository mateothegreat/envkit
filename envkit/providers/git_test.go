package providers

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/mateothegreat/envkit/envkit"
	"github.com/mateothegreat/envkit/envkit/packages"
)

type recordRunner struct {
	calls []string
	dirs  []string
}

func (r *recordRunner) Run(_ context.Context, name string, args ...string) (string, error) {
	return r.RunInDir(context.Background(), "", name, args...)
}

func (r *recordRunner) RunInDir(
	_ context.Context,
	dir, name string,
	args ...string,
) (string, error) {
	r.calls = append(r.calls, strings.TrimSpace(name+" "+strings.Join(args, " ")))
	r.dirs = append(r.dirs, dir)
	return "", nil
}

func TestGitCheckURL(t *testing.T) {
	valid := []string{
		"https://github.com/Aloxaf/fzf-tab.git",
		"https://github.com/Aloxaf/fzf-tab",
		"git@github.com:Aloxaf/fzf-tab.git",
		"ssh://git@github.com/Aloxaf/fzf-tab.git",
		"git://example.com/repo.git",
	}
	for _, u := range valid {
		if err := (GitProvider{}).CheckURL(packages.Package{Name: "fzf-tab", URL: u}); err != nil {
			t.Errorf("CheckURL(%q) unexpected error: %v", u, err)
		}
	}
	for _, u := range []string{"", "Aloxaf/fzf-tab", "ftp://example.com/repo"} {
		if err := (GitProvider{}).CheckURL(packages.Package{Name: "fzf-tab", URL: u}); err == nil {
			t.Errorf("CheckURL(%q) expected error", u)
		}
	}
}

func TestGitInstallUpgradeStatusUninstallSaved(t *testing.T) {
	dest := filepath.Join(t.TempDir(), "fzf-tab")
	r := &recordRunner{}
	m := &envkit.Manager{Runner: r}
	p := packages.Package{
		Name:     "fzf-tab",
		Provider: "git",
		URL:      "https://github.com/Aloxaf/fzf-tab.git",
		Version:  "latest",
		Target:   dest,
		Save:     true,
	}
	prov := GitProvider{}

	if err := prov.Install(context.Background(), m, p); err != nil {
		t.Fatal(err)
	}
	want := []string{"git clone https://github.com/Aloxaf/fzf-tab.git " + dest}
	if !reflect.DeepEqual(r.calls, want) {
		t.Fatalf("install calls = %v, want %v", r.calls, want)
	}

	// Pinned version passes --branch.
	r.calls = nil
	pinned := p
	pinned.Version = "v1.1.2"
	if err := prov.Install(context.Background(), m, pinned); err != nil {
		t.Fatal(err)
	}
	want = []string{"git clone --branch v1.1.2 https://github.com/Aloxaf/fzf-tab.git " + dest}
	if !reflect.DeepEqual(r.calls, want) {
		t.Fatalf("pinned install calls = %v, want %v", r.calls, want)
	}

	// Upgrade runs git pull --ff-only for latest.
	r.calls = nil
	if err := prov.Upgrade(context.Background(), m, p); err != nil {
		t.Fatal(err)
	}
	want = []string{"git -C " + dest + " pull --ff-only"}
	if !reflect.DeepEqual(r.calls, want) {
		t.Fatalf("upgrade calls = %v, want %v", r.calls, want)
	}

	// Status & Uninstall safety check.
	if ok, err := prov.Status(context.Background(), m, p); err != nil || ok {
		t.Fatalf("missing repo status = (%v, %v), want (false, nil)", ok, err)
	}
	// Non-git directory must NOT be deleted.
	if err := os.MkdirAll(dest, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := prov.Uninstall(context.Background(), m, p); err == nil {
		t.Fatal("uninstall should refuse non-git directory")
	}
	// Once .git exists, Status is true and Uninstall removes dest.
	if err := os.MkdirAll(filepath.Join(dest, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if ok, err := prov.Status(context.Background(), m, p); err != nil || !ok {
		t.Fatalf("present repo status = (%v, %v), want (true, nil)", ok, err)
	}
	if err := prov.Uninstall(context.Background(), m, p); err != nil {
		t.Fatalf("uninstall: %v", err)
	}
	if ok, err := prov.Status(context.Background(), m, p); err != nil || ok {
		t.Fatalf("post-uninstall status = (%v, %v), want (false, nil)", ok, err)
	}
}

func TestGitTempCheckoutRunsCommandsInRepoAndCleansUp(t *testing.T) {
	r := &recordRunner{}
	m := &envkit.Manager{
		Runner:    r,
		Providers: All(),
		LookPath:  func(string) (string, error) { return "", os.ErrNotExist },
	}
	p := packages.Package{
		Name:       "goto",
		Executable: "goto",
		Provider:   "git",
		URL:        "https://github.com/iridakos/goto.git",
		Target:     "/usr/local/bin",
		Commands:   []string{"./install"},
		// Save is false (default): clone must go to temp dir, NOT /usr/local/bin.
	}
	if err := m.Install(context.Background(), []packages.Package{p}); err != nil {
		t.Fatal(err)
	}
	if len(r.calls) != 2 {
		t.Fatalf("expected 2 calls (git clone + ./install once), got %d: %v", len(r.calls), r.calls)
	}
	cloneFields := strings.Fields(r.calls[0])
	if len(cloneFields) != 4 || cloneFields[0] != "git" || cloneFields[1] != "clone" ||
		cloneFields[2] != p.URL {
		t.Fatalf("unexpected clone call: %v", r.calls[0])
	}
	clonedDest := cloneFields[3]
	if clonedDest == "/usr/local/bin" ||
		!strings.HasSuffix(clonedDest, string(filepath.Separator)+"goto") {
		t.Fatalf("expected temporary checkout path ending in /goto, got %q", clonedDest)
	}
	if r.calls[1] != "sh -c ./install" {
		t.Fatalf("expected post-install command call, got %q", r.calls[1])
	}
	if r.dirs[1] != clonedDest {
		t.Fatalf("expected ./install to run inside %q, ran in %q", clonedDest, r.dirs[1])
	}
	// Parent temp directory must be removed after Install returns.
	if _, err := os.Stat(filepath.Dir(clonedDest)); !os.IsNotExist(err) {
		t.Fatalf("expected temp checkout dir %s to be cleaned up", filepath.Dir(clonedDest))
	}
}

func TestGitTempCheckoutSudoRunsSudoCommands(t *testing.T) {
	r := &recordRunner{}
	m := &envkit.Manager{
		Runner:    r,
		Providers: All(),
		LookPath:  func(string) (string, error) { return "", os.ErrNotExist },
	}
	p := packages.Package{
		Name:       "goto",
		Executable: "goto",
		Provider:   "git",
		URL:        "https://github.com/iridakos/goto.git",
		Commands:   []string{"./install"},
		Sudo:       true,
	}
	if err := m.Install(context.Background(), []packages.Package{p}); err != nil {
		t.Fatal(err)
	}
	if len(r.calls) != 2 {
		t.Fatalf("expected 2 calls, got %v", r.calls)
	}
	if !strings.HasPrefix(r.calls[0], "git clone ") {
		t.Fatalf("expected non-sudo git clone, got %q", r.calls[0])
	}
	if r.calls[1] != "sudo sh -c ./install" {
		t.Fatalf("expected sudo sh -c ./install, got %q", r.calls[1])
	}
	clonedDest := strings.Fields(r.calls[0])[3]
	if r.dirs[1] != clonedDest {
		t.Fatalf("expected sudo command in %q, got %q", clonedDest, r.dirs[1])
	}
}
