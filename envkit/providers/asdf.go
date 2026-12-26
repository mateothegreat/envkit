package providers

import (
	"context"
	"errors"
	"strings"
	"sync"

	"github.com/mateothegreat/envkit/envkit"
)

// AsdfProvider manages tools through the asdf version manager.
//
// Unlike Homebrew or npm, asdf installs each plugin into an isolated directory
// under ~/.asdf/installs/<plugin>, so AsdfProvider does not implement
// [envkit.SerialProvider] and can install multiple tools concurrently. Writes
// to the shared ~/.tool-versions file (`asdf set -u`) are serialized via
// asdfSetMu.
type AsdfProvider struct{}

// asdfSetMu serializes `asdf set -u` invocations across concurrent goroutines
// so parallel asdf installs do not race while rewriting ~/.tool-versions.
var asdfSetMu sync.Mutex

// Install ensures the asdf plugin for p is registered, resolves p's target
// version (expanding "latest" via `asdf latest`), installs that version, and
// sets it as the user-wide default with `asdf set -u`.
//
// Parameters:
//   - ctx: context controlling command cancellation.
//   - m: manager used for Exec/Query calls and dry-run handling.
//   - p: package entry; p.Label() names the plugin and optional p.URL specifies
//     the git repository when adding a plugin not in asdf's shortname index.
func (AsdfProvider) Install(ctx context.Context, m *envkit.Manager, p envkit.Package) error {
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

// Upgrade updates the asdf plugin repository for p and then runs
// [AsdfProvider.Install] to install and activate the configured (or latest)
// version.
//
// Parameters:
//   - ctx: context controlling command cancellation.
//   - m: manager used for Exec/Query calls.
//   - p: package entry to upgrade.
func (AsdfProvider) Upgrade(ctx context.Context, m *envkit.Manager, p envkit.Package) error {
	if _, err := m.Exec(ctx, "asdf", "plugin", "update", p.Label()); err != nil {
		return err
	}
	return AsdfProvider{}.Install(ctx, m, p)
}

// Uninstall resolves p's configured (or latest) version and removes it with
// `asdf uninstall <plugin> <version>`.
//
// Parameters:
//   - ctx: context controlling command cancellation.
//   - m: manager used for Exec/Query calls.
//   - p: package entry to uninstall.
func (AsdfProvider) Uninstall(ctx context.Context, m *envkit.Manager, p envkit.Package) error {
	v, err := asdfVersion(ctx, m, p)
	if err != nil {
		return err
	}
	_, err = m.Exec(ctx, "asdf", "uninstall", p.Label(), v)
	return err
}

// Status reports whether at least one version of p is installed in asdf by
// parsing `asdf list <plugin>`.
//
// When the plugin is not yet added or has no installed versions, asdf exits
// non-zero or prints a line starting with "No "; both cases return (false, nil)
// rather than an error so missing tools display cleanly as "not installed".
//
// Parameters:
//   - ctx: context controlling command cancellation.
//   - m: manager used to execute the read-only Query.
//   - p: package entry to inspect.
func (AsdfProvider) Status(ctx context.Context, m *envkit.Manager, p envkit.Package) (bool, error) {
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

// asdfEnsurePlugin checks `asdf plugin list` and runs `asdf plugin add` (with
// p.URL when set) if p's plugin is not already installed.
//
// Parameters:
//   - ctx: context controlling command cancellation.
//   - m: manager used for Query and Exec.
//   - p: package whose plugin is ensured.
func asdfEnsurePlugin(ctx context.Context, m *envkit.Manager, p envkit.Package) error {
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

// asdfVersion returns p's pinned version, or queries `asdf latest <plugin>`
// when p.VersionOrLatest() is "latest".
//
// In dry-run mode, if `asdf latest` fails (for example because the plugin has
// not actually been added yet), it returns the placeholder "<latest>" so
// dry-run output can still show the commands that would execute.
//
// Parameters:
//   - ctx: context controlling command cancellation.
//   - m: manager used for Query and checking DryRun.
//   - p: package whose version is resolved.
func asdfVersion(ctx context.Context, m *envkit.Manager, p envkit.Package) (string, error) {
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
