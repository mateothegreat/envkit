package envkit

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/mateothegreat/envkit/envkit/conf"
	"github.com/mateothegreat/envkit/envkit/dotfiles"
	"github.com/mateothegreat/envkit/envkit/packages"
	"github.com/mateothegreat/go-config/config"
	"github.com/mateothegreat/go-config/plugins/sources"
)

// AuthConfig holds authentication and SSH-related settings.
type AuthConfig struct {
	// SSHKeys lists SSH key paths for Git operations.
	SSHKeys []string `yaml:"ssh_keys,omitempty"`

	// KnownHosts specifies a custom known_hosts file path.
	KnownHosts string `yaml:"known_hosts,omitempty"`

	// GitUser is the Git user identity (email).
	GitUser string `yaml:"git_user,omitempty"`

	// GitName is the Git user name.
	GitName string `yaml:"git_name,omitempty"`
}

// BaseConfig is the root configuration structure combining auth, packages, and
// dotfiles into a single consolidated schema.
type BaseConfig struct {
	// Auth contains authentication and SSH settings.
	Auth AuthConfig `yaml:"auth,omitempty"`

	// InstallPath is the default installation directory for packages.
	InstallPath string `yaml:"install_path,omitempty"`

	// Packages is the list of package entries (from packages.yaml).
	Packages []packages.Package `yaml:"packages,omitempty"`

	// Dotfiles is the list of dotfile entries (from dotfiles.yaml).
	Dotfiles []dotfiles.Dotfile `yaml:"dotfiles,omitempty"`
}

// LoadBaseConfig loads the base configuration with optional auth settings from
// a primary config file, then merges in additional packages and dotfiles
// configurations from optional secondary files.
//
// Priority order (later overrides earlier):
// 1. baseConfigFile (primary, includes auth + packages + dotfiles)
// 2. packagesFile (optional packages.yaml)
// 3. dotfilesFile (optional dotfiles.yaml)
//
// When secondary files are provided, their entries are merged into the base
// config, with duplicates (by label) replaced by the later source.
func LoadBaseConfig(
	ctx context.Context,
	baseConfigFile string,
	packagesFile, dotfilesFile string,
) (*BaseConfig, error) {
	if baseConfigFile == "" {
		return nil, fmt.Errorf("base config file path required")
	}

	cfg := &BaseConfig{}

	// Load from base config first
	err := config.LoadWithPlugins(
		config.FromYAML(sources.YAMLOpts{
			Paths:    []string{filepath.Dir(baseConfigFile)},
			Filename: filepath.Base(baseConfigFile),
		}),
		config.FromEnv(sources.EnvOpts{}),
	).Build(cfg)
	if err != nil {
		// If base config doesn't exist, start with empty config
		if os.IsNotExist(err) {
			cfg = &BaseConfig{}
		} else {
			return nil, fmt.Errorf("load base config from %s: %w", baseConfigFile, err)
		}
	}

	// Merge packages from optional secondary file
	if packagesFile != "" {
		pkgCfg := &Config{}
		err := config.LoadWithPlugins(
			config.FromYAML(sources.YAMLOpts{
				Paths:    []string{filepath.Dir(packagesFile)},
				Filename: filepath.Base(packagesFile),
			}),
			config.FromEnv(sources.EnvOpts{}),
		).Build(pkgCfg)
		if err != nil && !os.IsNotExist(err) {
			return nil, fmt.Errorf("load packages config from %s: %w", packagesFile, err)
		}
		if err == nil {
			cfg.Packages = mergePackages(cfg.Packages, pkgCfg.Packages)
			// Inherit install path if not set in base
			if cfg.InstallPath == "" && pkgCfg.InstallPath != "" {
				cfg.InstallPath = pkgCfg.InstallPath
			}
		}
	}

	// Merge dotfiles from optional secondary file
	if dotfilesFile != "" {
		dotCfg := &struct {
			Dotfiles []dotfiles.Dotfile `yaml:"dotfiles"`
		}{}
		err := config.LoadWithPlugins(
			config.FromYAML(sources.YAMLOpts{
				Paths:    []string{filepath.Dir(dotfilesFile)},
				Filename: filepath.Base(dotfilesFile),
			}),
			config.FromEnv(sources.EnvOpts{})).Build(dotCfg)
		if err != nil && !os.IsNotExist(err) {
			return nil, fmt.Errorf("load dotfiles config from %s: %w", dotfilesFile, err)
		}
		if err == nil {
			cfg.Dotfiles = mergeDotfiles(cfg.Dotfiles, dotCfg.Dotfiles)
		}
	}

	return cfg, nil
}

// mergePackages combines two package slices, with later entries overriding
// earlier ones by label (name or executable).
func mergePackages(base, overlay []packages.Package) []packages.Package {
	// Build lookup by label for efficient merging
	lookup := make(map[string]packages.Package)
	for _, p := range base {
		lookup[p.Label()] = p
	}

	// Apply overlay, replacing or adding entries
	for _, p := range overlay {
		lookup[p.Label()] = p
	}

	// Reconstruct merged slice, preserving base order then appending new
	result := make([]packages.Package, 0, len(lookup))
	seen := make(map[string]bool)

	// First pass: keep base order
	for _, p := range base {
		label := p.Label()
		if !seen[label] {
			result = append(result, lookup[label])
			seen[label] = true
		}
	}

	// Second pass: append overlay entries not in base
	for _, p := range overlay {
		label := p.Label()
		if !seen[label] {
			result = append(result, lookup[label])
			seen[label] = true
		}
	}

	return result
}

// mergeDotfiles combines two dotfile slices, with later entries overriding
// earlier ones by name.
func mergeDotfiles(base, overlay []dotfiles.Dotfile) []dotfiles.Dotfile {
	// Build lookup by name for efficient merging
	lookup := make(map[string]dotfiles.Dotfile)
	for _, d := range base {
		lookup[d.Name] = d
	}

	// Apply overlay, replacing or adding entries
	for _, d := range overlay {
		lookup[d.Name] = d
	}

	// Reconstruct merged slice, preserving base order then appending new
	result := make([]dotfiles.Dotfile, 0, len(lookup))
	seen := make(map[string]bool)

	// First pass: keep base order
	for _, d := range base {
		if !seen[d.Name] {
			result = append(result, lookup[d.Name])
			seen[d.Name] = true
		}
	}

	// Second pass: append overlay entries not in base
	for _, d := range overlay {
		if !seen[d.Name] {
			result = append(result, lookup[d.Name])
			seen[d.Name] = true
		}
	}

	return result
}

// ToConfig converts BaseConfig into a Config for compatibility with existing
// code that expects the packages manifest structure.
func (bc *BaseConfig) ToConfig() *conf.Config {
	return &conf.Config{
		Debug:        false,
		Verbose:      false,
		LogLevel:     "info",
		PackagesPath: "~/.config/envkit/packages.yaml",
		DotfilesPath: "~/.config/envkit/dotfiles.yaml",
		Packages:     &packages.Config{Packages: bc.Packages},
		Dotfiles:     &dotfiles.Config{Dotfiles: bc.Dotfiles},
	}
}

// ToBaseConfig converts a Config into a BaseConfig with optional auth settings.
func (c *Config) ToBaseConfig(auth *AuthConfig) *BaseConfig {
	return &BaseConfig{
		InstallPath: c.InstallPath,
		Packages:    c.Packages,
		Dotfiles:    c.Dotfiles,
	}
}
