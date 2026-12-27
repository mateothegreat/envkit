package envkit

import (
	"context"
	"os"
	"testing"

	"github.com/mateothegreat/envkit/envkit/dotfiles"
	"github.com/mateothegreat/envkit/envkit/packages"
)

// TestLoadBaseConfig tests loading a consolidated base configuration.
func TestLoadBaseConfig(t *testing.T) {
	// Create a temporary base config file
	baseConfigPath := t.TempDir() + "/config.yaml"
	baseConfigContent := `
auth:
  ssh_keys:
    - ~/.ssh/id_rsa
    - ~/.ssh/id_ed25519
  known_hosts: ~/.ssh/known_hosts
  git_user: "user@example.com"
  git_name: "Example User"

install_path: ~/.local/bin

packages:
  - name: jq
    provider: brew
    version: "1.7.1"
  - name: ripgrep
    executable: rg
    provider: brew

dotfiles:
  - name: bashrc
    source: ~/dotfiles/bashrc
    target: ~/.bashrc
    link: true
`

	if err := os.WriteFile(baseConfigPath, []byte(baseConfigContent), 0644); err != nil {
		t.Fatalf("failed to write base config: %v", err)
	}

	// Load the config
	cfg, err := LoadBaseConfig(context.Background(), baseConfigPath, "", "")
	if err != nil {
		t.Fatalf("failed to load base config: %v", err)
	}

	// Verify auth config
	if len(cfg.Auth.SSHKeys) != 2 {
		t.Errorf("expected 2 SSH keys, got %d", len(cfg.Auth.SSHKeys))
	}
	if cfg.Auth.GitName != "Example User" {
		t.Errorf("expected git name 'Example User', got '%s'", cfg.Auth.GitName)
	}

	// Verify install path
	if cfg.InstallPath != "~/.local/bin" {
		t.Errorf("expected install path '~/.local/bin', got '%s'", cfg.InstallPath)
	}

	// Verify packages
	if len(cfg.Packages) != 2 {
		t.Errorf("expected 2 packages, got %d", len(cfg.Packages))
	}
	if cfg.Packages[0].Label() != "jq" {
		t.Errorf("expected first package label 'jq', got '%s'", cfg.Packages[0].Label())
	}

	// Verify dotfiles
	if len(cfg.Dotfiles) != 1 {
		t.Errorf("expected 1 dotfile, got %d", len(cfg.Dotfiles))
	}
	if cfg.Dotfiles[0].Name != "bashrc" {
		t.Errorf("expected dotfile name 'bashrc', got '%s'", cfg.Dotfiles[0].Name)
	}
}

// TestMergePackages tests merging two package lists.
func TestMergePackages(t *testing.T) {
	base := []packages.Package{
		{Name: "jq", Provider: "brew", Version: "1.7.0"},
		{Name: "ripgrep", Provider: "brew"},
	}

	overlay := []packages.Package{
		{Name: "jq", Provider: "brew", Version: "1.7.1"}, // Override
		{Name: "fzf", Provider: "brew"},                  // New entry
	}

	merged := mergePackages(base, overlay)

	if len(merged) != 3 {
		t.Errorf("expected 3 packages after merge, got %d", len(merged))
	}

	// Check that jq was updated
	var jq *packages.Package
	for i := range merged {
		if merged[i].Name == "jq" {
			jq = &merged[i]
			break
		}
	}
	if jq == nil {
		t.Fatal("jq package not found in merged list")
	}
	if jq.Version != "1.7.1" {
		t.Errorf("expected jq version '1.7.1', got '%s'", jq.Version)
	}

	// Check that ripgrep is preserved
	var rg *packages.Package
	for i := range merged {
		if merged[i].Name == "ripgrep" {
			rg = &merged[i]
			break
		}
	}
	if rg == nil {
		t.Fatal("ripgrep package not found in merged list")
	}

	// Check that fzf is added
	var fzf *packages.Package
	for i := range merged {
		if merged[i].Name == "fzf" {
			fzf = &merged[i]
			break
		}
	}
	if fzf == nil {
		t.Fatal("fzf package not found in merged list")
	}
}

