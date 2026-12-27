package packages_test

import (
	"context"
	"errors"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mateothegreat/envkit/envkit"
	"github.com/mateothegreat/envkit/envkit/providers"
)

func writeTestFile(path, content string) error {
	return os.WriteFile(path, []byte(content), 0o644)
}

func TestValidateDependenciesAndCycles(t *testing.T) {
	// Unknown dependency fails.
	cfg := &envkit.Config{Packages: []packages.Package{
		{
			Name:         "fzf-tab",
			Provider:     "git",
			URL:          "https://github.com/Aloxaf/fzf-tab",
			Dependencies: []envkit.Dependency{{Name: "git-lfs"}},
		},
	}}
	if err := cfg.Validate(
		providers.All(),
	); err == nil ||
		!strings.Contains(err.Error(), `unknown dependency "git-lfs"`) {
		t.Fatalf("want unknown dependency error, got %v", err)
	}

	// Cycle fails.
	cycle := &envkit.Config{Packages: []packages.Package{
		{Name: "a", Provider: "brew", Dependencies: []envkit.Dependency{{Name: "b"}}},
		{Name: "b", Provider: "brew", Dependencies: []envkit.Dependency{{Name: "a"}}},
	}}
	if err := cycle.Validate(
		providers.All(),
	); err == nil ||
		!strings.Contains(err.Error(), "dependency cycle") {
		t.Fatalf("want cycle error, got %v", err)
	}

	// Valid transitive chain passes and SelectWithDeps expands in order.
	valid := &envkit.Config{Packages: []packages.Package{
		{Name: "a", Provider: "brew", Dependencies: []envkit.Dependency{{Name: "b"}}},
		{Name: "b", Provider: "brew", Dependencies: []envkit.Dependency{{Name: "c"}}},
		{Name: "c", Provider: "brew"},
		{Name: "unrelated", Provider: "brew"},
	}}
	if err := valid.Validate(providers.All()); err != nil {
		t.Fatalf("valid config failed: %v", err)
	}
	got, err := valid.SelectWithDeps([]string{"a"})
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, p := range got {
		names = append(names, p.Label())
	}
	want := []string{"c", "b", "a"}
	if !reflect.DeepEqual(names, want) {
		t.Fatalf("SelectWithDeps got %v, want %v", names, want)
	}
}

type depOrderRunner struct {
	mu      sync.Mutex
	order   []string
	delay   map[string]time.Duration
	failPkg string
}

func (r *depOrderRunner) Run(_ context.Context, name string, args ...string) (string, error) {
	if len(args) > 0 && (args[0] == "list" || args[0] == "env") {
		return "", nil
	}
	cmd := name + " " + strings.Join(args, " ")
	for k, d := range r.delay {
		if strings.Contains(cmd, k) {
			time.Sleep(d)
		}
	}
	r.mu.Lock()
	r.order = append(r.order, cmd)
	r.mu.Unlock()
	if r.failPkg != "" && strings.Contains(cmd, r.failPkg) {
		return "", errors.New("install broke")
	}
	return "", nil
}

func TestInstallRespectsCrossProviderAndSameProviderDeps(t *testing.T) {
	// Cross-provider: fzf-tab (git) waits for slow git-lfs (brew).
	// Same-provider (serial brew): top (listed before base) installs after base without deadlock.
	r := &depOrderRunner{delay: map[string]time.Duration{"git-lfs": 120 * time.Millisecond}}
	m := &envkit.Manager{Runner: r, Providers: providers.All(), LookPath: noLookPath}
	pkgs := []packages.Package{
		{
			Name:         "fzf-tab",
			Provider:     "git",
			URL:          "https://github.com/Aloxaf/fzf-tab",
			Target:       t.TempDir() + "/fzf-tab",
			Dependencies: []envkit.Dependency{{Name: "git-lfs"}},
		},
		{Name: "top", Provider: "brew", Dependencies: []envkit.Dependency{{Name: "base"}}},
		{Name: "git-lfs", Provider: "brew"},
		{Name: "base", Provider: "brew"},
	}
	if err := m.Install(context.Background(), pkgs); err != nil {
		t.Fatal(err)
	}
	idx := func(substr string) int {
		for i, c := range r.order {
			if strings.Contains(c, substr) {
				return i
			}
		}
		return -1
	}
	if idx("git-lfs") < 0 || idx("fzf-tab") < 0 || idx("git-lfs") > idx("fzf-tab") {
		t.Fatalf("expected git-lfs before fzf-tab, got %v", r.order)
	}
	if idx("base") < 0 || idx("top") < 0 || idx("base") > idx("top") {
		t.Fatalf("expected base before top, got %v", r.order)
	}
}

