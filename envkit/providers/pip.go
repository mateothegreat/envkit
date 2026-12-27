package providers

import (
	"context"
	"errors"
	"strings"

	"github.com/mateothegreat/envkit/envkit/packages"
)

// PipProvider manages Python CLI packages through `pip3`.
//
// Purpose: installs, upgrades, uninstalls, validates, and inspects Python
// distributions from PyPI or `git+`/`http://`/`https://` sources, handling
// PEP 668 externally-managed Python environments automatically.
//
// Value: serializes mutations via [envkit.SerialProvider] to prevent
// concurrent writes to the shared site-packages directory, retries PEP 668
// errors with `--break-system-packages`, and memoizes
// `pip3 list --format=freeze` with PEP 503 name normalization.
//
// Impact: implements [envkit.Provider], [envkit.SerialProvider],
// [envkit.URLChecker], and [envkit.VersionProvider]. Retrying with
// `--break-system-packages` modifies the externally-managed Python environment
// when pip3 rejects the initial command.
//
// The zero value is ready to use and safe for concurrent calls.
//
// Examples:
//
//	pp := providers.PipProvider{}
//	err := pp.Install(ctx, mgr, packages.Package{
//		Name:       "http",
//		Executable: "http",
//		Package:    "httpie",
//		Provider:   "pip",
//		Version:    "latest",
//	})
type PipProvider struct{}

// Serial returns true so [envkit.Manager.Install] and [envkit.Manager.Upgrade]
// run pip3 operations one package at a time.
func (PipProvider) Serial() bool { return true }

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
//	err := (providers.PipProvider{}).CheckURL(packages.Package{
//		Name: "http",
//		URL:  "git+https://github.com/httpie/cli",
//	})
func (PipProvider) CheckURL(p packages.Package) error {
	if p.URL == "" {
		return nil
	}
	if strings.HasPrefix(p.URL, "git+") ||
		strings.HasPrefix(p.URL, "http://") ||
		strings.HasPrefix(p.URL, "https://") {
		return nil
	}
	return errors.New("pip url must start with git+, http://, or https://")
}

// Install installs p via `pip3 install <spec>` (built by [pyInstallSpec]),
// retrying once with `--break-system-packages` on PEP 668 errors via [pipExec].
//
// Impact: installs the package and its dependencies into the active `pip3`
// Python environment.
//
// Arguments:
//   - ctx: context controlling cancellation of `pip3`.
//   - m: non-nil manager used for Exec calls.
//   - p: package entry specifying Package/URL, optional PEP 508 extras, and
//     optional version pin or constraint.
//
// Returns any error from `pip3 install` (or from the PEP 668 retry).
//
// Examples:
//
//	err := (providers.PipProvider{}).Install(ctx, mgr, packages.Package{
//		Name:    "mypy",
//		Package: "mypy[reports]",
//		Version: "1.13.0",
//	})
func (PipProvider) Install(ctx context.Context, m *packages.Manager, p packages.Package) error {
	return pipExec(ctx, m, "install", pyInstallSpec(p))
}

// Upgrade upgrades p via `pip3 install --upgrade <spec>`, retrying once with
// `--break-system-packages` on PEP 668 errors via [pipExec].
//
// Arguments:
//   - ctx: context controlling cancellation of `pip3`.
//   - m: non-nil manager used for Exec calls.
//   - p: package entry to upgrade.
//
// Returns any error from `pip3 install --upgrade`.
//
// Examples:
//
//	err := (providers.PipProvider{}).Upgrade(ctx, mgr, packages.Package{
//		Name:    "http",
//		Package: "httpie",
//	})
func (PipProvider) Upgrade(ctx context.Context, m *packages.Manager, p packages.Package) error {
	return pipExec(ctx, m, "install", "--upgrade", pyInstallSpec(p))
}

// Uninstall removes p via `pip3 uninstall -y <basePkg>`, stripping extras or
// version constraints via [pyBasePackage] and retrying once with
// `--break-system-packages` on PEP 668 errors via [pipExec].
//
// Arguments:
//   - ctx: context controlling cancellation of `pip3`.
//   - m: non-nil manager used for Exec calls.
//   - p: package entry to remove.
//
// Returns any error from `pip3 uninstall`.
//
// Examples:
//
//	err := (providers.PipProvider{}).Uninstall(ctx, mgr, packages.Package{
//		Name:    "mypy",
//		Package: "mypy[reports]",
//	})
func (PipProvider) Uninstall(ctx context.Context, m *packages.Manager, p packages.Package) error {
	return pipExec(ctx, m, "uninstall", "-y", pyBasePackage(p.PkgName()))
}

// Status reports whether p is installed by scanning the memoized
// `pip3 list --format=freeze` output using PEP 503 name normalization
// ([normalizePyPkg]).
//
// Impact: shares the memo cache key "pip3 list --format=freeze" with
// [PipProvider.InstalledVersion]. Recognizes both `name==version` and direct
// URL `name @ url` entries while skipping blank lines, comments (`#`), and
// editable installs (`-e `).
//
// Arguments:
//   - ctx: context controlling cancellation of `pip3 list`.
//   - m: non-nil manager providing Memo and Query.
//   - p: package entry to inspect; extras/constraints in p.PkgName() are
//     stripped via [pyBasePackage].
//
// Returns (true, nil) if a matching distribution is listed, or (false, nil)
// when absent or when `pip3 list` fails; never returns a non-nil error. Safe
// for concurrent use via [envkit.Manager.Memo].
//
// Examples:
//
//	ok, err := (providers.PipProvider{}).Status(ctx, mgr, packages.Package{
//		Name:    "pre-commit",
//		Package: "pre_commit",
//	})
func (PipProvider) Status(ctx context.Context, m *packages.Manager, p packages.Package) (bool, error) {
	out, err := m.Memo("pip3 list --format=freeze", func() (string, error) {
		return m.Query(ctx, "pip3", "list", "--format=freeze")
	})
	if err != nil {
		return false, nil
	}
	want := normalizePyPkg(pyBasePackage(p.PkgName()))
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "-e ") {
			continue
		}
		name := line
		if i := strings.Index(name, "=="); i >= 0 {
			name = name[:i]
		} else if i := strings.Index(name, " @ "); i >= 0 {
			name = name[:i]
		}
		if normalizePyPkg(name) == want {
			return true, nil
		}
	}
	return false, nil
}

// pipExec runs `pip3 <args...>` via m.Exec and, when pip3 rejects the command
// with a PEP 668 "externally-managed-environment" error, retries once with
// `--break-system-packages` inserted immediately after args[0].
//
// Purpose: keeps pip3 installs, upgrades, and uninstalls working out of the
// box on externally-managed system/Homebrew Python 3.12+ installations without
// unconditionally passing `--break-system-packages` to older pip versions that
// do not recognize the flag.
//
// Arguments:
//   - ctx: context controlling cancellation of `pip3`.
//   - m: non-nil manager used for Exec calls.
//   - args: `pip3` subcommand and flags (args[0] is the subcommand such as
//     "install" or "uninstall"); when empty, no retry is attempted.
//
// Returns nil on success (initial or retry), or the last execution error.
func pipExec(ctx context.Context, m *packages.Manager, args ...string) error {
	_, err := m.Exec(ctx, "pip3", args...)
	if err != nil && strings.Contains(err.Error(), "externally-managed-environment") &&
		len(args) > 0 {
		retry := make([]string, 0, len(args)+1)
		retry = append(retry, args[0], "--break-system-packages")
		retry = append(retry, args[1:]...)
		_, err = m.Exec(ctx, "pip3", retry...)
	}
	return err
}
