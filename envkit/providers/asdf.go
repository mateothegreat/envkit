package providers

import (
	"context"
	"errors"
	"strings"
	"sync"

	"github.com/mateothegreat/envkit/envkit/packages"
)

// AsdfProvider manages versioned CLI runtimes and tools through the `asdf`
// version manager.
//
// Purpose: installs, upgrades, uninstalls, and inspects tools managed as asdf
// plugins, including optional custom plugin repository URLs and user-wide
// default activation via `asdf set -u`.
//
// Value: lets multiple asdf tools install concurrently across
// [envkit.Manager.Workers] while serializing writes to the shared
// ~/.tool-versions file through [asdfSetMu].
//
// Impact: implements [envkit.Provider] and [envkit.VersionProvider]; does not
// implement [envkit.SerialProvider] or [envkit.URLChecker] (any non-empty
// p.URL is passed directly to `asdf plugin add`).
//
// The zero value is ready to use and safe for concurrent calls.
//
// Examples:
//
//	var p envkit.Provider = providers.AsdfProvider{}
//	err := p.Install(ctx, mgr, packages.Package{
//		Name:     "jq",
//		Provider: "asdf",
//		URL:      "https://github.com/asdf-community/asdf-jq.git",
//	})
type AsdfProvider struct{}

// asdfSetMu serializes `asdf set -u` invocations process-wide so concurrent
// asdf installs do not race while rewriting ~/.tool-versions.
var asdfSetMu sync.Mutex

// Install ensures the asdf plugin for p is added, resolves p's version
// (querying `asdf latest` when version is empty or "latest"), installs that
// version via `asdf install`, and sets it as the user-wide default with
// `asdf set -u`.
//
// Impact: adds the plugin under asdf if missing, installs the resolved version
// into ~/.asdf/installs/<plugin>, and rewrites ~/.tool-versions under
// [asdfSetMu]. In dry-run mode, mutating commands are only logged and a failed
// `asdf latest` falls back to the placeholder "<latest>".
//
// Arguments:
//   - ctx: context controlling cancellation of all `asdf` subprocesses.
//   - m: non-nil manager used for Exec, Query, and DryRun handling.
//   - p: package entry; p.Label() names the plugin, p.URL optionally specifies
//     the git repository for `asdf plugin add`, and p.Version pins a version
//     (empty or "latest" queries `asdf latest`).
//
// Returns the first error from plugin listing/addition, version resolution,
// installation, or `asdf set -u`. Safe for concurrent calls across different
// plugins; `asdf set -u` is serialized via [asdfSetMu].
//
// Examples:
//
//	err := (providers.AsdfProvider{}).Install(ctx, mgr, packages.Package{
//		Name:    "golang",
//		Version: "1.27.5",
//	})
func (AsdfProvider) Install(ctx context.Context, m *packages.Manager, p packages.Package) error {
	if err := asdfEnsurePlugin(ctx, m, p); err != nil {
		return err
	}
	v, err := asdfVersion(ctx, m, p)
	if err != nil {
		return err
	}
	if _, err := m.Exec(ctx, "asdf", "install", p.Label(), v); err != nil {
		return err
	}
	asdfSetMu.Lock()
	defer asdfSetMu.Unlock()
	_, err = m.Exec(ctx, "asdf", "set", "-u", p.Label(), v)
	return err
}

// Upgrade updates p's asdf plugin repository via `asdf plugin update` and then
// delegates to [AsdfProvider.Install] to install and activate the configured
// (or latest) version.
//
// Impact: mutates the local plugin git repository before installing and
// rewriting ~/.tool-versions.
//
// Arguments:
//   - ctx: context controlling cancellation of `asdf` subprocesses.
//   - m: non-nil manager used for Exec and Query calls.
//   - p: package entry to upgrade; p.Label() identifies the plugin.
//
// Returns any error from `asdf plugin update` or the subsequent
// [AsdfProvider.Install] call.
//
// Examples:
//
//	err := (providers.AsdfProvider{}).Upgrade(ctx, mgr, packages.Package{Name: "jq"})
func (AsdfProvider) Upgrade(ctx context.Context, m *packages.Manager, p packages.Package) error {
	if _, err := m.Exec(ctx, "asdf", "plugin", "update", p.Label()); err != nil {
		return err
	}
	return AsdfProvider{}.Install(ctx, m, p)
}

