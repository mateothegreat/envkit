package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRootCmdConfigFlagAndEnvkitPath(t *testing.T) {
	dir1 := t.TempDir()
	dir2 := t.TempDir()
	yaml1 := "---\npackages:\n  - name: from-config\n    executable: sh\n    provider: brew\n    version: latest\n"
	yaml2 := "---\npackages:\n  - name: from-env\n    executable: sh\n    provider: brew\n    version: latest\n"
	if err := os.WriteFile(filepath.Join(dir1, "packages.yaml"), []byte(yaml1), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir2, "packages.yaml"), []byte(yaml2), 0o644); err != nil {
		t.Fatal(err)
	}

	// ENVKIT_PATH selects dir2/packages.yaml when no flag is given.
	t.Setenv("ENVKIT_PATH", dir2)
	var out bytes.Buffer
	cmd := newRootCmd()
	cmd.SetOut(&out)
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs([]string{"packages", "search"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("search with ENVKIT_PATH failed: %v", err)
	}
	if !strings.Contains(out.String(), "from-env") {
		t.Fatalf("expected from-env from ENVKIT_PATH, got:\n%s", out.String())
	}

	// Global --config overrides ENVKIT_PATH.
	out.Reset()
	cmd = newRootCmd()
	cmd.SetOut(&out)
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs([]string{"--config", dir1, "packages", "search"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("search with --config failed: %v", err)
	}
	if !strings.Contains(out.String(), "from-config") {
		t.Fatalf("expected from-config from --config, got:\n%s", out.String())
	}
}

func TestShellCompletionsGenerated(t *testing.T) {
	for _, shell := range []string{"zsh", "bash", "fish"} {
		var out bytes.Buffer
		cmd := newRootCmd()
		cmd.SetOut(&out)
		cmd.SetErr(&bytes.Buffer{})
		cmd.SetArgs([]string{"completion", shell})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("completion %s failed: %v", shell, err)
		}
		if out.Len() < 100 {
			t.Fatalf("expected completion script for %s, got %d bytes", shell, out.Len())
		}
	}
}

func TestGlobalDebugFlag(t *testing.T) {
	cmd := newRootCmd()
	f := cmd.PersistentFlags().Lookup("debug")
	if f == nil {
		t.Fatal("expected global --debug persistent flag on root command")
	}
	if f.Shorthand != "d" {
		t.Fatalf("expected -d shorthand for --debug, got %q", f.Shorthand)
	}

	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs([]string{"--debug", "config", "path", "--quiet"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("execute with --debug failed: %v", err)
	}
	if out.Len() == 0 {
		t.Fatal("expected config path output")
	}
}
