package providers

import (
	"context"
	"errors"
	"strings"

	"github.com/mateothegreat/envkit/envkit"
)

// UvxProvider manages persistent Python CLI tools through Astral's `uv` tool
// interface (`uv tool install`, `uv tool upgrade`, `uv tool uninstall`, and
// `uv tool list`).
//
// In packages.yaml, entries set `provider: uvx` and declare the PyPI package
// name (optionally with extras such as `mypy[faster-cache,reports]`) in
// `package:`. An optional `url` starting with `git+`, `http://`, or `https://`
// installs directly from a VCS or archive source instead of PyPI.
type UvxProvider struct{}

// CheckURL validates p.URL when set: empty uses PyPI via p.PkgName(), while
// non-empty URLs must use a `git+`, `http://`, or `https://` source supported
// by `uv tool install`.
//
// Parameters:
//   - p: package entry being validated.
func (UvxProvider) CheckURL(p envkit.Package) error {
	if p.URL == "" {
		return nil
	}
	if strings.HasPrefix(p.URL, "git+") ||
		strings.HasPrefix(p.URL, "http://") ||
		strings.HasPrefix(p.URL, "https://") {
		return nil
	}
	return errors.New("uvx url must start with git+, http://, or https://")
}

// Install installs p persistently via `uv tool install <spec>`.
//
// Parameters:
//   - ctx: context controlling command cancellation.
//   - m: manager used for Exec calls.
//   - p: package entry specifying package/url and optional version pin.
func (UvxProvider) Install(ctx context.Context, m *envkit.Manager, p envkit.Package) error {
	_, err := m.Exec(ctx, "uv", "tool", "install", pyInstallSpec(p))
	return err
}

// Upgrade updates p. For unpinned PyPI tools (`version: latest`), it runs
// `uv tool upgrade <pkg>`; for pinned versions, ranges, or URL sources, it
// re-installs via `uv tool install --force <spec>` so updated constraints or
// tags take effect.
//
// Parameters:
//   - ctx: context controlling command cancellation.
//   - m: manager used for Exec calls.
//   - p: package entry to upgrade.
func (UvxProvider) Upgrade(ctx context.Context, m *envkit.Manager, p envkit.Package) error {
	if p.URL == "" && p.VersionOrLatest() == "latest" {
		_, err := m.Exec(ctx, "uv", "tool", "upgrade", pyBasePackage(p.PkgName()))
		return err
	}
	_, err := m.Exec(ctx, "uv", "tool", "install", "--force", pyInstallSpec(p))
	return err
}

// Uninstall removes p via `uv tool uninstall <pkg>`.
//
// Parameters:
//   - ctx: context controlling command cancellation.
//   - m: manager used for Exec calls.
//   - p: package entry to remove.
func (UvxProvider) Uninstall(ctx context.Context, m *envkit.Manager, p envkit.Package) error {
	_, err := m.Exec(ctx, "uv", "tool", "uninstall", pyBasePackage(p.PkgName()))
	return err
}

// Status reports whether p is installed by querying `uv tool list` once per
// [envkit.Manager] via [envkit.Manager.Memo] and matching normalized Python
// package names (PEP 503).
//
// Parameters:
//   - ctx: context controlling command cancellation.
//   - m: manager providing Memo and Query.
//   - p: package entry to inspect.
func (UvxProvider) Status(ctx context.Context, m *envkit.Manager, p envkit.Package) (bool, error) {
	out, err := m.Memo("uv tool list", func() (string, error) {
		return m.Query(ctx, "uv", "tool", "list")
	})
	if err != nil {
		return false, nil
	}
	want := normalizePyPkg(pyBasePackage(p.PkgName()))
	for _, line := range strings.Split(out, "\n") {
		if line == "" || strings.HasPrefix(line, "-") || strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") {
			continue
		}
		if f := strings.Fields(line); len(f) > 0 && normalizePyPkg(f[0]) == want {
			return true, nil
		}
	}
	return false, nil
}

// pyInstallSpec builds the package or URL argument passed to `uv tool install`
// and `pip3 install`.
func pyInstallSpec(p envkit.Package) string {
	v := p.VersionOrLatest()
	if p.URL != "" {
		if v != "latest" && !strings.Contains(p.URL, "@") {
			return p.URL + "@" + v
		}
		return p.URL
	}
	pkg := p.PkgName()
	if v == "latest" {
		return pkg
	}
	if strings.HasPrefix(v, "=") ||
		strings.HasPrefix(v, ">") ||
		strings.HasPrefix(v, "<") ||
		strings.HasPrefix(v, "~") ||
		strings.HasPrefix(v, "!") {
		return pkg + v
	}
	return pkg + "==" + v
}

// pyBasePackage strips optional PEP 508 extras (`[...]`) and version
// specifiers from a Python package requirement so upgrade/uninstall commands
// receive the bare distribution name.
func pyBasePackage(pkg string) string {
	if i := strings.IndexAny(pkg, "[=><~!@"); i >= 0 {
		return strings.TrimSpace(pkg[:i])
	}
	return strings.TrimSpace(pkg)
}

// normalizePyPkg applies PEP 503 name normalization (lowercasing and collapsing
// runs of `-`, `_`, and `.` to `-`) for matching `uv tool list` output.
func normalizePyPkg(name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	var b strings.Builder
	b.Grow(len(name))
	prevDash := false
	for _, r := range name {
		if r == '-' || r == '_' || r == '.' {
			if !prevDash {
				b.WriteByte('-')
				prevDash = true
			}
			continue
		}
		b.WriteRune(r)
		prevDash = false
	}
	return b.String()
}
