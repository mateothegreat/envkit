package providers

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/mateothegreat/envkit/envkit/packages"
)

// GoProvider installs and manages Go CLI tools via `go install <module>@<ver>`.
//
// Purpose: builds and installs Go main packages into GOBIN (or the first
// GOPATH/bin directory) and removes or inspects those binaries on disk.
//
// Value: runs installs concurrently across [envkit.Manager.Workers] because
// Go's module cache is concurrency-safe, synthesizes uninstall support via
// [removeBinary], and resolves installed versions with zero subprocesses via
// [GoProvider.InstalledVersion].
//
// Impact: implements [envkit.Provider], [envkit.URLChecker], and
// [envkit.VersionProvider]; does not implement [envkit.SerialProvider].
//
// The zero value is ready to use and safe for concurrent calls.
//
// Examples:
//
//	gp := providers.GoProvider{}
//	err := gp.Install(ctx, mgr, packages.Package{
//		Name:     "air",
//		Provider: "go",
//		URL:      "github.com/air-verse/air",
//		Version:  "latest",
//	})
type GoProvider struct{}

// CheckURL validates that p.URL is a non-empty Go module path without an
// "http://" or "https://" scheme (for example "github.com/air-verse/air").
//
// Purpose: catches schemed URLs early during validation because `go install`
// rejects them.
//
// Arguments:
//   - p: package entry being validated; only p.URL is inspected.
//
// Returns nil when p.URL is non-empty and scheme-free, or an error otherwise.
//
// Examples:
//
//	err := (providers.GoProvider{}).CheckURL(packages.Package{
//		URL: "github.com/air-verse/air",
//	})
func (GoProvider) CheckURL(p packages.Package) error {
	if p.URL == "" {
		return errors.New("requires url (module path)")
	}
	if strings.HasPrefix(p.URL, "http://") || strings.HasPrefix(p.URL, "https://") {
		return errors.New("url must be a module path without http:// or https://")
	}
	return nil
}

// Install compiles and installs p via
// `go install <p.URL>@<p.VersionOrLatest()>`.
//
// Impact: downloads module dependencies into the Go module cache and writes
// the compiled executable into `GOBIN` or `<first GOPATH>/bin`. p.URL must not
// already contain an `@version` suffix.
//
// Arguments:
//   - ctx: context controlling cancellation of `go install`.
//   - m: non-nil manager used for Exec calls.
//   - p: package entry with a non-empty Go module path in p.URL and optional
//     version in p.Version (empty defaults to "latest").
//
// Returns an error if p.URL is empty or `go install` fails.
//
// Examples:
//
//	err := (providers.GoProvider{}).Install(ctx, mgr, packages.Package{
//		Name:    "air",
//		URL:     "github.com/air-verse/air",
//		Version: "v1.61.0",
//	})
func (GoProvider) Install(ctx context.Context, m *packages.Manager, p packages.Package) error {
	if p.URL == "" {
		return fmt.Errorf("go provider requires url")
	}
	_, err := m.Exec(ctx, "go", "install", p.URL+"@"+p.VersionOrLatest())
	return err
}

// Upgrade re-runs [GoProvider.Install] to fetch and rebuild the configured (or
// latest) version of p's Go module.
//
// Arguments:
//   - ctx: context controlling cancellation of `go install`.
//   - m: non-nil manager used for Exec calls.
//   - p: package entry to upgrade.
//
// Returns any error produced by [GoProvider.Install].
//
// Examples:
//
//	err := (providers.GoProvider{}).Upgrade(ctx, mgr, pkg)
func (g GoProvider) Upgrade(ctx context.Context, m *packages.Manager, p packages.Package) error {
	return g.Install(ctx, m, p)
}

// Uninstall deletes `<goBinDir>/<p.BinName()>` via [removeBinary].
//
// Why it exists: the Go toolchain provides no `go uninstall` subcommand, so
// uninstall resolves GOBIN/GOPATH/bin via [goBinDir] and removes the binary
// directly.
//
// Impact: permanently deletes the compiled binary when m.DryRun is false;
// fails if the binary is absent from [goBinDir].
//
// Arguments:
//   - ctx: context controlling cancellation of `go env` queries.
//   - m: non-nil manager providing Query, DryRun, and Logf.
//   - p: package entry whose executable name is removed.
//
// Returns nil on removal or dry run, or an error from [goBinDir] or
// [removeBinary].
//
// Examples:
//
//	err := (providers.GoProvider{}).Uninstall(ctx, mgr, packages.Package{
//		Name:       "air",
//		Executable: "air",
//	})
func (GoProvider) Uninstall(ctx context.Context, m *packages.Manager, p packages.Package) error {
	dir, err := goBinDir(ctx, m)
	if err != nil {
		return err
	}
	return removeBinary(m, dir, p.BinName())
}

// Status reports whether `<goBinDir>/<p.BinName()>` exists on disk.
//
// Arguments:
//   - ctx: context controlling cancellation of `go env` queries.
//   - m: non-nil manager used to resolve GOBIN/GOPATH.
//   - p: package entry to inspect.
//
// Returns (true, nil) if the binary exists in [goBinDir], (false, nil) if it
// does not exist, or (false, err) if [goBinDir] or [os.Stat] fails. Runs
// unmemoized `go env` queries per call.
//
// Examples:
//
//	ok, err := (providers.GoProvider{}).Status(ctx, mgr, packages.Package{
//		Name:       "air",
//		Executable: "air",
//	})
func (GoProvider) Status(ctx context.Context, m *packages.Manager, p packages.Package) (bool, error) {
	dir, err := goBinDir(ctx, m)
	if err != nil {
		return false, err
	}
	_, err = os.Stat(filepath.Join(dir, p.BinName()))
	if os.IsNotExist(err) {
		return false, nil
	}
	return err == nil, err
}

// goBinDir resolves where `go install` writes executables: `go env GOBIN` when
// non-empty, otherwise `<first GOPATH entry>/bin`.
func goBinDir(ctx context.Context, m *packages.Manager) (string, error) {
	out, err := m.Query(ctx, "go", "env", "GOBIN")
	if err != nil {
		return "", err
	}
	if dir := strings.TrimSpace(out); dir != "" {
		return dir, nil
	}
	out, err = m.Query(ctx, "go", "env", "GOPATH")
	if err != nil {
		return "", err
	}
	gopath := filepath.SplitList(strings.TrimSpace(out))
	if len(gopath) == 0 || gopath[0] == "" {
		return "", fmt.Errorf("could not determine GOPATH")
	}
	return filepath.Join(gopath[0], "bin"), nil
}
