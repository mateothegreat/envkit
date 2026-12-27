package providers

import (
	"context"
	"errors"

	"github.com/mateothegreat/envkit/envkit/packages"
)

// PnpmProvider manages global Node.js CLI packages through `pnpm`.
//
// Purpose: installs, upgrades, uninstalls, validates, and reports versions for
// global npm-registry packages managed with `pnpm add -g` / `pnpm remove -g`.
//
// Value: serializes global pnpm mutations via [envkit.SerialProvider] to avoid
// concurrent edits to pnpm's shared global store and bin directory, and keeps
// status checks fast via [onPath] instead of `pnpm list -g`.
//
// Impact: implements [envkit.Provider], [envkit.SerialProvider],
// [envkit.URLChecker], and [envkit.VersionProvider].
//
// The zero value is ready to use and safe for concurrent calls.
//
// Examples:
//
//	pp := providers.PnpmProvider{}
//	err := pp.Install(ctx, mgr, packages.Package{
//		Name:     "vercel",
//		Provider: "pnpm",
//		Version:  "latest",
//	})
type PnpmProvider struct{}

// Serial returns true so [envkit.Manager.Install] and [envkit.Manager.Upgrade]
// run global pnpm operations one package at a time.
func (PnpmProvider) Serial() bool { return true }

// CheckURL validates that p.URL is empty; pnpm installs registry packages by
// name in p.PkgName() while documentation links belong in p.Docs.
//
// Arguments:
//   - p: package entry being validated; only p.URL is inspected.
//
// Returns nil when p.URL is empty, or an error otherwise.
//
// Examples:
//
//	err := (providers.PnpmProvider{}).CheckURL(packages.Package{Name: "vercel"})
func (PnpmProvider) CheckURL(p packages.Package) error {
	if p.URL != "" {
		return errors.New("pnpm does not support url")
	}
	return nil
}

// Install installs p globally via `pnpm add -g <pkg>@<version>`.
//
// Impact: mutates pnpm's global package store and bin directory.
//
// Arguments:
//   - ctx: context controlling cancellation of `pnpm add`.
//   - m: non-nil manager used for Exec calls.
//   - p: package entry; p.PkgName() names the registry package and
//     p.VersionOrLatest() sets the version or dist-tag.
//
// Returns any error from `pnpm add -g`.
//
// Examples:
//
//	err := (providers.PnpmProvider{}).Install(ctx, mgr, packages.Package{
//		Name:    "vercel",
//		Version: "37.2.0",
//	})
func (PnpmProvider) Install(ctx context.Context, m *packages.Manager, p packages.Package) error {
	_, err := m.Exec(ctx, "pnpm", "add", "-g", p.PkgName()+"@"+p.VersionOrLatest())
	return err
}

// Upgrade re-runs [PnpmProvider.Install] to install the configured (or latest)
// global version of p.
//
// Arguments:
//   - ctx: context controlling cancellation of `pnpm add`.
//   - m: non-nil manager used for Exec calls.
//   - p: package entry to upgrade.
//
// Returns any error produced by [PnpmProvider.Install].
//
// Examples:
//
//	err := (providers.PnpmProvider{}).Upgrade(ctx, mgr, pkg)
func (PnpmProvider) Upgrade(ctx context.Context, m *packages.Manager, p packages.Package) error {
	return PnpmProvider{}.Install(ctx, m, p)
}

// Uninstall removes p globally via `pnpm remove -g <pkg>`.
//
// Arguments:
//   - ctx: context controlling cancellation of `pnpm remove`.
//   - m: non-nil manager used for Exec calls.
//   - p: package entry to remove; p.PkgName() names the global package.
//
// Returns any error from `pnpm remove -g`.
//
// Examples:
//
//	err := (providers.PnpmProvider{}).Uninstall(ctx, mgr, packages.Package{Name: "vercel"})
func (PnpmProvider) Uninstall(ctx context.Context, m *packages.Manager, p packages.Package) error {
	_, err := m.Exec(ctx, "pnpm", "remove", "-g", p.PkgName())
	return err
}

// Status reports whether p.BinName() resolves on the host PATH via [onPath].
//
// Why it exists: avoids spawning `pnpm list -g` during status checks.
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
//	ok, err := (providers.PnpmProvider{}).Status(ctx, mgr, packages.Package{
//		Name:       "vercel",
//		Executable: "vercel",
//	})
func (PnpmProvider) Status(_ context.Context, _ *packages.Manager, p packages.Package) (bool, error) {
	return onPath(p), nil
}
