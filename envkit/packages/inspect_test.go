package packages

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/mateothegreat/envkit/envkit"
	"github.com/mateothegreat/envkit/envkit/packages"
	"github.com/mateothegreat/envkit/envkit/providers"
)

func TestValidateRejectsEmptyTag(t *testing.T) {
	cfg := &Config{
		Packages: []Package{
			{Name: "rg", Executable: "rg", Provider: "brew", Tags: []string{"cli", "   "}},
		},
	}
	err := cfg.Validate(providers.All())
	if err == nil || !strings.Contains(err.Error(), "tag cannot be empty") {
		t.Fatalf("expected empty tag error, got %v", err)
	}
}

func TestFilterByTagsAndSearchPackages(t *testing.T) {
	pkgs := []packages.Package{
		{
			Name:        "ripgrep",
			Executable:  "rg",
			Provider:    "brew",
			Description: "Fast grep",
			Tags:        []string{"cli", "search"},
		},
		{
			Name:        "kubectl",
			Executable:  "kubectl",
			Provider:    "asdf",
			Description: "Kubernetes CLI",
			Tags:        []string{"k8s", "cli"},
		},
		{
			Name:       "fzf",
			Executable: "fzf",
			Provider:   "github",
			URL:        "junegunn/fzf",
			Tags:       []string{"search"},
		},
	}

	got := envkit.FilterByTags(pkgs, []string{"K8S"})
	if len(got) != 1 || got[0].Name != "kubectl" {
		t.Fatalf("FilterByTags([K8S]) = %v, want [kubectl]", got)
	}

	got = envkit.FilterByTags(pkgs, []string{"k8s", "search"})
	if len(got) != 3 {
		t.Fatalf("FilterByTags([k8s search]) len = %d, want 3", len(got))
	}

	// Combine query + tags (AND between tags filter and query filter).
	got = envkit.SearchPackages(pkgs, []string{"grep"}, []string{"search"})
	if len(got) != 1 || got[0].Name != "ripgrep" {
		t.Fatalf("SearchPackages([grep], [search]) = %v, want [ripgrep]", got)
	}

	// Match against URL when query matches repo owner.
	got = envkit.SearchPackages(pkgs, []string{"junegunn"}, nil)
	if len(got) != 1 || got[0].Name != "fzf" {
		t.Fatalf("SearchPackages([junegunn], nil) = %v, want [fzf]", got)
	}

	// Match against tags by default (without --tags).
	got = envkit.SearchPackages(pkgs, []string{"k8s"}, nil)
	if len(got) != 1 || got[0].Name != "kubectl" {
		t.Fatalf("SearchPackages([k8s], nil) = %v, want [kubectl]", got)
	}

	// Match against every remaining manifest field (tap, package, target,
	// interpreter, docs, dependencies, commands, save, sudo).
	rich := []packages.Package{
		{
			Name:         "custom",
			Executable:   "custbin",
			Provider:     "git",
			URL:          "https://example.com/repo.git",
			Version:      "v9.8.7",
			Package:      "org/custom-pkg",
			Tap:          "org/custom-tap",
			Target:       "/opt/custom",
			Interpreter:  "bash -e",
			Save:         true,
			Sudo:         true,
			Docs:         "https://docs.custom.dev",
			Description:  "Unique summary phrase",
			Tags:         []string{"observability", "infra"},
			Dependencies: []envkit.Dependency{{Name: "prereq-tool"}},
			Commands:     []string{"./bootstrap --fast"},
		},
	}
	for _, q := range []string{
		"custom", "custbin", "git", "example.com/repo", "v9.8.7",
		"custom-pkg", "custom-tap", "/opt/custom", "bash -e",
		"save", "sudo", "docs.custom.dev", "summary phrase",
		"observability", "prereq-tool", "bootstrap --fast",
	} {
		if m := envkit.SearchPackages(rich, []string{q}, nil); len(m) != 1 {
			t.Errorf("SearchPackages(rich, [%q], nil) returned %d matches, want 1", q, len(m))
		}
	}
}

type versionStubRunner struct {
	responses map[string]struct {
		out string
		err error
	}
}

func (r *versionStubRunner) Run(_ context.Context, name string, args ...string) (string, error) {
	key := name + " " + strings.Join(args, " ")
	if resp, ok := r.responses[key]; ok {
		return resp.out, resp.err
	}
	return "", errors.New("unsupported flag")
}

func TestManagerInspect(t *testing.T) {
	stub := &versionStubRunner{
		responses: map[string]struct {
			out string
			err error
		}{
			"/usr/bin/rg --version": {
				out: "\x1b[32mripgrep 14.1.1\x1b[0m\n-SIMD -AVX",
			},
			"/usr/bin/go --version": {
				out: "unknown flag: --version",
				err: errors.New("exit 2"),
			},
			"/usr/bin/go version": {
				out: "go version go1.27.5 darwin/arm64",
			},
			"/usr/bin/k9s version": {
				out: " ____  __.________\n|    |/ _/   __   \\\nVersion:    v0.32.7\nCommit:     abc123",
			},
			"/usr/bin/kubectl version": {
				out: "Client Version: v1.32.0\nKustomize Version: v5.5.0",
				err: errors.New("connection refused"),
			},
			"/usr/bin/weird -V": {
				out: "weird 2.0.1",
			},
		},
	}

	m := &envkit.Manager{
		Runner: stub,
		LookPath: func(bin string) (string, error) {
			if bin == "missing" {
				return "", os.ErrNotExist
			}
			return "/usr/bin/" + bin, nil
		},
	}

	pkgs := []packages.Package{
		{Name: "ripgrep", Executable: "rg", Provider: "brew"},
		{Name: "golang", Executable: "go", Provider: "asdf"},
		{Name: "k9s", Executable: "k9s", Provider: "brew"},
		{Name: "kubectl", Executable: "kubectl", Provider: "asdf"},
		{Name: "weird", Executable: "weird", Provider: "brew"},
		{Name: "missing", Executable: "missing", Provider: "brew"},
	}

	results := m.Inspect(context.Background(), pkgs)
	if len(results) != len(pkgs) {
		t.Fatalf("got %d results, want %d", len(results), len(pkgs))
	}

	want := []struct {
		inPath bool
		path   string
		ver    string
	}{
		{true, "/usr/bin/rg", "ripgrep 14.1.1"},
		{true, "/usr/bin/go", "go version go1.27.5 darwin/arm64"},
		{true, "/usr/bin/k9s", "Version: v0.32.7"},
		{true, "/usr/bin/kubectl", "Client Version: v1.32.0"},
		{true, "/usr/bin/weird", "weird 2.0.1"},
		{false, "", ""},
	}
	for i, w := range want {
		r := results[i]
		if r.InPath != w.inPath || r.Path != w.path || r.InstalledVersion != w.ver {
			t.Errorf("results[%d] (%s) = {InPath:%v Path:%q Ver:%q}, want {InPath:%v Path:%q Ver:%q}",
				i, r.Package.Name, r.InPath, r.Path, r.InstalledVersion, w.inPath, w.path, w.ver)
		}
	}
}
