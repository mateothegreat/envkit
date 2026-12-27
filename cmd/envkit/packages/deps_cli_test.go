package packages

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/mateothegreat/envkit/envkit"
)

func writeTempPackages(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "packages.yaml")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

const samplePackagesYAML = `---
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

func TestAddCmdMultipleDependenciesWritesYAML(t *testing.T) {
	file := writeTempPackages(t, samplePackagesYAML)
	opts := &Options{File: file, Workers: 2}
	cmd := NewCmd(opts)
	var out, errBuf bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&errBuf)
	cmd.SetArgs([]string{
		"add", "telnet",
		"--provider", "brew",
		"--dependency", "git",
		"--dependency", "asdf",
		"--dependency", "git",
	})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("add failed: %v", err)
	}

	cfg, err := envkit.Load(file)
	if err != nil {
		t.Fatal(err)
	}
	pkgs, err := cfg.Select([]string{"telnet"})
	if err != nil {
		t.Fatal(err)
	}
	want := []envkit.Dependency{{Name: "git"}, {Name: "asdf"}}
	if !reflect.DeepEqual(pkgs[0].Dependencies, want) {
		t.Fatalf("dependencies = %v, want %v", pkgs[0].Dependencies, want)
	}
}

func TestAddCmdRejectsUnknownDependency(t *testing.T) {
	file := writeTempPackages(t, samplePackagesYAML)
	opts := &Options{File: file, Workers: 2}
	cmd := NewCmd(opts)
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs([]string{"add", "telnet", "--provider", "brew", "--dependency", "missing"})
	err := cmd.Execute()
	if err == nil || !strings.Contains(err.Error(), `unknown or invalid dependency "missing"`) {
		t.Fatalf("want unknown dependency error, got %v", err)
	}
}

func TestInstallCmdDependenciesValidationAndDryRun(t *testing.T) {
	file := writeTempPackages(t, samplePackagesYAML)

	// Missing target package fails.
	cmd := NewCmd(&Options{File: file, DryRun: true, Workers: 2})
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs([]string{"install", "--dependency", "git"})
	if err := cmd.Execute(); err == nil ||
		!strings.Contains(err.Error(), "--dependency requires at least one target package") {
		t.Fatalf("want missing target error, got %v", err)
	}

	// Unknown dependency fails.
	cmd = NewCmd(&Options{File: file, DryRun: true, Workers: 2})
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs([]string{"install", "jq", "--dependency", "nope"})
	if err := cmd.Execute(); err == nil ||
		!strings.Contains(err.Error(), `unknown dependency "nope"`) {
		t.Fatalf("want unknown dependency error, got %v", err)
	}

	// Dry-run succeeds with multiple --dependency flags and does not mutate packages.yaml.
	var out bytes.Buffer
	cmd = NewCmd(&Options{File: file, DryRun: true, Workers: 2})
	cmd.SetOut(&out)
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs([]string{"install", "jq", "--dependency", "git", "--dependency", "asdf"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("dry-run install failed: %v", err)
	}
	if !strings.Contains(out.String(), "[git:brew]") ||
		!strings.Contains(out.String(), "[asdf:brew]") ||
		!strings.Contains(out.String(), "[jq:brew]") {
		t.Fatalf("expected git, asdf, jq in dry-run output, got:\n%s", out.String())
	}
	cfg, err := envkit.Load(file)
	if err != nil {
		t.Fatal(err)
	}
	pkgs, err := cfg.Select([]string{"jq"})
	if err != nil {
		t.Fatal(err)
	}
	if len(pkgs[0].Dependencies) != 0 {
		t.Fatalf("dry-run should not persist dependencies, got %v", pkgs[0].Dependencies)
	}
}

func TestInstallCmdDependenciesRejectsCycle(t *testing.T) {
	file := writeTempPackages(t, `---
install_path: ~/.local/bin
packages:
  - name: a
    executable: a
    provider: brew
    version: latest
    dependencies:
      - name: b
  - name: b
    executable: b
    provider: brew
    version: latest
