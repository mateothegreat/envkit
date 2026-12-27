package main

import (
	"bytes"
	"os"
	"runtime/debug"
	"strings"
	"testing"
)

func TestVersionFlag(t *testing.T) {
	old := version
	version = "v9.9.9"
	t.Cleanup(func() { version = old })

	for _, flag := range []string{"--version", "-v"} {
		var out bytes.Buffer
		cmd := newRootCmd()
		cmd.SetOut(&out)
		cmd.SetArgs([]string{flag})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("%s: %v", flag, err)
		}
		if got := strings.TrimSpace(out.String()); got != "envkit v9.9.9" {
			t.Fatalf("%s printed %q", flag, got)
		}
	}
}

func TestVersionFromBuildInfo(t *testing.T) {
	cases := []struct {
		name string
		info debug.BuildInfo
		want string
	}{
		{"module version", debug.BuildInfo{Main: debug.Module{Version: "v1.2.3"}}, "v1.2.3"},
		{"no vcs", debug.BuildInfo{Main: debug.Module{Version: "(devel)"}}, "dev"},
		{"clean commit", debug.BuildInfo{Settings: []debug.BuildSetting{
			{Key: "vcs.revision", Value: "3ca3172abcdef"},
			{Key: "vcs.modified", Value: "false"},
		}}, "dev (3ca3172)"},
		{"dirty commit", debug.BuildInfo{Settings: []debug.BuildSetting{
			{Key: "vcs.revision", Value: "3ca3172abcdef"},
			{Key: "vcs.modified", Value: "true"},
		}}, "dev (3ca3172-dirty)"},
	}
	for _, c := range cases {
		if got := versionFromBuildInfo(&c.info); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestConfigPathCommand(t *testing.T) {
	dir := t.TempDir()
	file := dir + "/packages.yaml"
	if err := os.WriteFile(file, []byte("packages: []\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ENVKIT_PATH", dir)

	var out bytes.Buffer
	cmd := newRootCmd()
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"config", "path"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	for _, want := range []string{
		"path: " + file + " (found)",
		"--config flag      (not set)",
		"ENVKIT_PATH",
		file + "  found  <- used",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in:\n%s", want, got)
		}
	}

	// --quiet prints only the path; a missing --config file is still reported.
	out.Reset()
	cmd = newRootCmd()
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"config", "path", "-q", "-c", dir + "/nope.yaml"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(out.String()) != dir+"/nope.yaml" {
		t.Fatalf("quiet output = %q", out.String())
	}
}