// Uninstall resolves p's configured (or latest) version and removes it with
// `asdf uninstall <plugin> <version>`.
//
// Impact: removes only the resolved version directory; it does not remove the
// asdf plugin or clear ~/.tool-versions. When p.Version is empty or "latest",
// the version is resolved live via `asdf latest`, which may fail if a newer
// upstream release exists than the version originally installed.
//
// Arguments:
//   - ctx: context controlling cancellation of `asdf` subprocesses.
//   - m: non-nil manager used for Query and Exec calls.
//   - p: package entry to uninstall; p.Label() identifies the plugin.
//
// Returns any error from version resolution or `asdf uninstall`.
//
// Examples:
//
//	err := (providers.AsdfProvider{}).Uninstall(ctx, mgr, packages.Package{
//		Name:    "golang",
//		Version: "1.27.5",
//	})
func (AsdfProvider) Uninstall(ctx context.Context, m *packages.Manager, p packages.Package) error {
	v, err := asdfVersion(ctx, m, p)
	if err != nil {
		return err
	}
	_, err = m.Exec(ctx, "asdf", "uninstall", p.Label(), v)
	return err
}

// Status reports whether at least one version of p is installed in asdf by
// running `asdf list <plugin>` and looking for a non-empty version line.
//
// Value: treats non-zero exit codes (plugin absent or no versions installed)
// and lines starting with "No " as (false, nil) so missing tools report
// cleanly as uninstalled rather than failing batch status checks.
//
// Arguments:
//   - ctx: context controlling cancellation of the read-only query.
//   - m: non-nil manager used for [envkit.Manager.Query].
//   - p: package entry to inspect; p.Label() names the plugin.
//
// Returns (true, nil) if any installed version line (with optional leading
// "*" trimmed) is present, and (false, nil) otherwise; never returns a non-nil
// error. Runs an unmemoized `asdf list` subprocess per call.
//
// Examples:
//
//	installed, err := (providers.AsdfProvider{}).Status(ctx, mgr, packages.Package{Name: "jq"})
func (AsdfProvider) Status(ctx context.Context, m *packages.Manager, p packages.Package) (bool, error) {
	out, err := m.Query(ctx, "asdf", "list", p.Label())
	if err != nil {
		return false, nil // plugin missing or no versions
	}
	for _, line := range strings.Split(out, "\n") {
		s := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "*"))
		if s != "" && !strings.HasPrefix(s, "No ") {
			return true, nil
		}
	}
	return false, nil
}

// asdfEnsurePlugin queries `asdf plugin list` and runs `asdf plugin add` (with
// p.URL appended when non-empty) if p.Label() is not already registered.
func asdfEnsurePlugin(ctx context.Context, m *packages.Manager, p packages.Package) error {
	out, err := m.Query(ctx, "asdf", "plugin", "list")
	if err != nil {
		return err
	}
	for _, line := range strings.Split(out, "\n") {
		if f := strings.Fields(line); len(f) > 0 && f[0] == p.Label() {
			return nil
		}
	}
	args := []string{"plugin", "add", p.Label()}
	if p.URL != "" {
		args = append(args, p.URL)
	}
	_, err = m.Exec(ctx, "asdf", args...)
	return err
}

// asdfVersion returns p's pinned version or resolves "latest" via `asdf latest`.
// In dry-run mode, a failed or empty query returns "<latest>" so planned
// commands still render even when the plugin has not been added yet.
func asdfVersion(ctx context.Context, m *packages.Manager, p packages.Package) (string, error) {
	if v := p.VersionOrLatest(); v != "latest" {
		return v, nil
	}
	out, err := m.Query(ctx, "asdf", "latest", p.Label())
	v := strings.TrimSpace(out)
	if err != nil || v == "" {
		if m.DryRun {
			return "<latest>", nil
		}
		if err == nil {
			err = errors.New("asdf latest returned no version")
		}
		return "", err
	}
	return v, nil
}