`)
	cmd := NewCmd(&Options{File: file, DryRun: true, Workers: 2})
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs([]string{"install", "b", "--dependency", "a"})
	if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), "dependency cycle") {
		t.Fatalf("want dependency cycle error, got %v", err)
	}
}

func TestInstallCmdDependenciesPersistsToYAML(t *testing.T) {
	file := writeTempPackages(t, `---
install_path: ~/.local/bin
packages:
  - name: cat
    executable: cat
    provider: brew
    version: latest
  - name: ls
    executable: ls
    provider: brew
    version: latest
  - name: sh
    executable: sh
    provider: brew
    version: latest
`)
	var out bytes.Buffer
	cmd := NewCmd(&Options{File: file, DryRun: false, Workers: 2})
	cmd.SetOut(&out)
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs([]string{"install", "cat", "--dependency", "sh", "--dependency", "ls"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("install failed: %v", err)
	}
	cfg, err := envkit.Load(file)
	if err != nil {
		t.Fatal(err)
	}
	pkgs, err := cfg.Select([]string{"cat"})
	if err != nil {
		t.Fatal(err)
	}
	want := []envkit.Dependency{{Name: "sh"}, {Name: "ls"}}
	if !reflect.DeepEqual(pkgs[0].Dependencies, want) {
		t.Fatalf("persisted dependencies = %v, want %v", pkgs[0].Dependencies, want)
	}
}

func TestAddCmdMultipleCommandsWritesYAML(t *testing.T) {
	file := writeTempPackages(t, samplePackagesYAML)
	c1 := `git config --global core.pager "diff-so-fancy | less --tabs=4 -RF"`
	c2 := `git config --global interactive.diffFilter "diff-so-fancy --patch"`
	cmd := NewCmd(&Options{File: file, Workers: 2})
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs([]string{
		"add", "diff-so-fancy",
		"--provider", "github",
		"--url", "so-fancy/diff-so-fancy",
		"--bin", "diff-so-fancy",
		"--command", c1,
		"--command", c2,
		"--command", c1,
	})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("add failed: %v", err)
	}
	cfg, err := envkit.Load(file)
	if err != nil {
		t.Fatal(err)
	}
	pkgs, err := cfg.Select([]string{"diff-so-fancy"})
	if err != nil {
		t.Fatal(err)
	}
	if pkgs[0].Executable != "diff-so-fancy" {
		t.Fatalf("bin Executable = %q, want diff-so-fancy", pkgs[0].Executable)
	}
	want := []string{c1, c2}
	if !reflect.DeepEqual(pkgs[0].Commands, want) {
		t.Fatalf("commands = %#v, want %#v", pkgs[0].Commands, want)
	}
}

func TestInstallCmdCommandsRunsAndPersistsToYAML(t *testing.T) {
	dir := t.TempDir()
	file := writeTempPackages(t, `---
install_path: ~/.local/bin
packages:
  - name: sh
    executable: sh
    provider: brew
    version: latest
