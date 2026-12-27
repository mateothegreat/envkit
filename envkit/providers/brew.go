package providers

import (
	"context"
	"errors"
	"fmt"
	"path"
	"strings"

	"github.com/mateothegreat/envkit/envkit/packages"
	"github.com/mateothegreat/envkit/envkit/util"
)

// BrewProvider manages formulae and casks through Homebrew (`brew`).
//
// Purpose: installs, upgrades, uninstalls, validates, and reports versions for
// Homebrew formulae and casks, including third-party taps and Homebrew's
// untrusted-tap trust flow.
//
// Value: serializes mutating Homebrew operations via [envkit.SerialProvider],
// caches bulk `brew list` and `brew outdated` queries via [envkit.Manager.Memo],
// and auto-trusts untrusted tap formulae/casks once on failure.
//
// Impact: implements [envkit.Provider], [envkit.SerialProvider],
// [envkit.URLChecker], [envkit.VersionProvider], and [envkit.LatestProvider].
// Homebrew commands do not apply p.Version; formulas and casks install their
// tap's current version.
//
// The zero value is ready to use.
//
// Examples:
//
//	bp := providers.BrewProvider{}
//	err := bp.Install(ctx, mgr, packages.Package{
//		Name:     "kube-capacity",
//		Provider: "brew",
//		Tap:      "robscott/tap",
//	})
type BrewProvider struct{}

// Serial returns true so [envkit.Manager.Install] and [envkit.Manager.Upgrade]
// run Homebrew operations one package at a time rather than contending on
// Homebrew's internal locks.
func (BrewProvider) Serial() bool { return true }

