package providers_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/mateothegreat/envkit/envkit"
	"github.com/mateothegreat/envkit/envkit/packages"
	"github.com/mateothegreat/envkit/envkit/providers"
)

type versionFakeRunner struct {
	mu      sync.Mutex
	outputs map[string]string
	calls   map[string]int
}

func (f *versionFakeRunner) Run(_ context.Context, name string, args ...string) (string, error) {
	key := name + " " + strings.Join(args, " ")
	f.mu.Lock()
	f.calls[key]++
	out := f.outputs[key]
	f.mu.Unlock()
	return out, nil
}

func TestTier1ProviderInstalledVersions(t *testing.T) {
	runner := &versionFakeRunner{
		calls: make(map[string]int),
		outputs: map[string]string{
			"brew list --versions":          "ripgrep 14.1.0 14.1.1\nkube-capacity 0.7.4\n",
			"brew list --cask --versions":   "ghostty 1.1.3\n",
			"asdf current":                  "golang          1.27.5          /Users/me/.tool-versions\nopentofu        ______          No version is set\n",
			"uv tool list":                  "httptap v0.1.0\n- httptap\n",
			"pip3 list --format=freeze":     "pre-commit==4.0.1\nrequests==2.32.3\n",
			"port installed":                "  ffmpeg @7.1_0+gpl2 (active)\n  curl @8.11.0_0\n",
			"helm plugin list":              "NAME\tVERSION\tDESCRIPTION\ndiff\t3.9.14\tPreview helm upgrade changes as a diff\n",
			"npm list -g --depth=0 --json":  `{"dependencies":{"@opencode/cli":{"version":"0.4.2"}}}`,
			"pnpm list -g --depth=0 --json": `[{"dependencies":{"vercel":{"version":"37.2.0"}}}]`,
		},
	}

	tmpGit := t.TempDir()
	runner.outputs["git -C "+tmpGit+" describe --tags --always --abbrev=0"] = "v1.2.3\n"

	mgr := &envkit.Manager{
		Runner:    runner,
		Providers: providers.All(),
		Workers:   4,
	}

	pkgs := []packages.Package{
		{Name: "ripgrep", Provider: "brew"},
		{Name: "kube-capacity", Package: "robscott/tap/kube-capacity", Provider: "brew"},
		{Name: "ghostty", Provider: "brew", Cask: true},
		{Name: "golang", Provider: "asdf"},
		{Name: "opentofu", Provider: "asdf"},
		{Name: "httptap", Package: "httptap[completion]", Provider: "uvx"},
		{Name: "pre-commit", Package: "pre_commit", Provider: "pip"},
		{Name: "ffmpeg", Package: "ffmpeg +gpl2", Provider: "macports"},
		{Name: "diff", Provider: "helm"},
		{Name: "@opencode/cli", Package: "@opencode/cli", Provider: "npm"},
		{Name: "vercel", Package: "vercel", Provider: "pnpm"},
		{Name: "fzf-tab", Provider: "git", Save: true, Target: tmpGit},
	}

	got := mgr.InstalledVersions(context.Background(), pkgs)

	want := map[string]string{
		"ripgrep":       "14.1.1",
		"kube-capacity": "0.7.4",
		"ghostty":       "1.1.3",
		"golang":        "1.27.5",
		"httptap":       "0.1.0",
		"pre-commit":    "4.0.1",
		"ffmpeg":        "7.1_0",
		"diff":          "3.9.14",
		"@opencode/cli": "0.4.2",
		"vercel":        "37.2.0",
		"fzf-tab":       "1.2.3",
	}
	for k, wv := range want {
		if got[k] != wv {
			t.Errorf("version[%q] = %q, want %q", k, got[k], wv)
		}
	}
	if got["opentofu"] != "" {
		t.Errorf("expected empty version for unset asdf tool opentofu, got %q", got["opentofu"])
	}
	// Verify brew list --versions was memoized (called only once despite 2 formulae!).
	if runner.calls["brew list --versions"] != 1 {
		t.Errorf(
			"expected brew list --versions called once, got %d",
			runner.calls["brew list --versions"],
		)
	}
}

func TestShortVersionAndTier2ResolveVersion(t *testing.T) {
	cases := map[string]string{
		"ripgrep 14.1.1 (rev 4649aa9707)": "14.1.1",
		"Client Version: v1.32.0":         "1.32.0",
		"fzf 0.56.3-rc1 (brew)":           "0.56.3-rc1",
		"2.0.7":                           "2.0.7",
		"":                                "",
	}
	for in, want := range cases {
		if got := packages.ShortVersion(in); got != want {
			t.Errorf("ShortVersion(%q) = %q, want %q", in, got, want)
		}
	}

	// Tier 2 fallback: standalone github package probes executable via Manager.ResolveVersion.
	dir := t.TempDir()
	fakeBin := filepath.Join(dir, "mygh")
	if err := os.WriteFile(
		fakeBin,
		[]byte("#!/bin/sh\necho 'mygh version v2.4.1'\n"),
		0o755,
	); err != nil {
		t.Fatal(err)
	}
	mgr := &envkit.Manager{
		Providers: providers.All(),
		LookPath: func(name string) (string, error) {
			if name == "mygh" {
				return fakeBin, nil
			}
			return "", os.ErrNotExist
		},
	}
	v := mgr.ResolveVersion(
		context.Background(),
		packages.Package{Name: "mygh", Executable: "mygh", Provider: "github"},
	)
	if v != "2.4.1" {
		t.Fatalf("ResolveVersion(github) = %q, want 2.4.1", v)
	}
}