func TestInstallFailsDependentWhenDepFails(t *testing.T) {
	r := &depOrderRunner{failPkg: "git-lfs"}
	m := &envkit.Manager{Runner: r, Providers: providers.All(), LookPath: noLookPath}
	pkgs := []packages.Package{
		{
			Name:         "fzf-tab",
			Provider:     "git",
			URL:          "https://github.com/Aloxaf/fzf-tab",
			Target:       t.TempDir() + "/fzf-tab",
			Dependencies: []envkit.Dependency{{Name: "git-lfs"}},
		},
		{Name: "git-lfs", Provider: "brew"},
	}
	err := m.Install(context.Background(), pkgs)
	if err == nil || !strings.Contains(err.Error(), `dependency "git-lfs" failed`) {
		t.Fatalf("expected dependency failure error, got %v", err)
	}
	for _, c := range r.order {
		if strings.Contains(c, "fzf-tab") {
			t.Fatalf("fzf-tab should not have run after git-lfs failed: %v", r.order)
		}
	}
}

func TestAddPackageAndAddDependenciesYAML(t *testing.T) {
	dir := t.TempDir()
	path := dir + "/packages.yaml"
	initial := `---
install_path: ~/.local/bin
packages:
  - name: asdf
    executable: asdf
    provider: brew
    version: latest
  - name: git
    executable: git
    provider: brew
    version: latest
  - name: jq
    executable: jq
    provider: brew
    version: latest
`
	if err := writeTestFile(path, initial); err != nil {
		t.Fatal(err)
	}

	// AddPackage with multiple dependencies writes dependencies sequence.
	err := envkit.AddPackage(path, packages.Package{
		Name:       "telnet",
		Executable: "telnet",
		Provider:   "brew",
		Version:    "latest",
		Dependencies: []envkit.Dependency{
			{Name: "git"},
			{Name: "asdf"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := envkit.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	got, err := cfg.Select([]string{"telnet"})
	if err != nil {
		t.Fatal(err)
	}
	wantDeps := []envkit.Dependency{{Name: "git"}, {Name: "asdf"}}
	if !reflect.DeepEqual(got[0].Dependencies, wantDeps) {
		t.Fatalf("AddPackage deps = %v, want %v", got[0].Dependencies, wantDeps)
	}

	// AddDependencies appends new deps and skips duplicates on existing package,
	// and creates dependencies key on a package without one.
	if err := envkit.AddDependencies(
		path,
		[]string{"telnet", "jq"},
		[]string{"git", "asdf"},
	); err != nil {
		t.Fatal(err)
	}
	cfg, err = envkit.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	got, err = cfg.Select([]string{"telnet", "jq"})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got[0].Dependencies, wantDeps) {
		t.Fatalf("telnet deps after dedup = %v, want %v", got[0].Dependencies, wantDeps)
	}
	if !reflect.DeepEqual(got[1].Dependencies, wantDeps) {
		t.Fatalf("jq deps after AddDependencies = %v, want %v", got[1].Dependencies, wantDeps)
	}
}

func TestInstallRunsPostInstallCommands(t *testing.T) {
	// 1. Fresh install runs p.Commands after provider install.
	r := &depOrderRunner{}
	m := &envkit.Manager{Runner: r, Providers: providers.All(), LookPath: noLookPath}
	pkgs := []packages.Package{{
		Name:       "diff-so-fancy",
		Executable: "diff-so-fancy",
		Provider:   "brew",
		Commands: []string{
			`git config --global core.pager "diff-so-fancy | less --tabs=4 -RF"`,
			`git config --global interactive.diffFilter "diff-so-fancy --patch"`,
		},
	}}
	if err := m.Install(context.Background(), pkgs); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"brew install diff-so-fancy",
		`sh -c git config --global core.pager "diff-so-fancy | less --tabs=4 -RF"`,
		`sh -c git config --global interactive.diffFilter "diff-so-fancy --patch"`,
	}
	if !reflect.DeepEqual(r.order, want) {
		t.Fatalf("fresh install order = %#v, want %#v", r.order, want)
	}

	// 2. Already-installed package skips p.Commands when ExtraCommands is empty.
	r2 := &depOrderRunner{}
	foundLookPath := func(file string) (string, error) { return "/usr/local/bin/" + file, nil }
	m2 := &envkit.Manager{Runner: r2, Providers: providers.All(), LookPath: foundLookPath}
	if err := m2.Install(context.Background(), pkgs); err != nil {
		t.Fatal(err)
	}
	if len(r2.order) != 0 {
		t.Fatalf("already-installed should skip commands, got %v", r2.order)
	}

	// 3. Already-installed package runs ExtraCommands when explicitly supplied.
	r3 := &depOrderRunner{}
	m3 := &envkit.Manager{
		Runner:        r3,
		Providers:     providers.All(),
		LookPath:      foundLookPath,
		ExtraCommands: map[string][]string{"diff-so-fancy": {`echo configured`}},
	}
	if err := m3.Install(context.Background(), pkgs); err != nil {
		t.Fatal(err)
	}
	want3 := []string{"sh -c echo configured"}
	if !reflect.DeepEqual(r3.order, want3) {
		t.Fatalf("explicit commands order = %#v, want %#v", r3.order, want3)
	}

	// 4. Failed post-install command fails the package and dependent.
	r4 := &depOrderRunner{failPkg: "bad-cmd"}
	m4 := &envkit.Manager{Runner: r4, Providers: providers.All(), LookPath: noLookPath}
	err := m4.Install(context.Background(), []packages.Package{
		{Name: "base", Provider: "brew", Commands: []string{"bad-cmd"}},
		{Name: "top", Provider: "brew", Dependencies: []envkit.Dependency{{Name: "base"}}},
	})
	if err == nil || !strings.Contains(err.Error(), `command "bad-cmd"`) ||
		!strings.Contains(err.Error(), `dependency "base" failed`) {
		t.Fatalf("expected command failure + dependent failure, got %v", err)
	}
}

func TestAddCommandsYAML(t *testing.T) {
	path := t.TempDir() + "/packages.yaml"
	initial := `---
install_path: ~/.local/bin
packages:
  - name: diff-so-fancy
    executable: diff-so-fancy
    provider: github
    url: so-fancy/diff-so-fancy
    version: latest
`
	if err := writeTestFile(path, initial); err != nil {
		t.Fatal(err)
	}
	c1 := `git config --global core.pager "diff-so-fancy | less --tabs=4 -RF"`
	c2 := `git config --global interactive.diffFilter "diff-so-fancy --patch"`
	if err := envkit.AddCommands(path, []string{"diff-so-fancy"}, []string{c1, c2}); err != nil {
		t.Fatal(err)
	}
	// Duplicate call should not duplicate entries.
	if err := envkit.AddCommands(path, []string{"diff-so-fancy"}, []string{c1}); err != nil {
		t.Fatal(err)
	}
	cfg, err := envkit.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	got, err := cfg.Select([]string{"diff-so-fancy"})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{c1, c2}
	if !reflect.DeepEqual(got[0].Commands, want) {
		t.Fatalf("commands = %#v, want %#v", got[0].Commands, want)
	}
}

func TestInstallForceReinstallsAndRunsCommands(t *testing.T) {
	r := &depOrderRunner{}
	foundLookPath := func(file string) (string, error) { return "/usr/local/bin/" + file, nil }
	m := &envkit.Manager{
		Runner:    r,
		Providers: providers.All(),
		LookPath:  foundLookPath,
		Force:     map[string]bool{"tool": true},
	}
	pkgs := []packages.Package{
		{Name: "dep", Executable: "dep", Provider: "brew"},
		{
			Name:         "tool",
			Executable:   "tool",
			Provider:     "brew",
			Dependencies: []envkit.Dependency{{Name: "dep"}},
			Commands:     []string{"echo after"},
		},
	}
	if err := m.Install(context.Background(), pkgs); err != nil {
		t.Fatal(err)
	}
	// dep is already installed (not forced) so skipped; tool is forced so provider + command both run.
	want := []string{
		"brew install tool",
		"sh -c echo after",
	}
	if !reflect.DeepEqual(r.order, want) {
		t.Fatalf("force install order = %#v, want %#v", r.order, want)
	}
}

func TestUpsertPackageReplacesOrAdds(t *testing.T) {
	path := t.TempDir() + "/packages.yaml"
	initial := `---
install_path: ~/.local/bin
packages:
  - name: a
    executable: a
    provider: brew
    version: latest
  - name: c
    executable: c
    provider: brew
    version: latest
`
	if err := writeTestFile(path, initial); err != nil {
		t.Fatal(err)
	}
	// Replace existing "a".
	if err := envkit.UpsertPackage(
		path,
		packages.Package{
			Name:        "a",
			Executable:  "a",
			Provider:    "brew",
			Version:     "1.2.3",
			Description: "updated",
		},
	); err != nil {
		t.Fatal(err)
	}
	// Insert new "b".
	if err := envkit.UpsertPackage(
		path,
		packages.Package{Name: "b", Executable: "b", Provider: "brew", Version: "latest"},
	); err != nil {
		t.Fatal(err)
	}
	cfg, err := envkit.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Packages) != 3 || cfg.Packages[0].Name != "a" || cfg.Packages[0].Version != "1.2.3" ||
		cfg.Packages[1].Name != "b" ||
		cfg.Packages[2].Name != "c" {
		t.Fatalf("unexpected packages after upsert: %#v", cfg.Packages)
	}
}

func TestInstallSudoWrapsCommandsAndSetSudoYAML(t *testing.T) {
	r := &depOrderRunner{}
	m := &envkit.Manager{Runner: r, Providers: providers.All(), LookPath: noLookPath}
	pkgs := []packages.Package{{
		Name:       "tool",
		Executable: "tool",
		Provider:   "brew",
		Commands:   []string{"./install"},
		Sudo:       true,
	}}
	if err := m.Install(context.Background(), pkgs); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"brew install tool",
		"sudo sh -c ./install",
	}
	if !reflect.DeepEqual(r.order, want) {
		t.Fatalf("sudo install order = %#v, want %#v", r.order, want)
	}

	path := t.TempDir() + "/packages.yaml"
	if err := writeTestFile(path, `---
install_path: ~/.local/bin
packages:
  - name: goto
    executable: goto
    provider: git
    url: https://github.com/iridakos/goto.git
    commands:
      - ./install
`); err != nil {
		t.Fatal(err)
	}
	if err := envkit.SetSudo(path, []string{"goto"}, true); err != nil {
		t.Fatal(err)
	}
	cfg, err := envkit.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Packages[0].Sudo {
		t.Fatalf("expected sudo=true after SetSudo")
	}
	if err := envkit.SetSudo(path, []string{"goto"}, false); err != nil {
		t.Fatal(err)
	}
	cfg, err = envkit.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Packages[0].Sudo {
		t.Fatalf("expected sudo=false after clearing SetSudo")
	}
}
