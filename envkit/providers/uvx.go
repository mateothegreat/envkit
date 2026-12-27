package providers

import (
	"context"
	"errors"
	"strings"

	"github.com/mateothegreat/envkit/envkit/packages"
)

// UvxProvider manages persistent Python CLI tools through Astral's `uv tool`
// interface (`uv tool install`, `uv tool upgrade`, `uv tool uninstall`, and
// `uv tool list`).
//
// Purpose: installs isolated Python CLI tools declared with `provider: uvx` in
// packages.yaml, supporting PyPI names (with optional PEP 508 extras such as
// `mypy[faster-cache,reports]`), version pins/ranges, and `git+`/`http://`/
// `https://` VCS or archive sources.
//
// Value: supports concurrent installs across [envkit.Manager.Workers] (uv
// isolates each tool in its own virtual environment), distinguishes in-place
// `uv tool upgrade` from forced re-installs for pinned/URL specs, and memoizes
// `uv tool list` with PEP 503 name normalization.
//
// Impact: implements [envkit.Provider], [envkit.URLChecker], and
// [envkit.VersionProvider]; does not implement [envkit.SerialProvider]. Also
// hosts shared Python requirement helpers ([pyInstallSpec], [pyBasePackage],
// and [normalizePyPkg]) used by [PipProvider].
//
// The zero value is ready to use and safe for concurrent calls.
//
// Examples:
//
//	up := providers.UvxProvider{}
//	err := up.Install(ctx, mgr, packages.Package{
//		Name:       "mypy",
//		Executable: "mypy",
//		Package:    "mypy[faster-cache,reports]",
//		Provider:   "uvx",
//		Version:    "1.13.0",
//	})
type UvxProvider struct{}