`)
	m1 := filepath.Join(dir, "m1")
	m2 := filepath.Join(dir, "m2")
	c1 := "touch " + m1
	c2 := "touch " + m2

	// Missing target package fails.
	cmd := NewCmd(&Options{File: file, Workers: 2})
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs([]string{"install", "--command", c1})
	if err := cmd.Execute(); err == nil ||
		!strings.Contains(err.Error(), "--command requires at least one target package") {
		t.Fatalf("want missing target error, got %v", err)
	}

	// Dry-run does not run command or persist to YAML.
	cmd = NewCmd(&Options{File: file, DryRun: true, Workers: 2})
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs([]string{"install", "sh", "--command", c1})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("dry-run failed: %v", err)
	}
	if _, err := os.Stat(m1); !os.IsNotExist(err) {
		t.Fatalf("dry-run should not have executed command")
	}

	// Failed command does not persist to YAML.
	cmd = NewCmd(&Options{File: file, Workers: 2})
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs([]string{"install", "sh", "--command", "exit 1"})
	if err := cmd.Execute(); err == nil {
		t.Fatalf("expected error from failing command")
	}
	cfg, err := envkit.Load(file)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Packages[0].Commands) != 0 {
		t.Fatalf("failed command should not persist, got %v", cfg.Packages[0].Commands)
	}

	// Real install runs both commands even though sh is already installed, and saves both to YAML.
	cmd = NewCmd(&Options{File: file, Workers: 2})
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs([]string{"install", "sh", "--command", c1, "--command", c2})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("install failed: %v", err)
	}
	for _, marker := range []string{m1, m2} {
		if _, err := os.Stat(marker); err != nil {
			t.Fatalf("expected marker %s to be created by post-install command: %v", marker, err)
		}
	}
	cfg, err = envkit.Load(file)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{c1, c2}
	if !reflect.DeepEqual(cfg.Packages[0].Commands, want) {
		t.Fatalf("persisted commands = %#v, want %#v", cfg.Packages[0].Commands, want)
	}
}

func TestAddCmdInterpreterWritesYAMLAndValidatesProvider(t *testing.T) {
	file := writeTempPackages(t, samplePackagesYAML)

	// Non-curl provider rejects --interpreter.
	cmd := NewCmd(&Options{File: file, Workers: 2})
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs([]string{"add", "bad", "--provider", "brew", "--interpreter", "sh"})
	if err := cmd.Execute(); err == nil ||
		!strings.Contains(err.Error(), "interpreter is only supported for curl provider") {
		t.Fatalf("want non-curl interpreter error, got %v", err)
	}

	// Curl provider saves interpreter, docs, and description to YAML.
	cmd = NewCmd(&Options{File: file, Workers: 2})
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs([]string{
		"add", "goku",
		"--provider", "curl",
		"--url", "https://raw.githubusercontent.com/jcaromiq/goku/v3.0.0/scripts/install.sh",
		"--interpreter", "sh",
		"--docs", "https://goku.observabilityinsight.com",
		"--description", "Fast and scalable load testing tool.",
	})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("add failed: %v", err)
	}
	cfg, err := envkit.Load(file)
	if err != nil {
		t.Fatal(err)
	}
	pkgs, err := cfg.Select([]string{"goku"})
	if err != nil {
		t.Fatal(err)
	}
	if pkgs[0].Interpreter != "sh" {
		t.Fatalf("interpreter = %q, want sh", pkgs[0].Interpreter)
	}
}

func TestAddCmdForceOverwritesInstallsAndRunsCommands(t *testing.T) {
	dir := t.TempDir()
	installMarker := filepath.Join(dir, "installed")
	cmdMarker := filepath.Join(dir, "postcmd")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("touch " + installMarker + "\n"))
	}))
	defer srv.Close()

	// "sh" already exists in YAML AND on PATH.
	file := writeTempPackages(t, `---
install_path: ~/.local/bin
packages:
  - name: sh
    executable: sh
    provider: brew
    version: latest
