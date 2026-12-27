package providers

import (
	"context"
	"errors"
	"strings"

	"github.com/mateothegreat/envkit/envkit/packages"
)

// MacPortsProvider manages macOS packages through MacPorts (`port`).
//
// Purpose: installs, upgrades, uninstalls, validates, and inspects MacPorts
// ports including optional `+variant` flags specified in `p.Package`.
//
// Value: serializes mutations via [envkit.SerialProvider] to avoid MacPorts
// registry lock contention, strips `+variant` flags cleanly for uninstall and
// status matching, and memoizes `port installed` via [envkit.Manager.Memo].
//
// Impact: implements [envkit.Provider], [envkit.SerialProvider],
// [envkit.URLChecker], and [envkit.VersionProvider]. Mutating operations
// (`install`, `upgrade`, `uninstall`) execute through `sudo port`; read-only
// status and version checks run `port installed` without `sudo`. MacPorts
// commands do not apply p.Version.
//
// The zero value is ready to use and safe for concurrent calls.
//
// Examples:
//
//	mp := providers.MacPortsProvider{}
//	err := mp.Install(ctx, mgr, packages.Package{
//		Name:     "ffmpeg",
//		Package:  "ffmpeg +gpl2 +nonfree",
//		Provider: "macports",
//	})
type MacPortsProvider struct{}

// Serial returns true so [envkit.Manager.Install] and [envkit.Manager.Upgrade]
// run MacPorts mutations one package at a time rather than contending on the
// MacPorts registry lock.
func (MacPortsProvider) Serial() bool { return true }

// CheckURL validates that p.URL is empty; MacPorts installs by port name and
// optional variants in p.Package while documentation links belong in p.Docs.
//
// Arguments:
//   - p: package entry being validated; only p.URL is inspected.
//
// Returns nil when p.URL is empty, or an error otherwise.
//
// Examples:
//
//	err := (providers.MacPortsProvider{}).CheckURL(packages.Package{Name: "ripgrep"})
func (MacPortsProvider) CheckURL(p packages.Package) error {
	if p.URL != "" {
		return errors.New("macports does not support url; use package instead")
	}
	return nil
}

// Install installs p via `sudo port install <port> [variants...]`.
//
// Impact: invokes `sudo`, splitting p.PkgName() on whitespace so variant flags
// (such as "ffmpeg +gpl2 +nonfree") are passed as separate arguments.
//
// Arguments:
//   - ctx: context controlling cancellation of `sudo port install`.
//   - m: non-nil manager used for Exec calls.
//   - p: package entry; p.PkgName() supplies the port name and optional variants.
//
// Returns any error from `sudo port install`.
//
// Examples:
//
//	err := (providers.MacPortsProvider{}).Install(ctx, mgr, packages.Package{
//		Name:    "ffmpeg",
//		Package: "ffmpeg +gpl2 +nonfree",
//	})
func (MacPortsProvider) Install(ctx context.Context, m *packages.Manager, p packages.Package) error {
	args := append([]string{"port", "install"}, strings.Fields(p.PkgName())...)
	_, err := m.Exec(ctx, "sudo", args...)
	return err
}

// Upgrade upgrades p via `sudo port upgrade <port> [variants...]`.
//
// Impact: invokes `sudo`, passing whitespace-split tokens from p.PkgName().
//
// Arguments:
//   - ctx: context controlling cancellation of `sudo port upgrade`.
//   - m: non-nil manager used for Exec calls.
//   - p: package entry to upgrade.
//
// Returns any error from `sudo port upgrade`.
//
// Examples:
//
//	err := (providers.MacPortsProvider{}).Upgrade(ctx, mgr, packages.Package{Name: "curl"})
func (MacPortsProvider) Upgrade(ctx context.Context, m *packages.Manager, p packages.Package) error {
	args := append([]string{"port", "upgrade"}, strings.Fields(p.PkgName())...)
	_, err := m.Exec(ctx, "sudo", args...)
	return err
}

// Uninstall removes p via `sudo port uninstall <port>`, stripping any
// `+variant` tokens from p.PkgName() via [macportsBasePort].
//
// Impact: invokes `sudo` to remove the base port from the MacPorts registry.
//
// Arguments:
//   - ctx: context controlling cancellation of `sudo port uninstall`.
//   - m: non-nil manager used for Exec calls.
//   - p: package entry to remove.
//
// Returns any error from `sudo port uninstall`.
//
// Examples:
//
//	err := (providers.MacPortsProvider{}).Uninstall(ctx, mgr, packages.Package{
//		Name:    "ffmpeg",
//		Package: "ffmpeg +gpl2 +nonfree",
//	})
func (MacPortsProvider) Uninstall(ctx context.Context, m *packages.Manager, p packages.Package) error {
	_, err := m.Exec(ctx, "sudo", "port", "uninstall", macportsBasePort(p.PkgName()))
	return err
}

// Status reports whether p is actively installed in MacPorts by scanning the
// memoized `port installed` output for a line matching
// `<port> @<version> ... (active)` (case-insensitive port name match).
//
// Impact: shares the memo cache key "port installed" with
// [MacPortsProvider.InstalledVersion]; inactive installed ports (lines without
// "(active)") report false.
//
// Arguments:
//   - ctx: context controlling cancellation of `port installed`.
//   - m: non-nil manager providing Memo and Query.
//   - p: package entry to look up; variants in p.PkgName() are stripped via
//     [macportsBasePort].
//
// Returns (true, nil) if an active port matches, or (false, nil) when absent,
// inactive, or when `port installed` fails; never returns a non-nil error.
// Safe for concurrent use via [envkit.Manager.Memo].
//
// Examples:
//
//	ok, err := (providers.MacPortsProvider{}).Status(ctx, mgr, packages.Package{
//		Name:    "ffmpeg",
//		Package: "ffmpeg +gpl2 +nonfree",
//	})
func (MacPortsProvider) Status(
	ctx context.Context,
	m *packages.Manager,
	p packages.Package,
) (bool, error) {
	out, err := m.Memo("port installed", func() (string, error) {
		return m.Query(ctx, "port", "installed")
	})
	if err != nil {
		return false, nil
	}
	want := macportsBasePort(p.PkgName())
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 || !strings.HasPrefix(fields[1], "@") {
			continue
		}
		if strings.EqualFold(fields[0], want) && strings.Contains(line, "(active)") {
			return true, nil
		}
	}
	return false, nil
}

// macportsBasePort returns the leading port name token from a MacPorts spec,
// stripping whitespace-separated variant flags (for example
// "ffmpeg +gpl2 +nonfree" yields "ffmpeg").
func macportsBasePort(spec string) string {
	if fields := strings.Fields(spec); len(fields) > 0 {
		return fields[0]
	}
	return strings.TrimSpace(spec)
}