// CheckURL validates that p.URL is empty and that p.Tap, when non-empty,
// matches Homebrew's `owner/repo` syntax via [ValidateBrewTap].
//
// Purpose: prevents misconfigured packages.yaml entries where a documentation
// URL was placed in `url` instead of `docs`, or where `tap` is malformed.
//
// Arguments:
//   - p: package entry being validated; only p.URL and p.Tap are inspected.
//
// Returns nil when valid, or a descriptive error if p.URL is set or p.Tap
// fails [ValidateBrewTap].
//
// Examples:
//
//	err := (providers.BrewProvider{}).CheckURL(packages.Package{
//		Name: "kube-capacity",
//		Tap:  "robscott/tap",
//	})
func (BrewProvider) CheckURL(p packages.Package) error {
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

// ValidateBrewTap verifies that tap uses Homebrew's `owner/repo` format: two
// non-empty segments separated by a single "/" with no ASCII whitespace.
//
// Purpose: provides a single tap syntax check shared by
// [BrewProvider.CheckURL] and the interactive CLI add/edit wizard.
//
// Arguments:
//   - tap: candidate Homebrew tap name (for example "robscott/tap"); empty
//     strings are rejected.
//
// Returns nil if tap is valid, or an error describing the expected format.
// Safe for concurrent use.
//
// Examples:
//
//	if err := providers.ValidateBrewTap("robscott/tap"); err != nil {
//		return err
//	}
//	err := providers.ValidateBrewTap("owner/my tap") // returns error
func ValidateBrewTap(tap string) error {
	if strings.ContainsAny(tap, " \t\n\r") {
		return fmt.Errorf(
			"invalid brew tap %q: want owner/repo without whitespace (e.g. robscott/tap)",
			tap,
		)
	}
	parts := strings.Split(tap, "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return fmt.Errorf("invalid brew tap %q: want owner/repo (e.g. robscott/tap)", tap)
	}
	return nil
}

// Install ensures p.Tap (when non-empty) is tapped and runs
// `brew install [--cask] <pkg>` via [brewTapAndRun].
//
// Impact: mutates Homebrew's installed formulae/casks and tap list; temporarily
// clears `Stderr` on m.Runner when m.Runner is an [envkit.ExecRunner] to hide
// Homebrew's "already installed" advisories, and auto-runs `brew trust` once
// if Homebrew reports an untrusted tap.
//
// Arguments:
//   - ctx: context controlling cancellation of `brew` subprocesses.
//   - m: non-nil manager used for Exec calls; m.Runner is temporarily mutated
//     if it has concrete type [envkit.ExecRunner].
//   - p: package entry; p.PkgName() identifies the formula or cask, p.Cask
//     adds `--cask`, and p.Tap optionally taps a third-party repository first.
//
// Returns any error from `brew tap` or `brew install` (returning the original
// install error if auto-trust fails).
//
// Examples:
//
//	err := (providers.BrewProvider{}).Install(ctx, mgr, packages.Package{
//		Name: "raycast",
//		Cask: true,
//	})
func (BrewProvider) Install(ctx context.Context, m *packages.Manager, p packages.Package) error {
	return brewTapAndRun(ctx, m, p, "install")
}

// Upgrade ensures p.Tap (when non-empty) is tapped and runs
// `brew upgrade [--cask] <pkg>` via [brewTapAndRun].
//
// Impact: upgrades the formula or cask in Homebrew, temporarily clears
// `Stderr` on m.Runner when it is an [envkit.ExecRunner], and auto-trusts an
// untrusted tap once on failure.
//
// Arguments:
//   - ctx: context controlling cancellation of `brew` subprocesses.
//   - m: non-nil manager used for Exec calls; m.Runner is temporarily mutated
//     if it has concrete type [envkit.ExecRunner].
//   - p: package entry to upgrade.
//
// Returns any error from `brew tap` or `brew upgrade`.
//
// Examples:
//
//	err := (providers.BrewProvider{}).Upgrade(ctx, mgr, packages.Package{Name: "ripgrep"})
func (BrewProvider) Upgrade(ctx context.Context, m *packages.Manager, p packages.Package) error {
	return brewTapAndRun(ctx, m, p, "upgrade")
}

// Uninstall removes p via `brew uninstall [--cask] <pkg>`.
//
// Impact: removes the formula or cask from Homebrew without untapping p.Tap.
//
// Arguments:
//   - ctx: context controlling cancellation of `brew uninstall`.
//   - m: non-nil manager used for Exec calls.
//   - p: package entry to remove; p.PkgName() names the formula or cask and
//     p.Cask adds `--cask`.
//
// Returns any error from `brew uninstall`.
//
// Examples:
//
//	err := (providers.BrewProvider{}).Uninstall(ctx, mgr, packages.Package{
//		Name: "raycast",
//		Cask: true,
//	})
func (BrewProvider) Uninstall(ctx context.Context, m *packages.Manager, p packages.Package) error {
	args := []string{"uninstall"}
	if p.Cask {
		args = append(args, "--cask")
	}
	args = append(args, p.PkgName())
	_, err := m.Exec(ctx, "brew", args...)
	return err
}

// Status reports whether p is installed in Homebrew by scanning the memoized
// output of `brew list --versions` (or `brew list --cask --versions` when
// p.Cask is true).
//
// Value: memoizing one full list per [envkit.Manager] avoids spawning `brew`
// once per package (which takes ~0.5-0.8s per invocation), and matching
// path.Base(p.PkgName()) handles tap-qualified names such as
// "robscott/tap/kube-capacity" because `brew list` prints short names.
//
// Impact: shares the memo cache keys "brew list --versions" and
// "brew list --cask --versions" with [BrewProvider.InstalledVersion].
//
// Arguments:
//   - ctx: context controlling cancellation of the underlying `brew` query.
//   - m: non-nil manager providing Memo and Query.
//   - p: package entry to look up; p.Cask selects the cask list vs formula list.
//
// Returns (true, nil) if p is present in the matching list, or (false, nil)
// when absent or when the `brew list` query fails; never returns a non-nil
// error. Safe for concurrent use via [envkit.Manager.Memo].
//
// Examples:
//
//	ok, err := (providers.BrewProvider{}).Status(ctx, mgr, packages.Package{
//		Name:    "kube-capacity",
//		Package: "robscott/tap/kube-capacity",
//	})
func (BrewProvider) Status(
	ctx context.Context,
	m *packages.Manager,
	p packages.Package,
) (bool, error) {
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

// brewTapAndRun taps p.Tap (when non-empty) and runs
// `brew <verb> [--cask] <pkg>`, suppressing streaming stderr on
// [envkit.ExecRunner] for "install"/"upgrade" and retrying once after
// `brew trust` when Homebrew rejects an untrusted tap.
//
// Purpose: shares tap setup, stderr suppression, and untrusted-tap recovery
// between [BrewProvider.Install] and [BrewProvider.Upgrade].
//
// Impact: temporarily replaces m.Runner with a copy whose Stderr is nil for
// "install" and "upgrade" verbs and restores it on return; mutating m.Runner
// without synchronization is not concurrency-safe if other providers share m.
// On Homebrew 7+ untrusted-tap errors, runs
// `brew trust --formula|--cask <tap>/<pkg>` and retries the command once.
//
// Arguments:
//   - ctx: context controlling cancellation of `brew` subprocesses.
//   - m: non-nil manager used for Exec calls.
//   - p: package entry providing Tap, Cask, and PkgName.
//   - verb: Homebrew subcommand ("install" or "upgrade").
//
// Returns nil on success, the error from `brew tap`, the original `brew` error
// if `brew trust` fails, or the retry error.
func brewTapAndRun(
	ctx context.Context,
	m *packages.Manager,
	p packages.Package,
	verb string,
) error {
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
	var oldRunner util.Runner
	if verb == "install" || verb == "upgrade" {
		if er, ok := m.Runner.(util.ExecRunner); ok {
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

// isBrewUntrustedTapErr reports whether err's message indicates Homebrew
// refused to load a formula or cask from an untrusted tap.
func isBrewUntrustedTapErr(err error) bool {
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "from untrusted tap") || strings.Contains(msg, "brew trust")
}

// brewTrustTarget builds the three-segment `<owner>/<tap>/<pkg>` identifier
// required by `brew trust`, returning "" when p lacks a tap prefix.
func brewTrustTarget(p packages.Package) string {
	pkg := p.PkgName()
	if strings.Count(pkg, "/") == 2 {
		return pkg
	}
	if p.Tap != "" && pkg != "" {
		return p.Tap + "/" + pkg
	}
	return ""
}
