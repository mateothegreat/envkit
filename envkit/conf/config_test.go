package conf

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeTempFile(t *testing.T, dir, name, content string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestLoadOptionalPackagesAndDotfilesMissing(t *testing.T) {
	dir := t.TempDir()
	cfgPath := writeTempFile(t, dir, "config.yaml",
		"logLevel: info\npackagesPath: "+filepath.Join(dir, "missing-packages.yaml")+"\ndotfilesPath: "+filepath.Join(dir, "missing-dotfiles.yaml")+"\n",
	)

	cfg, err := Load(cfgPath, false)
	if err != nil {
		t.Fatalf("expected missing optional configs to succeed, got: %v", err)
	}
	if cfg.Packages != nil {
		t.Fatalf("expected nil Packages when file is missing, got: %+v", cfg.Packages)
	}
	if cfg.Dotfiles != nil {
		t.Fatalf("expected nil Dotfiles when file is missing, got: %+v", cfg.Dotfiles)
	}
}

func TestLoadValidatesPackagesWhenPresent(t *testing.T) {
	dir := t.TempDir()
	pkgsPath := writeTempFile(t, dir, "packages.yaml",
		"packages:\n  - name: jq\n    provider: brew\n  - name: jq\n    provider: brew\n",
	)
	cfgPath := writeTempFile(t, dir, "config.yaml",
		"packagesPath: "+pkgsPath+"\ndotfilesPath: "+filepath.Join(dir, "missing-dotfiles.yaml")+"\n",
	)

	_, err := Load(cfgPath, false)
	if err == nil || !strings.Contains(err.Error(), "duplicate package") {
		t.Fatalf("expected duplicate package validation error, got: %v", err)
	}
}

func TestLoadValidatesDotfilesWhenPresent(t *testing.T) {
	dir := t.TempDir()
	dotsPath := writeTempFile(t, dir, "dotfiles.yaml",
		"dotfiles:\n  - name: bad\n    provider: git\n    url: https://example.com/repo.git\n",
	)
	cfgPath := writeTempFile(t, dir, "config.yaml",
		"packagesPath: "+filepath.Join(dir, "missing-packages.yaml")+"\ndotfilesPath: "+dotsPath+"\n",
	)

	_, err := Load(cfgPath, false)
	if err == nil || !strings.Contains(err.Error(), "target is required") {
		t.Fatalf("expected dotfile validation error, got: %v", err)
	}
}

func TestLoadValidPackagesAndDotfiles(t *testing.T) {
	dir := t.TempDir()
	pkgsPath := writeTempFile(t, dir, "packages.yaml",
		"packages:\n  - name: jq\n    provider: brew\n",
	)
	dotsPath := writeTempFile(t, dir, "dotfiles.yaml",
		"dotfiles:\n  - name: my-dotfiles\n    provider: git\n    url: https://example.com/dots.git\n    target: ~/.dotfiles\n",
	)
	cfgPath := writeTempFile(t, dir, "config.yaml",
		"packagesPath: "+pkgsPath+"\ndotfilesPath: "+dotsPath+"\n",
	)

	cfg, err := Load(cfgPath, true)
	if err != nil {
		t.Fatalf("expected valid configs to load, got: %v", err)
	}
	if !cfg.Debug {
		t.Fatal("expected Debug=true")
	}
	if cfg.Packages == nil || len(cfg.Packages.Packages) != 1 {
		t.Fatalf("expected 1 package, got: %+v", cfg.Packages)
	}
	if cfg.Dotfiles == nil || len(cfg.Dotfiles.Dotfiles) != 1 {
		t.Fatalf("expected 1 dotfile, got: %+v", cfg.Dotfiles)
	}
}
