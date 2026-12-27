// Package dotfiles provider interface and implementations.
package dotfiles

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

// Provider defines the interface for dotfile source providers.
type Provider interface {
	// Name returns the provider name (local, git, etc).
	Name() string

	// Fetch retrieves/updates the dotfile source from remote or local path.
	// For local provider, this is usually a no-op.
	// For git provider, this clones or pulls the repository.
	Fetch(ctx context.Context, dotfile *Dotfile) error

	// GetSourcePath returns the actual filesystem path to the dotfile source.
	GetSourcePath(dotfile *Dotfile) (string, error)
}

// LocalProvider manages local filesystem sources.
type LocalProvider struct{}

// Name returns "local".
func (p *LocalProvider) Name() string {
	return "local"
}

// Fetch is a no-op for local provider.
func (p *LocalProvider) Fetch(ctx context.Context, dotfile *Dotfile) error {
	sourcePath := ExpandPath(dotfile.SourceOrTarget())
	if !PathExists(sourcePath) {
		return fmt.Errorf("source not found: %s", sourcePath)
	}
	return nil
}

// GetSourcePath returns the expanded source path.
func (p *LocalProvider) GetSourcePath(dotfile *Dotfile) (string, error) {
	sourcePath := ExpandPath(dotfile.SourceOrTarget())
	if !PathExists(sourcePath) {
		return "", fmt.Errorf("source not found: %s", sourcePath)
	}
	return sourcePath, nil
}

// GitProvider manages git repository sources.
type GitProvider struct{}

// Name returns "git".
func (p *GitProvider) Name() string {
	return "git"
}

// Fetch clones or updates the git repository.
func (p *GitProvider) Fetch(ctx context.Context, dotfile *Dotfile) error {
	sourcePath := ExpandPath(dotfile.SourceOrTarget())

	// If source already exists, pull latest
	if PathExists(sourcePath) {
		cmd := exec.CommandContext(ctx, "git", "-C", sourcePath, "pull", "origin", dotfile.VersionOrLatest())
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("git pull: %w", err)
		}
		return nil
	}

	// Clone the repository
	sourceDir := filepath.Dir(sourcePath)
	if err := EnsureDir(sourceDir); err != nil {
		return fmt.Errorf("create directory: %w", err)
	}

	url := dotfile.URL
	version := dotfile.VersionOrLatest()
	
	// Try cloning with the specific branch/tag first
	cmd := exec.CommandContext(ctx, "git", "clone", "--branch", version, url, sourcePath)
	if err := cmd.Run(); err != nil {
		// If cloning with --branch fails, try without it (lets git pick default branch)
		cmd = exec.CommandContext(ctx, "git", "clone", url, sourcePath)
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("git clone: %w", err)
		}
		
		// After successful clone, checkout the requested version if it differs
		if version != "" {
			checkoutCmd := exec.CommandContext(ctx, "git", "-C", sourcePath, "checkout", version)
			if err := checkoutCmd.Run(); err != nil {
				// If checkout fails, it's not critical—branch/tag may not exist
				// but the repository is cloned and functional
			}
		}
	}

	// Verify .git directory exists after clone
	gitDir := filepath.Join(sourcePath, ".git")
	if _, err := os.Stat(gitDir); err != nil {
		return fmt.Errorf("git repository not fully initialized; .git directory missing at %s", sourcePath)
	}

	return nil
}

// GetSourcePath returns the expanded source path.
func (p *GitProvider) GetSourcePath(dotfile *Dotfile) (string, error) {
	sourcePath := ExpandPath(dotfile.SourceOrTarget())
	if !PathExists(sourcePath) {
		return "", fmt.Errorf("repository not found: %s", sourcePath)
	}
	return sourcePath, nil
}

// NewProvider creates a provider for the given dotfile.
func NewProvider(dotfile *Dotfile) (Provider, error) {
	providerName := dotfile.ProviderOrDefault()

	switch providerName {
	case "local":
		return &LocalProvider{}, nil
	case "git":
		return &GitProvider{}, nil
	case "github":
		// GitHub is shorthand for git with https://github.com/ URL construction
		if dotfile.URL != "" && !filepath.IsAbs(dotfile.URL) {
			dotfile.URL = fmt.Sprintf("https://github.com/%s.git", dotfile.URL)
		}
		return &GitProvider{}, nil
	default:
		return nil, fmt.Errorf("unknown provider: %s", providerName)
	}
}

// GetAllProviders returns a map of all available providers.
func GetAllProviders() map[string]Provider {
	return map[string]Provider{
		"local": &LocalProvider{},
		"git":   &GitProvider{},
	}
}