// CheckURL validates p.URL when set: empty installs from PyPI via p.PkgName(),
// while non-empty URLs must start with "git+", "http://", or "https://".
//
// Arguments:
//   - p: package entry being validated; only p.URL is inspected.
//
// Returns nil when p.URL is empty or uses a supported scheme, or an error.
//
// Examples:
//
//	err := (providers.UvxProvider{}).CheckURL(packages.Package{
//		Name: "http",
//		URL:  "git+https://github.com/httpie/cli",
//	})
func (UvxProvider) CheckURL(p packages.Package) error {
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

// Install installs p persistently via `uv tool install <spec>` (formatted by
// [pyInstallSpec]).
//
// Impact: creates an isolated virtual environment for p under uv's tool
// directory and exposes its entry-point executables on uv's tool bin path.
//
// Arguments:
//   - ctx: context controlling cancellation of `uv tool install`.
//   - m: non-nil manager used for Exec calls.
//   - p: package entry specifying Package/URL, optional extras, and optional
//     version pin or PEP 440 constraint.
//
// Returns any error from `uv tool install`.
//
// Examples:
//
//	err := (providers.UvxProvider{}).Install(ctx, mgr, packages.Package{
//		Name:    "ruff",
//		Package: "ruff",
//		Version: ">=0.3,<0.4",
//	})
func (UvxProvider) Install(ctx context.Context, m *packages.Manager, p packages.Package) error {
	_, err := m.Exec(ctx, "uv", "tool", "install", pyInstallSpec(p))
	return err
}

// Upgrade updates an installed uv tool.
//
// Impact: for unpinned PyPI tools (p.URL == "" and p.VersionOrLatest() ==
// "latest"), runs `uv tool upgrade <basePkg>`; for pinned versions, PEP 440
// ranges, or URL sources, runs `uv tool install --force <spec>` so updated
// constraints, extras, or VCS refs take effect.
//
// Arguments:
//   - ctx: context controlling cancellation of `uv`.
//   - m: non-nil manager used for Exec calls.
//   - p: package entry to upgrade.
//
// Returns any error from `uv tool upgrade` or `uv tool install --force`.
//
// Examples:
//
//	err := (providers.UvxProvider{}).Upgrade(ctx, mgr, packages.Package{
//		Name:    "http",
//		Package: "httpie",
//	})
func (UvxProvider) Upgrade(ctx context.Context, m *packages.Manager, p packages.Package) error {
	if p.URL == "" && p.VersionOrLatest() == "latest" {
		_, err := m.Exec(ctx, "uv", "tool", "upgrade", pyBasePackage(p.PkgName()))
		return err
	}
	_, err := m.Exec(ctx, "uv", "tool", "install", "--force", pyInstallSpec(p))
	return err
}

// Uninstall removes p via `uv tool uninstall <basePkg>`, stripping extras or
// version constraints via [pyBasePackage].
//
// Arguments:
//   - ctx: context controlling cancellation of `uv tool uninstall`.
//   - m: non-nil manager used for Exec calls.
//   - p: package entry to remove.
//
// Returns any error from `uv tool uninstall`.
//
// Examples:
//
//	err := (providers.UvxProvider{}).Uninstall(ctx, mgr, packages.Package{
//		Name:    "mypy",
//		Package: "mypy[faster-cache,reports]",
//	})
func (UvxProvider) Uninstall(ctx context.Context, m *packages.Manager, p packages.Package) error {
	_, err := m.Exec(ctx, "uv", "tool", "uninstall", pyBasePackage(p.PkgName()))
	return err
}

// Status reports whether p is installed by scanning the memoized
// `uv tool list` output using PEP 503 name normalization ([normalizePyPkg]).
//
// Impact: shares the memo cache key "uv tool list" with
// [UvxProvider.InstalledVersion]. Skips blank lines and indented/bullet
// executable lines (prefixed with "-", " ", or "\t") so only top-level tool
// headers are matched.
//
// Arguments:
//   - ctx: context controlling cancellation of `uv tool list`.
//   - m: non-nil manager providing Memo and Query.
//   - p: package entry to inspect; extras/constraints in p.PkgName() are
//     stripped via [pyBasePackage].
//
// Returns (true, nil) if p is listed, or (false, nil) when absent or when
// `uv tool list` fails; never returns a non-nil error. Safe for concurrent
// use via [envkit.Manager.Memo].
//
// Examples:
//
//	ok, err := (providers.UvxProvider{}).Status(ctx, mgr, packages.Package{
//		Name:    "http",
//		Package: "httpie",
//	})
func (UvxProvider) Status(ctx context.Context, m *packages.Manager, p packages.Package) (bool, error) {
	out, err := m.Memo("uv tool list", func() (string, error) {
		return m.Query(ctx, "uv", "tool", "list")
	})
	if err != nil {
		return false, nil
	}
	want := normalizePyPkg(pyBasePackage(p.PkgName()))
	for _, line := range strings.Split(out, "\n") {
		if line == "" || strings.HasPrefix(line, "-") || strings.HasPrefix(line, " ") ||
			strings.HasPrefix(line, "\t") {
			continue
		}
		if f := strings.Fields(line); len(f) > 0 && normalizePyPkg(f[0]) == want {
			return true, nil
		}
	}
	return false, nil
}

// pyInstallSpec builds the requirement or URL argument passed to
// `uv tool install` and `pip3 install`.
//
// Purpose: translates envkit's Package fields (URL, Package, Version) into
// PEP 440 / pip / uv install syntax across [UvxProvider] and [PipProvider].
//
// Rules:
//   - Non-empty p.URL: returns `p.URL + "@" + v` when v != "latest" and p.URL
//     does not already contain "@"; otherwise returns p.URL unchanged.
//   - Empty p.URL and v == "latest": returns p.PkgName() bare.
//   - Empty p.URL and v starting with "=", ">", "<", "~", or "!": concatenates
//     `p.PkgName() + v` so PEP 440 ranges (such as ">=0.3,<0.4") pass through.
//   - Otherwise: returns `p.PkgName() + "==" + v` for exact version pins.
//
// Arguments:
//   - p: package entry whose URL, PkgName, and VersionOrLatest are formatted.
//
// Returns the formatted install specifier string.
func pyInstallSpec(p packages.Package) string {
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

// pyBasePackage strips optional PEP 508 extras (`[...]`), version specifiers,
// and direct-URL `@` suffixes so upgrade, uninstall, and status lookups across
// [UvxProvider] and [PipProvider] operate on the bare distribution name.
func pyBasePackage(pkg string) string {
	if i := strings.IndexAny(pkg, "[=><~!@"); i >= 0 {
		return strings.TrimSpace(pkg[:i])
	}
	return strings.TrimSpace(pkg)
}

// normalizePyPkg applies PEP 503 distribution name normalization (lowercasing
// and collapsing runs of '-', '_', and '.' to a single '-') for matching
// `uv tool list` and `pip3 list --format=freeze` output.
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