`)
	var out bytes.Buffer
	cmd := NewCmd(&Options{File: file, Workers: 2})
	cmd.SetOut(&out)
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs([]string{
		"add", "sh",
		"--provider", "curl",
		"--url", srv.URL + "/install.sh",
		"--interpreter", "sh",
		"--command", "touch " + cmdMarker,
		"--force",
	})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("add --force failed: %v", err)
	}
	if _, err := os.Stat(installMarker); err != nil {
		t.Fatalf("expected installer script to run under --force: %v", err)
	}
	if _, err := os.Stat(cmdMarker); err != nil {
		t.Fatalf("expected post-install command to run under --force: %v", err)
	}
	cfg, err := envkit.Load(file)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Packages) != 1 {
		t.Fatalf("expected 1 package (overwritten, not duplicated), got %d", len(cfg.Packages))
	}
	if cfg.Packages[0].Provider != "curl" || cfg.Packages[0].Interpreter != "sh" {
		t.Fatalf("expected updated curl+sh entry, got %#v", cfg.Packages[0])
	}
	if !reflect.DeepEqual(cfg.Packages[0].Commands, []string{"touch " + cmdMarker}) {
		t.Fatalf("expected saved commands, got %#v", cfg.Packages[0].Commands)
	}
}

func TestAddCmdSaveFlagWritesYAMLAndValidatesProvider(t *testing.T) {
	file := writeTempPackages(t, samplePackagesYAML)

	// Non-git provider rejects --save.
	cmd := NewCmd(&Options{File: file, Workers: 2})
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs([]string{"add", "bad", "--provider", "brew", "--save"})
	if err := cmd.Execute(); err == nil ||
		!strings.Contains(err.Error(), "save is only supported for git provider") {
		t.Fatalf("want non-git save error, got %v", err)
	}

	// Git provider with --save persists save: true.
	cmd = NewCmd(&Options{File: file, Workers: 2})
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs([]string{
		"add", "fzf-tab",
		"--provider", "git",
		"--url", "https://github.com/Aloxaf/fzf-tab.git",
		"--target", "/tmp/fzf-tab",
		"--save",
	})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("add --save failed: %v", err)
	}

	// Git provider without --save keeps save: false.
	cmd = NewCmd(&Options{File: file, Workers: 2})
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs([]string{
		"add", "goto",
		"--provider", "git",
		"--url", "https://github.com/iridakos/goto.git",
		"--command", "./install",
	})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("add without --save failed: %v", err)
	}

	cfg, err := envkit.Load(file)
	if err != nil {
		t.Fatal(err)
	}
	pkgs, err := cfg.Select([]string{"fzf-tab", "goto"})
	if err != nil {
		t.Fatal(err)
	}
	if !pkgs[0].Save {
		t.Fatalf("fzf-tab Save = false, want true")
	}
	if pkgs[1].Save {
		t.Fatalf("goto Save = true, want false")
	}
}

func TestAddAndInstallCmdSudoFlags(t *testing.T) {
	file := writeTempPackages(t, samplePackagesYAML)

	// packages add --sudo saves sudo: true to YAML.
	cmd := NewCmd(&Options{File: file, Workers: 2})
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs([]string{
		"add", "goto",
		"--provider", "git",
		"--url", "https://github.com/iridakos/goto.git",
		"--command", "./install",
		"--sudo",
	})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("add --sudo failed: %v", err)
	}
	cfg, err := envkit.Load(file)
	if err != nil {
		t.Fatal(err)
	}
	pkgs, err := cfg.Select([]string{"goto"})
	if err != nil {
		t.Fatal(err)
	}
	if !pkgs[0].Sudo {
		t.Fatalf("expected goto Sudo=true after add --sudo")
	}

	// packages install --sudo without target package fails.
	cmd = NewCmd(&Options{File: file, DryRun: true, Workers: 2})
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs([]string{"install", "--sudo"})
	if err := cmd.Execute(); err == nil ||
		!strings.Contains(err.Error(), "--sudo requires at least one target package") {
		t.Fatalf("want missing target error, got %v", err)
	}

	// packages install jq --sudo in dry-run logs sudo and does not mutate YAML.
	var errBuf bytes.Buffer
	cmd = NewCmd(&Options{File: file, DryRun: true, Workers: 2})
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&errBuf)
	cmd.SetArgs([]string{"install", "jq", "--command", "echo hi", "--sudo"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("dry-run install --sudo failed: %v", err)
	}
	if !strings.Contains(errBuf.String(), "$ sudo sh -c echo hi") {
		t.Fatalf("expected sudo sh -c in dry-run log, got:\n%s", errBuf.String())
	}
	cfg, err = envkit.Load(file)
	if err != nil {
		t.Fatal(err)
	}
	pkgs, err = cfg.Select([]string{"jq"})
	if err != nil {
		t.Fatal(err)
	}
	if pkgs[0].Sudo {
		t.Fatalf("dry-run should not persist sudo: true")
	}

	// Non-dry-run install --sudo on already-installed sh persists sudo: true.
	file2 := writeTempPackages(t, `---
install_path: ~/.local/bin
packages:
  - name: sh
    executable: sh
    provider: brew
    version: latest
`)
	cmd = NewCmd(&Options{File: file2, Workers: 2})
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs([]string{"install", "sh", "--sudo"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("install --sudo failed: %v", err)
	}
	cfg, err = envkit.Load(file2)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Packages[0].Sudo {
		t.Fatalf("expected sudo: true persisted on sh")
	}
}
