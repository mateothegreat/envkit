package providers

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/mateothegreat/envkit/envkit/packages"
)

// HelmProvider manages Helm CLI plugins via `helm plugin`.
//
// Purpose: installs, updates, uninstalls, and queries Helm plugins (invoked as
// `helm <plugin>` rather than placed on PATH as standalone binaries).
//
// Value: memoizes `helm plugin list` via [envkit.Manager.Memo] across status
// and version checks so inspecting multiple plugins spawns `helm` once.
//
// Impact: implements [envkit.Provider], [envkit.URLChecker], and
// [envkit.VersionProvider]; does not implement [envkit.SerialProvider].
//
// The zero value is ready to use and safe for concurrent calls.
//
// Examples:
//
//	hp := providers.HelmProvider{}
//	err := hp.Install(ctx, mgr, packages.Package{
//		Name:     "diff",
//		Provider: "helm",
//		URL:      "https://github.com/databus23/helm-diff",
//		Version:  "v3.9.14",
//	})
type HelmProvider struct{}

// CheckURL validates that p.URL is non-empty, because `helm plugin install`
// requires a repository or archive URL.
//
// Arguments:
//   - p: package entry being validated; only p.URL is inspected.
//
// Returns nil when p.URL is non-empty, or an error otherwise.
//
// Examples:
//
//	err := (providers.HelmProvider{}).CheckURL(packages.Package{
//		URL: "https://github.com/databus23/helm-diff",
//	})
func (HelmProvider) CheckURL(p packages.Package) error {
	if p.URL == "" {
		return errors.New("requires url")
	}
	return nil
}

// Install installs the Helm plugin at p.URL via
// `helm plugin install <url> [--version <v>]`.
//
// Impact: downloads and installs the plugin into Helm's plugin directory;
// appends `--version <v>` only when p.Version is non-empty and not "latest".
//
// Arguments:
//   - ctx: context controlling cancellation of `helm plugin install`.
//   - m: non-nil manager used for Exec calls.
//   - p: package entry with non-empty p.URL and optional version pin.
//
// Returns an error if p.URL is empty or `helm plugin install` fails.
//
// Examples:
//
//	err := (providers.HelmProvider{}).Install(ctx, mgr, packages.Package{
//		Name:    "diff",
//		URL:     "https://github.com/databus23/helm-diff",
//		Version: "v3.9.14",
//	})
func (h HelmProvider) Install(ctx context.Context, m *packages.Manager, p packages.Package) error {
	if p.URL == "" {
		return fmt.Errorf("helm provider requires url")
	}
	args := []string{"plugin", "install", p.URL}
	if v := p.VersionOrLatest(); v != "latest" {
		args = append(args, "--version", v)
	}
	_, err := m.Exec(ctx, "helm", args...)
	return err
}

// Upgrade updates an installed Helm plugin via `helm plugin update <label>`.
//
// Impact: runs the plugin's update hook via Helm; ignores p.Version.
//
// Arguments:
//   - ctx: context controlling cancellation of `helm plugin update`.
//   - m: non-nil manager used for Exec calls.
//   - p: package entry to update; p.Label() names the installed plugin.
//
// Returns any error from `helm plugin update`.
//
// Examples:
//
//	err := (providers.HelmProvider{}).Upgrade(ctx, mgr, packages.Package{Name: "diff"})
func (HelmProvider) Upgrade(ctx context.Context, m *packages.Manager, p packages.Package) error {
	_, err := m.Exec(ctx, "helm", "plugin", "update", p.Label())
	return err
}

// Uninstall removes an installed Helm plugin via
// `helm plugin uninstall <label>`.
//
// Arguments:
//   - ctx: context controlling cancellation of `helm plugin uninstall`.
//   - m: non-nil manager used for Exec calls.
//   - p: package entry to remove; p.Label() names the installed plugin.
//
// Returns any error from `helm plugin uninstall`.
//
// Examples:
//
//	err := (providers.HelmProvider{}).Uninstall(ctx, mgr, packages.Package{Name: "diff"})
func (HelmProvider) Uninstall(ctx context.Context, m *packages.Manager, p packages.Package) error {
	_, err := m.Exec(ctx, "helm", "plugin", "uninstall", p.Label())
	return err
}

// Status reports whether p.Label() appears as the first whitespace-delimited
// column of any line in the memoized `helm plugin list` output.
//
// Impact: shares the memo cache key "helm plugin list" with
// [HelmProvider.InstalledVersion]. Unlike providers that treat a missing CLI
// as uninstalled, Status propagates errors from `helm plugin list`.
//
// Arguments:
//   - ctx: context controlling cancellation of `helm plugin list`.
//   - m: non-nil manager providing Memo and Query.
//   - p: package entry to look up; p.Label() is compared case-sensitively.
//
// Returns (true, nil) if found, (false, nil) if absent, or (false, err) if
// `helm plugin list` fails. Safe for concurrent use via [envkit.Manager.Memo].
//
// Examples:
//
//	ok, err := (providers.HelmProvider{}).Status(ctx, mgr, packages.Package{Name: "diff"})
func (HelmProvider) Status(ctx context.Context, m *packages.Manager, p packages.Package) (bool, error) {
	out, err := m.Memo("helm plugin list", func() (string, error) {
		return m.Query(ctx, "helm", "plugin", "list")
	})
	if err != nil {
		return false, err
	}
	for _, line := range strings.Split(out, "\n") {
		if f := strings.Fields(line); len(f) > 0 && f[0] == p.Label() {
			return true, nil
		}
	}
	return false, nil
}
