// Package dotfiles provider interface and implementations.
package dotfiles

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("git pull: %w: %s", err, strings.TrimSpace(string(out)))
		}
		return nil
	}

	// Clone the repository
	if err := EnsureDir(filepath.Dir(sourcePath)); err != nil {
		return fmt.Errorf("create directory: %w", err)
	}

	cloneArgs := []string{"clone", "--branch", dotfile.VersionOrLatest(), dotfile.URL, sourcePath}
	cmd := exec.CommandContext(ctx, "git", cloneArgs...)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("git clone: %w: %s", err, strings.TrimSpace(string(out)))
	}

	// A clone must keep its .git directory; without it the source is not a repo.
	if _, err := os.Stat(filepath.Join(sourcePath, ".git")); err != nil {
		return fmt.Errorf("git clone left no .git directory at %s: %w", sourcePath, err)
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

// EnsureSource clones the repository of a git-based dotfile when its source
// path does not exist yet. Local and other non-git providers, and sources that
// already exist, are left alone. It reports whether a clone ran. In dry-run
// mode it prints the clone command instead of running it.
func EnsureSource(ctx context.Context, dotfile *Dotfile, dryRun bool) (bool, error) {
	if p := dotfile.ProviderOrDefault(); p != "git" && p != "github" {
		return false, nil
	}

	sourcePath := ExpandPath(dotfile.SourceOrTarget())
	if PathExists(sourcePath) {
		return false, nil
	}

	if dryRun {
		fmt.Printf("[dry-run] git clone --branch %s %s %s\n", dotfile.VersionOrLatest(), dotfile.URL, sourcePath)
		return false, nil
	}

	if err := (&GitProvider{}).Fetch(ctx, dotfile); err != nil {
		return false, err
	}
	return true, nil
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