// TestMergeDotfiles tests merging two dotfile lists.
func TestMergeDotfiles(t *testing.T) {
	base := []dotfiles.Dotfile{
		{Name: "bashrc", Source: "~/dotfiles/bashrc", Target: "~/.bashrc", Link: true},
		{Name: "vimrc", Source: "~/dotfiles/vimrc", Target: "~/.vimrc", Link: true},
	}

	overlay := []dotfiles.Dotfile{
		{Name: "bashrc", Source: "~/new/bashrc", Target: "~/.bashrc", Link: true},   // Override
		{Name: "zshrc", Source: "~/dotfiles/zshrc", Target: "~/.zshrc", Link: true}, // New
	}

	merged := mergeDotfiles(base, overlay)

	if len(merged) != 3 {
		t.Errorf("expected 3 dotfiles after merge, got %d", len(merged))
	}

	// Check that bashrc was updated
	var bashrc *dotfiles.Dotfile
	for i := range merged {
		if merged[i].Name == "bashrc" {
			bashrc = &merged[i]
			break
		}
	}
	if bashrc == nil {
		t.Fatal("bashrc dotfile not found in merged list")
	}
	if bashrc.Source != "~/new/bashrc" {
		t.Errorf("expected bashrc source '~/new/bashrc', got '%s'", bashrc.Source)
	}

	// Check that vimrc is preserved
	var vimrc *dotfiles.Dotfile
	for i := range merged {
		if merged[i].Name == "vimrc" {
			vimrc = &merged[i]
			break
		}
	}
	if vimrc == nil {
		t.Fatal("vimrc dotfile not found in merged list")
	}

	// Check that zshrc is added
	var zshrc *dotfiles.Dotfile
	for i := range merged {
		if merged[i].Name == "zshrc" {
			zshrc = &merged[i]
			break
		}
	}
	if zshrc == nil {
		t.Fatal("zshrc dotfile not found in merged list")
	}
}

// TestToConfig tests conversion from BaseConfig to Config.
func TestToConfig(t *testing.T) {
	bc := &BaseConfig{
		InstallPath: "~/.local/bin",
		Packages: []packages.Package{
			{Name: "jq", Provider: "brew"},
		},
		Dotfiles: []dotfiles.Dotfile{
			{Name: "bashrc", Source: "~/dotfiles/bashrc", Target: "~/.bashrc"},
		},
	}

	cfg := bc.ToConfig()

	if cfg.InstallPath != bc.InstallPath {
		t.Errorf("install path mismatch")
	}
	if len(cfg.Packages) != 1 {
		t.Errorf("expected 1 package, got %d", len(cfg.Packages))
	}
	if len(cfg.Dotfiles) != 1 {
		t.Errorf("expected 1 dotfile, got %d", len(cfg.Dotfiles))
	}
}

// TestToBaseConfig tests conversion from Config to BaseConfig.
func TestToBaseConfig(t *testing.T) {
	cfg := &Config{
		InstallPath: "~/.local/bin",
		Packages: []packages.Package{
			{Name: "jq", Provider: "brew"},
		},
		Dotfiles: []dotfiles.Dotfile{
			{Name: "bashrc", Source: "~/dotfiles/bashrc", Target: "~/.bashrc"},
		},
	}

	auth := &AuthConfig{
		GitUser: "user@example.com",
		GitName: "Example User",
	}

	bc := cfg.ToBaseConfig(auth)

	if bc.InstallPath != cfg.InstallPath {
		t.Errorf("install path mismatch")
	}
	if len(bc.Packages) != 1 {
		t.Errorf("expected 1 package, got %d", len(bc.Packages))
	}
	if len(bc.Dotfiles) != 1 {
		t.Errorf("expected 1 dotfile, got %d", len(bc.Dotfiles))
	}
	if bc.Auth.GitName != "Example User" {
		t.Errorf("auth not properly set")
	}
}
