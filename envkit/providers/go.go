package providers

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/mateothegreat/envkit/envkit"
)

// GoProvider installs and manages Go CLI tools via `go install <module>@<ver>`.
//
// Because `go install` compiles independent binaries into GOBIN/GOPATH/bin and
// Go's module cache is concurrency-safe, GoProvider runs in parallel across
// [envkit.Manager.Workers].
type GoProvider struct{}

// CheckURL validates that p.URL is a non-empty Go module path without an
// "http://" or "https://" scheme (for example "github.com/air-verse/air"),
// because `go install` rejects schemed URLs.
//
// Parameters:
//   - p: package entry being validated.
func (GoProvider) CheckURL(p envkit.Package) error {
	if p.URL == "" {
		return errors.New("requires url (module path)")
	}
	if strings.HasPrefix(p.URL, "http://") || strings.HasPrefix(p.URL, "https://") {
		return errors.New("url must be a module path without http:// or https://")
	}
	return nil
}

// Install compiles and installs p via `go install <p.URL>@<p.VersionOrLatest()>`.
//
// Parameters:
//   - ctx: context controlling command cancellation.
//   - m: manager used for Exec calls.
//   - p: package entry with module path in p.URL.
func (GoProvider) Install(ctx context.Context, m *envkit.Manager, p envkit.Package) error {
	if p.URL == "" {
		return fmt.Errorf("go provider requires url")
	}
	_, err := m.Exec(ctx, "go", "install", p.URL+"@"+p.VersionOrLatest())
	return err
}

// Upgrade re-runs [GoProvider.Install], which pulls and builds the configured
// version (or latest) of the module.
//
// Parameters:
//   - ctx: context controlling command cancellation.
//   - m: manager used for Exec calls.
//   - p: package entry to upgrade.
func (g GoProvider) Upgrade(ctx context.Context, m *envkit.Manager, p envkit.Package) error {
	return g.Install(ctx, m, p)
}

// Uninstall removes the compiled binary from the Go bin directory resolved by
// [goBinDir] via [removeBinary] (because Go has no built-in `go uninstall`
// subcommand). Returns an error if the binary is not present in goBinDir.
//
// Parameters:
//   - ctx: context propagated to `go env` queries.
//   - m: manager providing Query, DryRun, and Logf.
//   - p: package entry whose binary name is removed.
func (GoProvider) Uninstall(ctx context.Context, m *envkit.Manager, p envkit.Package) error {
	dir, err := goBinDir(ctx, m)
	if err != nil {
		return err
	}
	return removeBinary(m, dir, p.BinName())
}

// Status checks whether `<goBinDir>/<p.BinName()>` exists on disk.
//
// Parameters:
//   - ctx: context propagated to `go env` queries.
//   - m: manager used to resolve GOBIN/GOPATH.
//   - p: package entry to inspect.
func (GoProvider) Status(ctx context.Context, m *envkit.Manager, p envkit.Package) (bool, error) {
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

// goBinDir determines where `go install` places compiled executables: it
// queries `go env GOBIN` first and, when empty, falls back to `<first GOPATH>/bin`.
//
// Parameters:
//   - ctx: context controlling command cancellation.
//   - m: manager used for read-only Query calls.
//
// Returns the bin directory path, or an error if `go env` fails or GOPATH is empty.
func goBinDir(ctx context.Context, m *envkit.Manager) (string, error) {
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
