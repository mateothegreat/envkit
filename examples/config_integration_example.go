// Package examples demonstrates usage of the go-config integration.
package examples

import (
	"context"
	"fmt"
	"log"

	"github.com/mateothegreat/envkit/envkit"
)

// ExampleLoadConsolidatedConfig demonstrates loading a single consolidated config file.
func ExampleLoadConsolidatedConfig() {
	cfg, err := envkit.LoadBaseConfig(
		context.Background(),
		"~/.config/envkit/config.yaml", // base (includes auth + packages + dotfiles)
		"",                             // no separate packages file
		"",                             // no separate dotfiles file
	)
	if err != nil {
		log.Fatalf("Failed to load config: %v", err)
	}

	fmt.Printf("Loaded config with %d packages and %d dotfiles\n", len(cfg.Packages), len(cfg.Dotfiles))
	fmt.Printf("SSH keys: %v\n", cfg.Auth.SSHKeys)
}

// ExampleMergeMultipleConfigs demonstrates loading and merging multiple config files.
func ExampleMergeMultipleConfigs() {
	cfg, err := envkit.LoadBaseConfig(
		context.Background(),
		"~/.config/envkit/config.yaml",   // base (auth + initial packages/dotfiles)
		"~/.config/envkit/packages.yaml", // merge packages (overrides by label)
		"~/.config/envkit/dotfiles.yaml", // merge dotfiles (overrides by name)
	)
	if err != nil {
		log.Fatalf("Failed to load config: %v", err)
	}

	// Later configs override earlier ones
	// Example: if packages.yaml has jq@1.7.1 and config.yaml has jq@1.7.0,
	// the result will have jq@1.7.1 (packages.yaml wins)

	fmt.Printf("Auth Git User: %s\n", cfg.Auth.GitUser)
	for _, pkg := range cfg.Packages {
		fmt.Printf("  - %s (%s) v%s\n", pkg.Label(), pkg.Provider, pkg.VersionOrLatest())
	}
}

// ExampleLoadPackagesWithAuth demonstrates loading packages while preserving auth.
func ExampleLoadPackagesWithAuth() {
	// Load auth from somewhere (e.g., base config or environment)
	auth := &envkit.AuthConfig{
		SSHKeys: []string{"~/.ssh/id_rsa", "~/.ssh/id_ed25519"},
		GitUser: "developer@example.com",
		GitName: "Developer Name",
	}

	// Load packages config and merge with auth
	cfg, err := envkit.LoadPackagesConfig(
		context.Background(),
		"packages.yaml",
		auth,
	)
	if err != nil {
		log.Fatalf("Failed to load packages config: %v", err)
	}

	fmt.Printf("Git User: %s <%s>\n", cfg.Auth.GitName, cfg.Auth.GitUser)
	fmt.Printf("Packages to install: %d\n", len(cfg.Packages))
}

// ExampleLoadDotfilesWithAuth demonstrates loading dotfiles while preserving auth.
func ExampleLoadDotfilesWithAuth() {
	auth := &envkit.AuthConfig{
		SSHKeys: []string{"~/.ssh/id_rsa"},
	}

	cfg, err := envkit.LoadDotfilesConfig(
		context.Background(),
		"dotfiles.yaml",
		auth,
	)
	if err != nil {
		log.Fatalf("Failed to load dotfiles config: %v", err)
	}

	for _, dot := range cfg.Dotfiles {
		fmt.Printf("%s: %s -> %s\n", dot.Name, dot.Source, dot.Target)
	}
}

// ExampleConvertBetweenFormats demonstrates converting between BaseConfig and Config.
func ExampleConvertBetweenFormats() {
	// Create a BaseConfig (new unified format)
	baseCfg := &envkit.BaseConfig{
		Auth: envkit.AuthConfig{
			GitUser: "user@example.com",
			GitName: "User Name",
		},
		InstallPath: "~/.local/bin",
		Packages: []envkit.Package{
			{Name: "jq", Provider: "brew", Version: "1.7.1"},
		},
	}

	// Convert to old Config format (for compatibility)
	cfg := baseCfg.ToConfig()
	fmt.Printf("Converted to Config with %d packages\n", len(cfg.Packages))

	// Convert back to BaseConfig with auth
	auth := &envkit.AuthConfig{
		GitUser: "user@example.com",
	}
	baseCfg2 := cfg.ToBaseConfig(auth)
	fmt.Printf("Converted back to BaseConfig with auth: %s\n", baseCfg2.Auth.GitUser)
}

// ExampleMergingBehavior shows how package and dotfile merging works.
func ExampleMergingBehavior() {
	// When merging configs:
	// 1. Base config is loaded first
	// 2. Packages config is merged (later overrides earlier by label)
	// 3. Dotfiles config is merged (later overrides earlier by name)
	//
	// Example:
	//   Base:      jq@1.7.0, ripgrep
	//   Packages:  jq@1.7.1 (override), fzf (new)
	//   Result:    jq@1.7.1, ripgrep, fzf

	cfg, err := envkit.LoadBaseConfig(
		context.Background(),
		"config.yaml",   // has jq@1.7.0
		"packages.yaml", // has jq@1.7.1, fzf
		"dotfiles.yaml", // has bashrc (updated), zshrc (new)
	)
	if err != nil {
		log.Fatalf("Failed to load config: %v", err)
	}

	// jq will be v1.7.1 (from packages.yaml, overrides config.yaml)
	// fzf will be added (from packages.yaml)
	// ripgrep will be preserved (from config.yaml, not in packages.yaml)

	for _, pkg := range cfg.Packages {
		fmt.Printf("Package: %s@%s\n", pkg.Label(), pkg.VersionOrLatest())
	}

	for _, dot := range cfg.Dotfiles {
		fmt.Printf("Dotfile: %s\n", dot.Name)
	}
}

// ExampleErrorHandling demonstrates error handling in config loading.
func ExampleErrorHandling() {
	cfg, err := envkit.LoadBaseConfig(
		context.Background(),
		"nonexistent.yaml", // This will fail
		"",
		"",
	)

	if err != nil {
		// Error will be wrapped with context:
		// "load base config from nonexistent.yaml: stat: no such file or directory"
		fmt.Printf("Error: %v\n", err)
		return
	}

	fmt.Printf("Successfully loaded config with %d packages\n", len(cfg.Packages))
}
