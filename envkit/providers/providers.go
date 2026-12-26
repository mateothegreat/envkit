// Package providers implements the built-in [envkit.Provider] backends
// supported by envkit: asdf, brew, go, npm, pnpm, curl, github, git, helm,
// macports, pip, and uvx.
//
// Each provider lives in its own file and delegates external commands to
// [envkit.Manager.Exec] and [envkit.Manager.Query] so dry-run mode, logging,
// memoization, and test runners work consistently. Keeping providers in a
// separate subpackage lets callers inject [All] into [envkit.Manager.Providers]
// while keeping the core envkit package free of provider-specific logic.
package providers

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/mateothegreat/envkit/envkit"
)

// All returns a fresh map of all built-in [envkit.Provider] implementations,
// keyed by the provider names used in packages.yaml ("asdf", "brew", "go",
// "npm", "helm", "pnpm", "curl", "github", "git", "macports", "pip", "uvx").
//
// Pass the returned map to [envkit.Manager.Providers] and
// [envkit.Config.Validate].
func All() map[string]envkit.Provider {
	return map[string]envkit.Provider{
		"asdf":     AsdfProvider{},
		"brew":     BrewProvider{},
		"go":       GoProvider{},
		"npm":      NpmProvider{},
		"helm":     HelmProvider{},
		"pnpm":     PnpmProvider{},
		"curl":     CurlProvider{},
		"github":   GitHubProvider{},
		"git":      GitProvider{},
		"macports": MacPortsProvider{},
		"pip":      PipProvider{},
		"uvx":      UvxProvider{},
	}
}

// onPath reports whether the executable named by p.BinName() can be found on
// the current process's PATH via [os/exec.LookPath].
//
// Providers whose native global-list commands are slow (npm and pnpm) use
// onPath as their [envkit.Provider.Status] implementation to avoid multi-second
// subprocess scans.
//
// Parameters:
//   - p: package whose executable name is checked.
func onPath(p envkit.Package) bool {
	_, err := exec.LookPath(p.BinName())
	return err == nil
}

// removeBinary deletes <dir>/<binName> from disk, logging the operation via
// m.Logf and skipping deletion in dry-run mode.
//
// When the file does not exist at <dir>/<binName>, removeBinary returns an
// error instead of silently succeeding. If an executable with the same name
// resolves elsewhere on PATH, the error reports that location so the user
// knows the tool is managed by another provider.
//
// Parameters:
//   - m: manager providing DryRun and Logf.
//   - dir: directory expected to hold the binary.
//   - binName: executable filename inside dir.
func removeBinary(m *envkit.Manager, dir, binName string) error {
	bin := filepath.Join(dir, binName)
	m.Logf("    rm %s", bin)
	if m.DryRun {
		return nil
	}
	err := os.Remove(bin)
	if err == nil {
		return nil
	}
	if os.IsNotExist(err) {
		if other, lookErr := exec.LookPath(binName); lookErr == nil {
			return fmt.Errorf(
				"not installed at %s (found on PATH at %s; installed by another provider?)",
				bin,
				other,
			)
		}
		return fmt.Errorf("not installed at %s", bin)
	}
	return err
}
