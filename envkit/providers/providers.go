// Package providers implements the 12 built-in [envkit.Provider] backends:
// asdf, brew, go, npm, pnpm, curl, github, git, helm, macports, pip, and uvx.
//
// Purpose: encapsulates package-manager-specific install, upgrade, uninstall,
// status, URL validation, and version detection behind [envkit.Provider] and
// its optional companion interfaces ([envkit.SerialProvider],
// [envkit.URLChecker], [envkit.CommandRunnerProvider],
// [envkit.VersionProvider], and [envkit.LatestProvider]).
//
// Value: callers wire a single registry via [All] and get uniform dry-run
// handling, structured logging, read-only query memoization, concurrency
// control, and deterministic testing via fake [envkit.Runner] implementations.
//
// Impact: every built-in CLI command and library workflow relies on this
// package to mutate or inspect host tools, so changing a provider's command
// shape, memoization key, or validation rules directly affects packages.yaml
// compatibility and host machine state.
//
// Why it exists: keeping concrete providers in a subpackage lets callers
// inject [All] into [envkit.Manager.Providers] without creating an import
// cycle with package [envkit].
//
// All provider types in this package are stateless zero-value structs safe to
// construct as literals (for example `BrewProvider{}`) and reuse across
// concurrent [envkit.Manager] calls unless noted otherwise.
package providers

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/mateothegreat/envkit/envkit/packages"
)

// All returns a fresh registry map of all 12 built-in [envkit.Provider]
// implementations keyed by their packages.yaml provider names ("asdf", "brew",
// "go", "npm", "helm", "pnpm", "curl", "github", "git", "macports", "pip",
// and "uvx").
//
// Value: returning a new map per call lets callers register custom providers
// or override built-in entries without mutating shared package state.
//
// Impact: [envkit.Config.Validate] and [envkit.Manager] reject any package
// whose Provider key is absent from the map passed to them, and the interactive
// CLI wizard checks its provider list length against All.
//
// Returns a non-nil map containing one entry per built-in provider.
// Safe for concurrent use; callers own the returned map.
//
// Examples:
//
//	provs := providers.All()
//	if err := cfg.Validate(provs); err != nil {
//		return err
//	}
//	mgr := &envkit.Manager{Providers: provs}
//
//	// Registering an additional custom provider on a per-manager copy:
//	custom := providers.All()
//	custom["cargo"] = myCargoProvider{}
func All() map[string]packages.Provider {
	return map[string]packages.Provider{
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

// onPath reports whether p.BinName() resolves on the host PATH via
// [os/exec.LookPath], used by [NpmProvider.Status] and [PnpmProvider.Status]
// to avoid multi-second global dependency tree scans. It invokes
// [os/exec.LookPath] directly and does not consult [envkit.Manager.LookPath].
func onPath(p packages.Package) bool {
	_, err := exec.LookPath(p.BinName())
	return err == nil
}

// removeBinary deletes <dir>/<binName> from disk, logging the removal via
// m.Logf and skipping filesystem deletion when m.DryRun is true.
//
// Purpose: provides shared, diagnostic binary removal for providers whose
// underlying tool has no native uninstall command ([CurlProvider],
// [GitHubProvider], [GitProvider], and [GoProvider]).
//
// Value: when the target path is missing, removeBinary checks the host PATH
// via [os/exec.LookPath] so the returned error alerts the user if another
// provider owns an executable with the same name.
//
// Impact: permanently deletes the file at <dir>/<binName> when m.DryRun is
// false; runs without sudo elevation, so root-owned paths fail with a
// permission error.
//
// Arguments:
//   - m: non-nil manager providing DryRun and Logf.
//   - dir: directory expected to hold the executable.
//   - binName: executable filename inside dir; must be non-empty.
//
// Returns nil on successful deletion or dry run, a descriptive error when
// <dir>/<binName> does not exist (annotating any alternate PATH match), or the
// underlying [os.Remove] error.
//
// Examples:
//
//	if err := removeBinary(m, "/Users/me/.local/bin", "fzf"); err != nil {
//		return err
//	}
func removeBinary(m *packages.Manager, dir, binName string) error {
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
