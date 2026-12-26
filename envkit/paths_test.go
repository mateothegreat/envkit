package envkit

import (
	"os"
	"path/filepath"
	"testing"
)

func touchFile(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("---\nplugins: []\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestResolvePackagesFilePrecedence(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	proj := filepath.Join(home, "workspace", "myproj")
	sub := filepath.Join(proj, "cmd", "api")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}

	xdgCfg := filepath.Join(home, ".config", "envkit", "packages.yaml")
	homeDot := filepath.Join(home, ".envkit", "packages.yaml")
	projDot := filepath.Join(proj, ".envkit", "packages.yaml")
	envDir := filepath.Join(root, "env-dir")
	envFile := filepath.Join(envDir, "packages.yaml")
	cfgDir := filepath.Join(root, "cfg-dir")
	cfgFile := filepath.Join(cfgDir, "packages.yaml")
	explicitFile := filepath.Join(root, "explicit.yaml")

	for _, f := range []string{xdgCfg, homeDot, projDot, envFile, cfgFile, explicitFile} {
		touchFile(t, f)
	}

	// 1. --file wins over everything.
	got := ResolvePackagesFile(PathOptions{
		FileFlag:   explicitFile,
		ConfigFlag: cfgDir,
		EnvPath:    envDir,
		CWD:        sub,
		HomeDir:    home,
	})
	if got != explicitFile {
		t.Fatalf("--file precedence = %q, want %q", got, explicitFile)
	}

	// 2. --config (directory) wins over ENVKIT_PATH and default search.
	got = ResolvePackagesFile(PathOptions{
		ConfigFlag: cfgDir,
		EnvPath:    envDir,
		CWD:        sub,
		HomeDir:    home,
	})
	if got != cfgFile {
		t.Fatalf("--config dir precedence = %q, want %q", got, cfgFile)
	}

	// 2b. --config pointing directly at a YAML file uses that file.
	got = ResolvePackagesFile(PathOptions{
		ConfigFlag: explicitFile,
		EnvPath:    envDir,
		CWD:        sub,
		HomeDir:    home,
	})
	if got != explicitFile {
		t.Fatalf("--config file precedence = %q, want %q", got, explicitFile)
	}

	// 3. ENVKIT_PATH wins over default search (and expands ~).
	tildeEnv := filepath.Join(home, "dotfiles", "envkit")
	tildeEnvFile := filepath.Join(tildeEnv, "packages.yaml")
	touchFile(t, tildeEnvFile)
	got = ResolvePackagesFile(PathOptions{
		EnvPath: "~/dotfiles/envkit",
		CWD:     sub,
		HomeDir: home,
	})
	if got != tildeEnvFile {
		t.Fatalf("ENVKIT_PATH precedence = %q, want %q", got, tildeEnvFile)
	}
}

func TestResolvePackagesFileRecursiveUpwardAndFallbacks(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	proj := filepath.Join(home, "workspace", "myproj")
	sub := filepath.Join(proj, "a", "b", "c")
	outside := filepath.Join(root, "outside", "nested")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}

	xdgFile := filepath.Join(home, ".config", "envkit", "packages.yaml")
	homeDotFile := filepath.Join(home, ".envkit", "packages.yaml")
	projDotFile := filepath.Join(proj, ".envkit", "packages.yaml")
	cwdDotFile := filepath.Join(sub, ".envkit", "packages.yaml")
	cwdLegacyFile := filepath.Join(outside, "packages.yaml")

	// Start with only legacy ./packages.yaml in cwd.
	touchFile(t, cwdLegacyFile)
	if got := ResolvePackagesFile(PathOptions{CWD: outside, HomeDir: home}); got != cwdLegacyFile {
		t.Fatalf("legacy cwd fallback = %q, want %q", got, cwdLegacyFile)
	}

	// Add ~/.config/envkit/packages.yaml -> discovered from anywhere.
	touchFile(t, xdgFile)
	if got := ResolvePackagesFile(PathOptions{CWD: sub, HomeDir: home}); got != xdgFile {
		t.Fatalf("~/.config/envkit discovery = %q, want %q", got, xdgFile)
	}
	if got := ResolvePackagesFile(PathOptions{CWD: outside, HomeDir: home}); got != xdgFile {
		t.Fatalf("~/.config/envkit from outside home = %q, want %q", got, xdgFile)
	}

	// Add ~/.envkit/packages.yaml -> takes precedence over ~/.config/envkit.
	touchFile(t, homeDotFile)
	if got := ResolvePackagesFile(PathOptions{CWD: sub, HomeDir: home}); got != homeDotFile {
		t.Fatalf("~/.envkit discovery = %q, want %q", got, homeDotFile)
	}
	if got := ResolvePackagesFile(PathOptions{CWD: outside, HomeDir: home}); got != homeDotFile {
		t.Fatalf("~/.envkit from outside home = %q, want %q", got, homeDotFile)
	}

	// Add ancestor project/.envkit/packages.yaml -> found recursively walking up from sub!
	touchFile(t, projDotFile)
	if got := ResolvePackagesFile(PathOptions{CWD: sub, HomeDir: home}); got != projDotFile {
		t.Fatalf("recursive upward .envkit = %q, want %q", got, projDotFile)
	}
	if got := ResolveConfigDir(PathOptions{CWD: sub, HomeDir: home}); got != filepath.Dir(projDotFile) {
		t.Fatalf("ResolveConfigDir upward = %q, want %q", got, filepath.Dir(projDotFile))
	}

	// Add ./.envkit/packages.yaml directly in sub -> nearest .envkit wins over ancestor!
	touchFile(t, cwdDotFile)
	if got := ResolvePackagesFile(PathOptions{CWD: sub, HomeDir: home}); got != cwdDotFile {
		t.Fatalf("nearest ./.envkit = %q, want %q", got, cwdDotFile)
	}
}

func TestPackagesFileCandidates(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	cwd := filepath.Join(root, "work", "proj")
	for _, d := range []string{home, cwd, filepath.Join(home, ".config", "envkit")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	xdgFile := filepath.Join(home, ".config", "envkit", DefaultPackagesFile)
	if err := os.WriteFile(xdgFile, []byte("plugins: []\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Default search: the only existing file is selected and marked found.
	opts := PathOptions{CWD: cwd, HomeDir: home}
	resolved, cands := PackagesFileCandidates(opts)
	if resolved != xdgFile || resolved != ResolvePackagesFile(opts) {
		t.Fatalf("resolved = %q, want %q", resolved, xdgFile)
	}
	selected := 0
	for _, c := range cands {
		if c.Selected {
			selected++
			if c.Path != xdgFile || !c.Found || c.Source != "search" {
				t.Fatalf("unexpected selected candidate: %+v", c)
			}
		} else if c.Found {
			t.Fatalf("unexpected found candidate: %+v", c)
		}
	}
	if selected != 1 {
		t.Fatalf("want exactly 1 selected candidate, got %d", selected)
	}
	if cands[0].Source != "--file" || cands[0].Path != "" {
		t.Fatalf("unset --file must be listed with an empty path: %+v", cands[0])
	}

	// An explicit --file wins even when the file does not exist.
	missing := filepath.Join(root, "nope.yaml")
	resolved, cands = PackagesFileCandidates(PathOptions{FileFlag: missing, CWD: cwd, HomeDir: home})
	if resolved != missing || !cands[0].Selected || cands[0].Found {
		t.Fatalf("--file candidate = %+v (resolved %q)", cands[0], resolved)
	}
}
