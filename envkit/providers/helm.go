package providers

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/mateothegreat/envkit/envkit"
)

// HelmProvider manages Helm CLI plugins via `helm plugin`.
//
// Unlike standalone executables, Helm plugins are invoked as `helm <plugin>`
// rather than placed directly on PATH, so [HelmProvider.Status] queries
// `helm plugin list` directly.
type HelmProvider struct{}

// CheckURL validates that p.URL is non-empty, since `helm plugin install`
// requires the plugin repository or archive URL.
//
// Parameters:
//   - p: package entry being validated.
func (HelmProvider) CheckURL(p envkit.Package) error {
	if p.URL == "" {
		return errors.New("requires url")
	}
	return nil
}

// Install installs the Helm plugin from p.URL via `helm plugin install`,
// appending `--version <v>` when p pins a version other than "latest".
//
// Parameters:
//   - ctx: context controlling command cancellation.
//   - m: manager used for Exec calls.
//   - p: package entry with plugin URL and optional pinned version.
func (h HelmProvider) Install(ctx context.Context, m *envkit.Manager, p envkit.Package) error {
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
// Parameters:
//   - ctx: context controlling command cancellation.
//   - m: manager used for Exec calls.
//   - p: package entry to update.
func (HelmProvider) Upgrade(ctx context.Context, m *envkit.Manager, p envkit.Package) error {
	_, err := m.Exec(ctx, "helm", "plugin", "update", p.Label())
	return err
}

// Uninstall removes an installed Helm plugin via `helm plugin uninstall <label>`.
//
// Parameters:
//   - ctx: context controlling command cancellation.
//   - m: manager used for Exec calls.
//   - p: package entry to remove.
func (HelmProvider) Uninstall(ctx context.Context, m *envkit.Manager, p envkit.Package) error {
	_, err := m.Exec(ctx, "helm", "plugin", "uninstall", p.Label())
	return err
}

// Status parses `helm plugin list` and reports whether the first whitespace-
// separated column on any line matches p.Label().
//
// Parameters:
//   - ctx: context controlling command cancellation.
//   - m: manager used for the read-only Query.
//   - p: package entry to look up.
func (HelmProvider) Status(ctx context.Context, m *envkit.Manager, p envkit.Package) (bool, error) {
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
