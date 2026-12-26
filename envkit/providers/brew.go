package providers

import (
	"context"
	"errors"
	"fmt"
	"path"
	"strings"

	"github.com/mateothegreat/envkit/envkit"
)

// BrewProvider manages formulae and casks through Homebrew (`brew`).
//
// It implements [envkit.SerialProvider] because Homebrew holds internal locks
// during installs/upgrades, and [envkit.URLChecker] to reject unexpected `url`
// fields and malformed `tap` names (Homebrew packages are identified by
// formula/cask name, optional `cask: true`, and optional `tap`).
type BrewProvider struct{}

// Serial returns true so [envkit.Manager.Install] runs brew operations one
// package at a time rather than contending on Homebrew's internal lock.
func (BrewProvider) Serial() bool { return true }

// CheckURL validates that p.URL is empty and that p.Tap (when set) uses the
// `owner/repo` format accepted by `brew tap`. Homebrew installs by formula or
// cask name; human documentation links belong in p.Docs.
//
// Parameters:
//   - p: package entry being validated.
func (BrewProvider) CheckURL(p envkit.Package) error {
	if p.URL != "" {
		return errors.New("brew does not support url; use tap instead")
	}
	if p.Tap != "" {
		if err := ValidateBrewTap(p.Tap); err != nil {
			return err
		}
	}
	return nil
}

// ValidateBrewTap verifies that tap has Homebrew's `owner/repo` shape
// (two non-empty segments separated by a single `/`, with no whitespace).
func ValidateBrewTap(tap string) error {
	if strings.ContainsAny(tap, " \t\n\r") {
		return fmt.Errorf("invalid brew tap %q: want owner/repo without whitespace (e.g. robscott/tap)", tap)
	}
	parts := strings.Split(tap, "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return fmt.Errorf("invalid brew tap %q: want owner/repo (e.g. robscott/tap)", tap)
	}
	return nil
}

// Install ensures p.Tap (if any) is tapped and runs `brew install [--cask] <pkg>`.
//
// Parameters:
//   - ctx: context controlling command cancellation.
//   - m: manager used for Exec calls.
//   - p: package entry; p.PkgName() identifies the formula or cask.
func (BrewProvider) Install(ctx context.Context, m *envkit.Manager, p envkit.Package) error {
	return brewTapAndRun(ctx, m, p, "install")
}

// Upgrade ensures p.Tap (if any) is tapped and runs `brew upgrade [--cask] <pkg>`.
//
// Parameters:
//   - ctx: context controlling command cancellation.
//   - m: manager used for Exec calls.
//   - p: package entry to upgrade.
func (BrewProvider) Upgrade(ctx context.Context, m *envkit.Manager, p envkit.Package) error {
	return brewTapAndRun(ctx, m, p, "upgrade")
}

// Uninstall removes p via `brew uninstall [--cask] <pkg>`.
//
// Parameters:
//   - ctx: context controlling command cancellation.
//   - m: manager used for Exec calls.
//   - p: package entry to remove.
func (BrewProvider) Uninstall(ctx context.Context, m *envkit.Manager, p envkit.Package) error {
	args := []string{"uninstall"}
	if p.Cask {
		args = append(args, "--cask")
	}
	args = append(args, p.PkgName())
	_, err := m.Exec(ctx, "brew", args...)
	return err
}

// Status reports whether p is installed in Homebrew by querying
// `brew list --versions` (or `brew list --cask --versions` when p.Cask is true)
// once per [envkit.Manager] via [envkit.Manager.Memo] and scanning the cached
// output.
//
// Caching a single full list avoids spawning `brew` per package (which takes
// ~0.5–0.8s per invocation). Because `brew list --versions` prints short
// formula/cask names without tap prefixes, it compares against
// path.Base(p.PkgName()) so tap-qualified names like
// "robscott/tap/kube-capacity" match "kube-capacity".
//
// Parameters:
//   - ctx: context controlling command cancellation.
//   - m: manager providing Memo and Query.
//   - p: package entry to look up.
func (BrewProvider) Status(ctx context.Context, m *envkit.Manager, p envkit.Package) (bool, error) {
	memoKey := "brew list --versions"
	queryArgs := []string{"list", "--versions"}
	if p.Cask {
		memoKey = "brew list --cask --versions"
		queryArgs = []string{"list", "--cask", "--versions"}
	}
	out, err := m.Memo(memoKey, func() (string, error) {
		return m.Query(ctx, "brew", queryArgs...)
	})
	if err != nil {
		return false, nil
	}
	for _, line := range strings.Split(out, "\n") {
		// brew list prints short names, so compare the last path element of a tap name.
		if f := strings.Fields(line); len(f) > 0 && f[0] == path.Base(p.PkgName()) {
			return true, nil
		}
	}
	return false, nil
}

// brewTapAndRun taps p.Tap (when non-empty) and then executes
// `brew <verb> [--cask] <pkg>`. On Homebrew 7+, if Homebrew refuses to load
// a formula or cask from an untrusted tap, it trusts that specific formula or
// cask via `brew trust --formula|--cask <tap>/<pkg>` and retries once.
//
// Parameters:
//   - ctx: context controlling command cancellation.
//   - m: manager used for Exec calls.
//   - p: package entry containing optional Tap, Cask, and PkgName.
//   - verb: Homebrew subcommand ("install" or "upgrade").
func brewTapAndRun(ctx context.Context, m *envkit.Manager, p envkit.Package, verb string) error {
	if p.Tap != "" {
		if _, err := m.Exec(ctx, "brew", "tap", p.Tap); err != nil {
			return err
		}
	}
	args := []string{verb}
	if p.Cask {
		args = append(args, "--cask")
	}
	args = append(args, p.PkgName())
	
	// For install/upgrade, suppress stderr to hide "already installed" advisories.
	var oldRunner envkit.Runner
	if verb == "install" || verb == "upgrade" {
		if er, ok := m.Runner.(envkit.ExecRunner); ok {
			oldRunner = m.Runner
			er.Stderr = nil // Suppress stderr so brew's informational messages don't print
			m.Runner = er
			defer func() { m.Runner = oldRunner }()
		}
	}
	
	_, err := m.Exec(ctx, "brew", args...)
	if err != nil && isBrewUntrustedTapErr(err) {
		if target := brewTrustTarget(p); target != "" {
			kindFlag := "--formula"
			if p.Cask {
				kindFlag = "--cask"
			}
			if _, trustErr := m.Exec(ctx, "brew", "trust", kindFlag, target); trustErr != nil {
				return err
			}
			_, err = m.Exec(ctx, "brew", args...)
		}
	}
	return err
}

func isBrewUntrustedTapErr(err error) bool {
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "from untrusted tap") || strings.Contains(msg, "brew trust")
}

func brewTrustTarget(p envkit.Package) string {
	pkg := p.PkgName()
	if strings.Count(pkg, "/") == 2 {
		return pkg
	}
	if p.Tap != "" && pkg != "" {
		return p.Tap + "/" + pkg
	}
	return ""
}
