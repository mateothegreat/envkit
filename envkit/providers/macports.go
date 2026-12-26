package providers

import (
	"context"
	"errors"
	"strings"

	"github.com/mateothegreat/envkit/envkit"
)

// MacPortsProvider manages macOS packages through MacPorts (`port`).
//
// It implements [envkit.SerialProvider] because MacPorts holds a global
// registry lock during port installs/upgrades/uninstalls, and
// [envkit.URLChecker] to reject unexpected `url` fields (MacPorts installs by
// port name and optional `+variant` flags via `package`).
//
// Mutating operations (`install`, `upgrade`, `uninstall`) run through `sudo
// port`, while read-only status queries invoke `port installed` without `sudo`.
type MacPortsProvider struct{}

// Serial returns true so [envkit.Manager.Install] runs MacPorts operations one
// package at a time rather than contending on the MacPorts registry lock.
func (MacPortsProvider) Serial() bool { return true }

// CheckURL validates that p.URL is empty. MacPorts installs by port name (and
// optional variants in p.Package); human documentation links belong in p.Docs.
//
// Parameters:
//   - p: package entry being validated.
func (MacPortsProvider) CheckURL(p envkit.Package) error {
	if p.URL != "" {
		return errors.New("macports does not support url; use package instead")
	}
	return nil
}

// Install installs p via `sudo port install <pkg> [variants...]`.
//
// Parameters:
//   - ctx: context controlling command cancellation.
//   - m: manager used for Exec calls.
//   - p: package entry; p.PkgName() identifies the port and optional variants.
func (MacPortsProvider) Install(ctx context.Context, m *envkit.Manager, p envkit.Package) error {
	args := append([]string{"port", "install"}, strings.Fields(p.PkgName())...)
	_, err := m.Exec(ctx, "sudo", args...)
	return err
}

// Upgrade upgrades p via `sudo port upgrade <pkg> [variants...]`.
//
// Parameters:
//   - ctx: context controlling command cancellation.
//   - m: manager used for Exec calls.
//   - p: package entry to upgrade.
func (MacPortsProvider) Upgrade(ctx context.Context, m *envkit.Manager, p envkit.Package) error {
	args := append([]string{"port", "upgrade"}, strings.Fields(p.PkgName())...)
	_, err := m.Exec(ctx, "sudo", args...)
	return err
}

// Uninstall removes p via `sudo port uninstall <port>`. Any `+variant` tokens
// in p.PkgName() are stripped so MacPorts uninstalls the base port cleanly.
//
// Parameters:
//   - ctx: context controlling command cancellation.
//   - m: manager used for Exec calls.
//   - p: package entry to remove.
func (MacPortsProvider) Uninstall(ctx context.Context, m *envkit.Manager, p envkit.Package) error {
	_, err := m.Exec(ctx, "sudo", "port", "uninstall", macportsBasePort(p.PkgName()))
	return err
}

// Status reports whether p is actively installed in MacPorts by querying
// `port installed` once per [envkit.Manager] via [envkit.Manager.Memo] and
// matching active port lines (`<name> @<version> (active)`).
//
// Parameters:
//   - ctx: context controlling command cancellation.
//   - m: manager providing Memo and Query.
//   - p: package entry to look up.
func (MacPortsProvider) Status(ctx context.Context, m *envkit.Manager, p envkit.Package) (bool, error) {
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

// macportsBasePort extracts the port name from a Package spec that may include
// whitespace-separated variant flags (for example `"ffmpeg +gpl2 +nonfree"` ->
// `"ffmpeg"`).
func macportsBasePort(spec string) string {
	if fields := strings.Fields(spec); len(fields) > 0 {
		return fields[0]
	}
	return strings.TrimSpace(spec)
}
