package packages_test

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/mateothegreat/envkit/envkit"
	"github.com/mateothegreat/envkit/envkit/packages"
	"github.com/mateothegreat/envkit/envkit/providers"
)

func TestValidate(t *testing.T) {
	cfg := &envkit.Config{Packages: []packages.Package{
		{Name: "jq", Provider: "asdf"},
		{Name: "jq", Provider: "asdf"},
		{Provider: "go"},
		{Name: "kubectl-x", Provider: "helm"},
		{Name: "ffmpeg", Provider: "brew", URL: "https://example.com"},
		{Name: "nope", Provider: "bogus"},
	}}
	err := cfg.Validate(providers.All())
	if err == nil {
		t.Fatal("want validation errors")
	}
	for _, want := range []string{`duplicate package "jq"`, "requires url", "unknown provider", "brew does not support url"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("missing %q in %v", want, err)
		}
	}
	ok := &envkit.Config{Packages: []packages.Package{{Name: "jq", Provider: "asdf"}}}
	if err := ok.Validate(providers.All()); err != nil {
		t.Fatalf("valid config: %v", err)
	}
}

func TestAddSortsAndRemoveDeletes(t *testing.T) {
	file := filepath.Join(t.TempDir(), "packages.yaml")
	initial := "---\ninstall_path: ~/.local/bin\npackages:\n  - name: yq\n    provider: brew\n  - name: jq\n    provider: brew\n"
	if err := os.WriteFile(file, []byte(initial), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := envkit.AddPackage(
		file,
		packages.Package{
			Name:        "bat",
			Executable:  "bat",
			Provider:    "brew",
			Version:     "latest",
			Description: "cat clone with syntax highlighting",
		},
	); err != nil {
		t.Fatal(err)
	}
	cfg, err := envkit.Load(file)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Packages[0].Description != "cat clone with syntax highlighting" {
		t.Fatalf(
			"description = %q, want %q",
			cfg.Packages[0].Description,
			"cat clone with syntax highlighting",
		)
	}
	var got []string
	for _, p := range cfg.Packages {
		got = append(got, p.Label())
	}
	want := []string{"bat", "jq", "yq"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("after add got %v, want %v", got, want)
	}
	raw, _ := os.ReadFile(file)
	if !strings.HasPrefix(string(raw), "---\n") || cfg.InstallPath != "~/.local/bin" {
		t.Fatalf("lost document header or install_path:\n%s", raw)
	}

	if err := envkit.RemovePackage(file, "jq"); err != nil {
		t.Fatal(err)
	}
	if err := envkit.RemovePackage(file, "nope"); err == nil {
		t.Fatal("want error removing missing package")
	}
	cfg, err = envkit.Load(file)
	if err != nil {
		t.Fatal(err)
	}
	got = nil
	for _, p := range cfg.Packages {
		got = append(got, p.Label())
	}
	want = []string{"bat", "yq"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("after remove got %v, want %v", got, want)
	}
}
