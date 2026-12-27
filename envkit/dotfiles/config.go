// Package dotfiles configuration loading and validation for standalone dotfiles.yaml.
package dotfiles

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// Config represents the top-level dotfiles configuration from standalone dotfiles.yaml.
type Config struct {
	Watch    bool           `yaml:"watch,omitempty"`
	Dotfiles []*Dotfile     `yaml:"dotfiles"`
	Vars     map[string]any `yaml:"vars,omitempty"`
}

const (
	// DefaultDotfilesFile is the default dotfiles configuration filename
	DefaultDotfilesFile = "dotfiles.yaml"
	// EnvPathVar is the environment variable for explicit path
	EnvPathVar = "ENVKIT_DOTFILES_PATH"
)

// PathCandidates returns search paths for dotfiles.yaml, similar to packages discovery.
// Order of precedence:
//  1. Explicit configPath (if provided)
//  2. ENVKIT_DOTFILES_PATH environment variable
//  3. ./.envkit/dotfiles.yaml (current directory)
//  4. ~/.envkit/dotfiles.yaml
//  5. ~/.config/envkit/dotfiles.yaml
func PathCandidates(configPath string) []string {
	var candidates []string

	// Explicit path takes precedence
	if configPath != "" {
		candidates = append(candidates, expandPath(configPath))
	}

	// Environment variable
	if envPath := os.Getenv(EnvPathVar); envPath != "" {
		candidates = append(candidates, expandPath(envPath))
	}

	// Project-local .envkit/dotfiles.yaml
	if cwd, err := os.Getwd(); err == nil {
		candidates = append(candidates, filepath.Join(cwd, ".envkit", DefaultDotfilesFile))
	}

	// User-level locations
	if home, err := os.UserHomeDir(); err == nil {
		candidates = append(candidates, filepath.Join(home, ".envkit", DefaultDotfilesFile))
		candidates = append(candidates, filepath.Join(home, ".config", "envkit", DefaultDotfilesFile))
	}

	// Deduplicate
	seen := make(map[string]bool)
	var unique []string
	for _, path := range candidates {
		clean := filepath.Clean(path)
		if !seen[clean] {
			seen[clean] = true
			unique = append(unique, clean)
		}
	}

	return unique
}

// FindConfig searches for dotfiles.yaml using standard paths.
// Returns the first found path, or empty string if not found.
func FindConfig(configPath string) string {
	candidates := PathCandidates(configPath)
	for _, path := range candidates {
		if _, err := os.Stat(path); err == nil {
			return path
		}
	}
	return ""
}

// LoadConfig loads dotfiles configuration, searching standard paths.
// If configPath is provided, uses that. Otherwise searches PathCandidates.
func LoadConfig(configPath string) (*Config, error) {
	// Find config file
	resolvedPath := configPath
	if resolvedPath == "" {
		resolvedPath = FindConfig("")
	} else {
		resolvedPath = expandPath(configPath)
	}

	if resolvedPath == "" {
		// Try to build a helpful error message
		candidates := PathCandidates("")
		return nil, fmt.Errorf("dotfiles.yaml not found in search paths: %v", candidates)
	}

	return loadConfigFile(resolvedPath)
}

// loadConfigFile loads configuration from a specific YAML file.
func loadConfigFile(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}

	var cfg Config
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}

	return &cfg, nil
}

// expandPath expands ~ to home directory
func expandPath(p string) string {
	if strings.HasPrefix(p, "~") {
		home, err := os.UserHomeDir()
		if err != nil {
			return p
		}
		if p == "~" {
			return home
		}
		if strings.HasPrefix(p, "~/") {
			return filepath.Join(home, p[2:])
		}
	}
	return p
}

// SaveConfig writes configuration to dotfiles.yaml.
func SaveConfig(configPath string, cfg *Config) error {
	dotfilesPath := filepath.Join(filepath.Dir(configPath), "dotfiles.yaml")

	data, err := yaml.Marshal(cfg)
	if err != nil {
		return fmt.Errorf("marshal config: %w", err)
	}

	if err := os.WriteFile(dotfilesPath, data, 0644); err != nil {
		return fmt.Errorf("write config: %w", err)
	}

	return nil
}

// Validate checks the configuration for errors.
func (c *Config) Validate() error {
	seen := make(map[string]bool)

	for i, d := range c.Dotfiles {
		if d.Name == "" {
			return fmt.Errorf("dotfile[%d]: name is required", i)
		}

		if seen[d.Name] {
			return fmt.Errorf("dotfile: duplicate name %q", d.Name)
		}
		seen[d.Name] = true

		if d.Target == "" {
			return fmt.Errorf("dotfile %q: target is required", d.Name)
		}

		if d.Source == "" && d.URL == "" {
			return fmt.Errorf("dotfile %q: source or url is required", d.Name)
		}

		provider := d.ProviderOrDefault()
		switch provider {
		case "local", "git", "github", "curl":
			// Valid
		default:
			return fmt.Errorf("dotfile %q: unknown provider %q", d.Name, provider)
		}

		if d.URL != "" && provider != "git" && provider != "github" && provider != "curl" {
			return fmt.Errorf(
				"dotfile %q: url is only valid for git/github/curl providers",
				d.Name,
			)
		}

		for _, tag := range d.Tags {
			if tag == "" {
				return fmt.Errorf("dotfile %q: empty tag", d.Name)
			}
		}

		// Validate profiles if present
		for profileName, profile := range d.Profiles {
			if profile == nil {
				continue
			}
			for j, rule := range profile.Rules {
				if rule.Source == "" {
					return fmt.Errorf(
						"dotfile %q profile %q rule[%d]: source is required",
						d.Name,
						profileName,
						j,
					)
				}
				if rule.Target == "" {
					return fmt.Errorf(
						"dotfile %q profile %q rule[%d]: target is required",
						d.Name,
						profileName,
						j,
					)
				}
				if rule.Mode > 0o777 {
					return fmt.Errorf(
						"dotfile %q profile %q rule[%d]: mode %s is outside 0000-0777",
						d.Name,
						profileName,
						j,
						rule.Mode,
					)
				}
				switch rule.Type {
				case "", "copy", "link":
				default:
					return fmt.Errorf(
						"dotfile %q profile %q rule[%d]: unknown type %q (want copy or link)",
						d.Name,
						profileName,
						j,
						rule.Type,
					)
				}
			}
		}
	}

	return nil
}
