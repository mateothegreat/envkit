package providers

import (
	"context"
	"errors"

	"github.com/mateothegreat/envkit/envkit/packages"
)

// NpmProvider manages global Node.js CLI packages through `npm`.
//
// Purpose: installs, upgrades, uninstalls, validates, and reports versions for
// npm registry packages installed with `-g`.
//
// Value: serializes global npm mutations via [envkit.SerialProvider] to avoid
// contention on npm's shared global cache and node_modules tree, and keeps
// status checks fast via [onPath] instead of slow `npm list -g` scans.
//
// Impact: implements [envkit.Provider], [envkit.SerialProvider],
// [envkit.URLChecker], and [envkit.VersionProvider].
//
// The zero value is ready to use and safe for concurrent calls.
//
// Examples:
//
//	np := providers.NpmProvider{}
//	err := np.Install(ctx, mgr, packages.Package{
//		Name:     "opencode",
//		Package:  "@opencode/cli",
//		Provider: "npm",
//		Version:  "latest",
//	})
type NpmProvider struct{}

// Serial returns true so [envkit.Manager.Install] and [envkit.Manager.Upgrade]
// run global npm operations one package at a time.
func (NpmProvider) Serial() bool { return true }

// CheckURL validates that p.URL is empty; npm resolves packages by registry
// name in p.PkgName() while documentation links belong in p.Docs.
//
// Arguments:
//   - p: package entry being validated; only p.URL is inspected.
//
// Returns nil when p.URL is empty, or an error otherwise.
//
// Examples:
//
//	err := (providers.NpmProvider{}).CheckURL(packages.Package{Name: "opencode"})
func (NpmProvider) CheckURL(p packages.Package) error {
	if p.URL != "" {
		return errors.New("npm does not support url")
	}
	return nil
}

// Install installs p globally via `npm install -g <pkg>@<version>`.
//
// Impact: mutates npm's global node_modules tree and bin directory.
//
// Arguments:
//   - ctx: context controlling cancellation of `npm install`.
//   - m: non-nil manager used for Exec calls.
//   - p: package entry; p.PkgName() names the registry package (scoped names
//     like "@scope/pkg" are supported) and p.VersionOrLatest() sets the tag or
//     version.
//
// Returns any error from `npm install -g`.
//
// Examples:
//
//	err := (providers.NpmProvider{}).Install(ctx, mgr, packages.Package{
//		Name:    "opencode",
//		Package: "@opencode/cli",
//		Version: "0.4.2",
//	})
func (NpmProvider) Install(ctx context.Context, m *packages.Manager, p packages.Package) error {
	_, err := m.Exec(ctx, "npm", "install", "-g", p.PkgName()+"@"+p.VersionOrLatest())
	return err
}

// Upgrade re-runs [NpmProvider.Install] to install the configured (or latest)
// global version of p.
//
// Arguments:
//   - ctx: context controlling cancellation of `npm install`.
//   - m: non-nil manager used for Exec calls.
//   - p: package entry to upgrade.
//
// Returns any error produced by [NpmProvider.Install].
//
// Examples:
//
//	err := (providers.NpmProvider{}).Upgrade(ctx, mgr, pkg)
func (n NpmProvider) Upgrade(ctx context.Context, m *packages.Manager, p packages.Package) error {
	return n.Install(ctx, m, p)
}

// Uninstall removes p globally via `npm uninstall -g <pkg>`.
//
// Arguments:
//   - ctx: context controlling cancellation of `npm uninstall`.
//   - m: non-nil manager used for Exec calls.
//   - p: package entry to remove; p.PkgName() names the global package.
//
// Returns any error from `npm uninstall -g`.
//
// Examples:
//
//	err := (providers.NpmProvider{}).Uninstall(ctx, mgr, packages.Package{Name: "opencode"})
func (NpmProvider) Uninstall(ctx context.Context, m *packages.Manager, p packages.Package) error {
	_, err := m.Exec(ctx, "npm", "uninstall", "-g", p.PkgName())
	return err
}

// Status reports whether p.BinName() resolves on the host PATH via [onPath].
//
// Why it exists: `npm list -g` scans the entire global dependency tree and
// takes several seconds per call, so PATH lookup is used for fast status
// checks instead.
//
// Arguments:
//   - ctx: unused.
//   - m: unused (does not consult m.LookPath).
//   - p: package entry whose executable name is checked.
//
// Returns (true, nil) if p.BinName() is found via [os/exec.LookPath], or
// (false, nil) otherwise; never returns a non-nil error.
//
// Examples:
//
//	ok, err := (providers.NpmProvider{}).Status(ctx, mgr, packages.Package{
//		Name:       "opencode",
//		Executable: "opencode",
//	})
func (NpmProvider) Status(_ context.Context, _ *packages.Manager, p packages.Package) (bool, error) {
	return onPath(p), nil
}
