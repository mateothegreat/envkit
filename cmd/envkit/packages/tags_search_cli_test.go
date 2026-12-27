package packages_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/mateothegreat/envkit/cmd/envkit/packages"
	"github.com/mateothegreat/envkit/envkit"
	"gopkg.in/yaml.v3"
)

func TestAddListSearchWithTagsCLI(t *testing.T) {
	dir := t.TempDir()
	// Create a fake executable on PATH so `packages search` finds it and detects its version.
	fakeBinDir := filepath.Join(dir, "bin")
	if err := os.MkdirAll(fakeBinDir, 0o755); err != nil {
		t.Fatal(err)
	}
	fakeTool := filepath.Join(fakeBinDir, "mytool")
	script := "#!/bin/sh\nif [ \"$1\" = \"--version\" ]; then echo \"mytool 3.4.5\"; exit 0; fi\nexit 1\n"
	if err := os.WriteFile(fakeTool, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", fakeBinDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	file := filepath.Join(dir, "packages.yaml")
	initial := `---
install_path: ~/.local/bin
packages:
  - name: existing
    executable: nonexistent-bin-xyz
    provider: brew
    version: latest
    tags:
      - net
`
	if err := os.WriteFile(file, []byte(initial), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. `packages add --tags a,b,c` persists deduplicated tags to YAML.
	var out bytes.Buffer
	cmd := packages.NewCmd(&packages.Options{File: file, Workers: 2})
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs([]string{
		"add", "mytool",
		"--provider", "brew",
		"--description", "Sample tool",
		"--docs", "https://example.com/mytool",
		"--tags", "cli,dev,search,DEV",
		"--command", "echo hello",
	})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("add --tags failed: %v\n%s", err, out.String())
	}

	cfg, err := envkit.Load(file)
	if err != nil {
		t.Fatal(err)
	}
	pkgs, err := cfg.Select([]string{"mytool"})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(pkgs[0].Tags, []string{"cli", "dev", "search"}) {
		t.Fatalf("saved Tags = %v, want [cli dev search]", pkgs[0].Tags)
	}

	// 2. `packages list --tags a,b` filters packages and emits tags in JSON.
	out.Reset()
	cmd = packages.NewCmd(&packages.Options{File: file, Workers: 2})
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs([]string{"list", "--tags", "dev,other", "-o", "json"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("list --tags failed: %v\n%s", err, out.String())
	}
	var listRows []struct {
		Name string   `json:"name"`
		Tags []string `json:"tags"`
	}
	if err := json.Unmarshal(out.Bytes(), &listRows); err != nil {
		t.Fatalf("unmarshal list json: %v\n%s", err, out.String())
	}
	if len(listRows) != 1 || listRows[0].Name != "mytool" ||
		!reflect.DeepEqual(listRows[0].Tags, []string{"cli", "dev", "search"}) {
		t.Fatalf("list --tags got %+v", listRows)
	}

	// 3. `packages search` default output renders a compact table.
	out.Reset()
	cmd = packages.NewCmd(&packages.Options{File: file, Workers: 2})
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs([]string{"search", "sample", "--tags", "cli,net"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("search table failed: %v\n%s", err, out.String())
	}
	tableText := out.String()
	for _, want := range []string{
		"NAME", "PROVIDER", "EXECUTABLE", "IN_PATH", "INSTALLED_VERSION", "DESCRIPTION", "TAGS", "DOCS",
		"mytool", "brew", "yes", "mytool 3.4.5", "Sample tool", "cli, dev, search", "https://example.com/mytool",
	} {
		if !strings.Contains(tableText, want) {
			t.Errorf("search table missing %q:\n%s", want, tableText)
		}
	}

	// 4. `packages search --verbose` displays all packages.yaml fields + PATH + version.
	out.Reset()
	cmd = packages.NewCmd(&packages.Options{File: file, Workers: 2})
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs([]string{"search", "sample", "--tags", "cli,net", "--verbose"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("search --verbose failed: %v\n%s", err, out.String())
	}
	text := out.String()
	for _, want := range []string{
		"name:", "mytool",
		"executable:", "provider:", "version:", "url:", "package:", "tap:",
		"target:", "interpreter:", "save:", "sudo:", "docs:", "https://example.com/mytool",
		"description:", "Sample tool",
		"tags:", "cli, dev, search",
		"dependencies:", "commands:", "echo hello",
		"in_path:", "yes",
		"path:", fakeTool,
		"installed_version:", "mytool 3.4.5",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("search --verbose missing %q:\n%s", want, text)
		}
	}

	// 4. `packages search -o json` returns structured fields including PATH miss.
	out.Reset()
	cmd = packages.NewCmd(&packages.Options{File: file, Workers: 2})
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs([]string{"search", "--tags", "net", "-o", "json"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("search json failed: %v\n%s", err, out.String())
	}
	var searchRows []map[string]any
	if err := json.Unmarshal(out.Bytes(), &searchRows); err != nil {
		t.Fatalf("unmarshal search json: %v\n%s", err, out.String())
	}
	if len(searchRows) != 1 || searchRows[0]["name"] != "existing" {
		t.Fatalf("unexpected search json: %+v", searchRows)
	}
	if searchRows[0]["in_path"] != false || searchRows[0]["path"] != "" ||
		searchRows[0]["installed_version"] != "" {
		t.Fatalf("expected missing binary fields, got %+v", searchRows[0])
	}

	// 5. `packages search -o yaml` works cleanly.
	out.Reset()
	cmd = packages.NewCmd(&packages.Options{File: file, Workers: 2})
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs([]string{"search", "mytool", "-o", "yaml"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("search yaml failed: %v\n%s", err, out.String())
	}
	var yamlRows []map[string]any
	if err := yaml.Unmarshal(out.Bytes(), &yamlRows); err != nil {
		t.Fatalf("unmarshal search yaml: %v\n%s", err, out.String())
	}
	if len(yamlRows) != 1 || yamlRows[0]["installed_version"] != "mytool 3.4.5" {
		t.Fatalf("unexpected search yaml: %+v", yamlRows)
	}

	// 6. No matches message.
	out.Reset()
	cmd = packages.NewCmd(&packages.Options{File: file, Workers: 2})
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs([]string{"search", "does-not-match-anything"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("search no-match failed: %v", err)
	}
	if !strings.Contains(out.String(), "no matching packages found") {
		t.Fatalf("expected no-match notice, got %q", out.String())
	}
}

func TestAddUvxWritesPackageFieldCLI(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "packages.yaml")
	if err := os.WriteFile(file, []byte("---\npackages: []\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Default: `package:` defaults to `<name>` when provider is uvx.
	var out bytes.Buffer
	cmd := packages.NewCmd(&packages.Options{File: file, Workers: 2})
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs([]string{"add", "ruff", "--provider", "uvx"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("add uvx default failed: %v\n%s", err, out.String())
	}

	// Explicit `--package`: writes the given PyPI package name (e.g. httpie for http).
	out.Reset()
	cmd = packages.NewCmd(&packages.Options{File: file, Workers: 2})
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs([]string{"add", "http", "--provider", "uvx", "--package", "httpie"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("add uvx explicit package failed: %v\n%s", err, out.String())
	}

	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	content := string(raw)
	if !strings.Contains(content, "package: ruff") || !strings.Contains(content, "package: httpie") {
		t.Fatalf("expected package fields in YAML for uvx entries, got:\n%s", content)
	}
}

func TestUninstallRemoveCLI(t *testing.T) {
	dir := t.TempDir()
	binDir := filepath.Join(dir, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	binPath := filepath.Join(binDir, "mybin")
	if err := os.WriteFile(binPath, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	file := filepath.Join(dir, "packages.yaml")
	initial := "---\npackages:\n  - name: mybin\n    executable: mybin\n    provider: curl\n    url: https://example.com/mybin\n    target: " + binDir + "\n  - name: keepme\n    executable: keepme\n    provider: brew\n"
	if err := os.WriteFile(file, []byte(initial), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. --remove without target package is rejected.
	var out bytes.Buffer
	cmd := packages.NewCmd(&packages.Options{File: file, Workers: 2})
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs([]string{"uninstall", "--remove"})
	if err := cmd.Execute(); err == nil ||
		!strings.Contains(err.Error(), "--remove requires at least one target package") {
		t.Fatalf("expected target error, got %v", err)
	}

	// 2. --dry-run does not remove binary or YAML entry.
	out.Reset()
	cmd = packages.NewCmd(&packages.Options{File: file, DryRun: true, Workers: 2})
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs([]string{"uninstall", "mybin", "--remove"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("dry-run uninstall --remove failed: %v\n%s", err, out.String())
	}
	if _, err := os.Stat(binPath); err != nil {
		t.Fatalf("dry-run should not remove binary: %v", err)
	}
	cfg, err := envkit.Load(file)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Packages) != 2 {
		t.Fatalf("dry-run should not edit YAML, got %d packages", len(cfg.Packages))
	}

	// 3. Real uninstall --remove deletes binary and removes entry from YAML.
	out.Reset()
	cmd = packages.NewCmd(&packages.Options{File: file, Workers: 2})
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs([]string{"uninstall", "mybin", "--remove"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("uninstall --remove failed: %v\n%s", err, out.String())
	}
	if _, err := os.Stat(binPath); !os.IsNotExist(err) {
		t.Fatalf("expected binary to be deleted, stat err = %v", err)
	}
	cfg, err = envkit.Load(file)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Packages) != 1 || cfg.Packages[0].Name != "keepme" {
		t.Fatalf("expected only keepme remaining, got %+v", cfg.Packages)
	}

	// 4. Failed uninstall leaves YAML entry intact.
	out.Reset()
	file2 := filepath.Join(dir, "packages2.yaml")
	if err := os.WriteFile(file2, []byte(initial), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd = packages.NewCmd(&packages.Options{File: file2, Workers: 2})
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs([]string{"uninstall", "mybin", "--remove"})
	if err := cmd.Execute(); err == nil {
		t.Fatalf("expected error uninstalling missing binary")
	}
	cfg2, err := envkit.Load(file2)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg2.Packages) != 2 {
		t.Fatalf("failed uninstall should not remove YAML entry, got %d packages", len(cfg2.Packages))
	}
}
