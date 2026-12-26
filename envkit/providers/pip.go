package providers

import (
	"context"
	"errors"
	"strings"

	"github.com/mateothegreat/envkit/envkit"
)

// PipProvider manages Python CLI packages through `pip3`.
//
// It implements [envkit.SerialProvider] because concurrent `pip3 install` calls
// contend on the shared Python site-packages directory, and [envkit.URLChecker]
// to allow PyPI package names (empty `url`) or `git+`/`http://`/`https://`
// package sources.
type PipProvider struct{}

// Serial returns true so [envkit.Manager.Install] runs pip operations one
// package at a time.
func (PipProvider) Serial() bool { return true }

// CheckURL validates p.URL when set: empty installs from PyPI via p.PkgName(),
// while non-empty URLs must start with `git+`, `http://`, or `https://`.
//
// Parameters:
//   - p: package entry being validated.
func (PipProvider) CheckURL(p envkit.Package) error {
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

// Install installs p via `pip3 install <spec>`.
//
// On PEP 668 externally-managed Python environments (such as Homebrew Python
// 3.12+), if `pip3 install` fails with `externally-managed-environment`, it
// retries with `--break-system-packages`.
//
// Parameters:
//   - ctx: context controlling command cancellation.
//   - m: manager used for Exec calls.
//   - p: package entry specifying package/url and optional version pin.
func (PipProvider) Install(ctx context.Context, m *envkit.Manager, p envkit.Package) error {
	return pipExec(ctx, m, "install", pyInstallSpec(p))
}

// Upgrade upgrades p via `pip3 install --upgrade <spec>`.
//
// Parameters:
//   - ctx: context controlling command cancellation.
//   - m: manager used for Exec calls.
//   - p: package entry to upgrade.
func (PipProvider) Upgrade(ctx context.Context, m *envkit.Manager, p envkit.Package) error {
	return pipExec(ctx, m, "install", "--upgrade", pyInstallSpec(p))
}

// Uninstall removes p via `pip3 uninstall -y <pkg>`.
//
// Parameters:
//   - ctx: context controlling command cancellation.
//   - m: manager used for Exec calls.
//   - p: package entry to remove.
func (PipProvider) Uninstall(ctx context.Context, m *envkit.Manager, p envkit.Package) error {
	return pipExec(ctx, m, "uninstall", "-y", pyBasePackage(p.PkgName()))
}

// Status reports whether p is installed by querying `pip3 list --format=freeze`
// once per [envkit.Manager] via [envkit.Manager.Memo] and matching normalized
// Python distribution names (PEP 503).
//
// Parameters:
//   - ctx: context controlling command cancellation.
//   - m: manager providing Memo and Query.
//   - p: package entry to inspect.
func (PipProvider) Status(ctx context.Context, m *envkit.Manager, p envkit.Package) (bool, error) {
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

// pipExec runs `pip3 <args...>` and retries with `--break-system-packages`
// inserted after the subcommand when pip rejects the operation due to PEP 668
// (`externally-managed-environment`).
func pipExec(ctx context.Context, m *envkit.Manager, args ...string) error {
	_, err := m.Exec(ctx, "pip3", args...)
	if err != nil && strings.Contains(err.Error(), "externally-managed-environment") && len(args) > 0 {
		retry := make([]string, 0, len(args)+1)
		retry = append(retry, args[0], "--break-system-packages")
		retry = append(retry, args[1:]...)
		_, err = m.Exec(ctx, "pip3", retry...)
	}
	return err
}
