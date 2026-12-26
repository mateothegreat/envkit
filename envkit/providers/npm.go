package providers

import (
	"context"
	"errors"

	"github.com/mateothegreat/envkit/envkit"
)

// NpmProvider manages global Node.js CLI packages through `npm`.
//
// It implements [envkit.SerialProvider] because concurrent `npm install -g`
// calls contend on npm's shared global cache and node_modules directory, and
// [envkit.URLChecker] to reject `url` fields (packages come from the registry).
type NpmProvider struct{}

// Serial returns true so [envkit.Manager.Install] runs global npm installs one
// package at a time.
func (NpmProvider) Serial() bool { return true }

// CheckURL validates that p.URL is empty; npm resolves packages by registry
// name (p.PkgName()) while documentation links belong in p.Docs.
//
// Parameters:
//   - p: package entry being validated.
func (NpmProvider) CheckURL(p envkit.Package) error {
	if p.URL != "" {
		return errors.New("npm does not support url")
	}
	return nil
}

// Install installs p globally via `npm install -g <pkg>@<version>`.
//
// Parameters:
//   - ctx: context controlling command cancellation.
//   - m: manager used for Exec calls.
//   - p: package entry to install.
func (NpmProvider) Install(ctx context.Context, m *envkit.Manager, p envkit.Package) error {
	_, err := m.Exec(ctx, "npm", "install", "-g", p.PkgName()+"@"+p.VersionOrLatest())
	return err
}

// Upgrade re-runs [NpmProvider.Install] to install the configured (or latest)
// global version of p.
//
// Parameters:
//   - ctx: context controlling command cancellation.
//   - m: manager used for Exec calls.
//   - p: package entry to upgrade.
func (n NpmProvider) Upgrade(ctx context.Context, m *envkit.Manager, p envkit.Package) error {
	return n.Install(ctx, m, p)
}

// Uninstall removes p globally via `npm uninstall -g <pkg>`.
//
// Parameters:
//   - ctx: context controlling command cancellation.
//   - m: manager used for Exec calls.
//   - p: package entry to remove.
func (NpmProvider) Uninstall(ctx context.Context, m *envkit.Manager, p envkit.Package) error {
	_, err := m.Exec(ctx, "npm", "uninstall", "-g", p.PkgName())
	return err
}

// Status reports whether p's executable resolves on PATH via [onPath].
// `npm list -g` scans the entire global dependency tree and takes several
// seconds per call, so PATH lookup is used instead.
//
// Parameters:
//   - ctx: unused.
//   - m: unused.
//   - p: package entry whose executable is checked.
func (NpmProvider) Status(_ context.Context, _ *envkit.Manager, p envkit.Package) (bool, error) {
	return onPath(p), nil
}
