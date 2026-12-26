package providers

import (
	"context"
	"errors"

	"github.com/mateothegreat/envkit/envkit"
)

// PnpmProvider manages global Node.js CLI packages through `pnpm`.
//
// Like [NpmProvider], it implements [envkit.SerialProvider] to avoid concurrent
// mutations to the shared global store/bin directory, and [envkit.URLChecker]
// to reject `url` fields.
type PnpmProvider struct{}

// Serial returns true so [envkit.Manager.Install] runs global pnpm installs
// one package at a time.
func (PnpmProvider) Serial() bool { return true }

// CheckURL validates that p.URL is empty; pnpm installs registry packages by
// name (p.PkgName()) while documentation links belong in p.Docs.
//
// Parameters:
//   - p: package entry being validated.
func (PnpmProvider) CheckURL(p envkit.Package) error {
	if p.URL != "" {
		return errors.New("pnpm does not support url")
	}
	return nil
}

// Install installs p globally via `pnpm add -g <pkg>@<version>`.
//
// Parameters:
//   - ctx: context controlling command cancellation.
//   - m: manager used for Exec calls.
//   - p: package entry to install.
func (PnpmProvider) Install(ctx context.Context, m *envkit.Manager, p envkit.Package) error {
	_, err := m.Exec(ctx, "pnpm", "add", "-g", p.PkgName()+"@"+p.VersionOrLatest())
	return err
}

// Upgrade re-runs [PnpmProvider.Install] to install the configured (or latest)
// global version of p.
//
// Parameters:
//   - ctx: context controlling command cancellation.
//   - m: manager used for Exec calls.
//   - p: package entry to upgrade.
func (PnpmProvider) Upgrade(ctx context.Context, m *envkit.Manager, p envkit.Package) error {
	return PnpmProvider{}.Install(ctx, m, p)
}

// Uninstall removes p globally via `pnpm remove -g <pkg>`.
//
// Parameters:
//   - ctx: context controlling command cancellation.
//   - m: manager used for Exec calls.
//   - p: package entry to remove.
func (PnpmProvider) Uninstall(ctx context.Context, m *envkit.Manager, p envkit.Package) error {
	_, err := m.Exec(ctx, "pnpm", "remove", "-g", p.PkgName())
	return err
}

// Status reports whether p's executable resolves on PATH via [onPath],
// avoiding the overhead of `pnpm list -g`.
//
// Parameters:
//   - ctx: unused.
//   - m: unused.
//   - p: package entry whose executable is checked.
func (PnpmProvider) Status(_ context.Context, _ *envkit.Manager, p envkit.Package) (bool, error) {
	return onPath(p), nil
}
