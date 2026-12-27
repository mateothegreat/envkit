package providers

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/mateothegreat/envkit/envkit/packages"
)

// CurlProvider installs standalone prebuilt binaries or runs remote installer
// scripts downloaded from p.URL via `curl`.
//
// Purpose: supports tools distributed as direct HTTP(S) binary downloads or
// shell installer scripts (when [packages.Package.Interpreter] is set), writing
// binaries into [binDir] (p.Target, [envkit.Manager.InstallPath], or
// "~/.local/bin").
//
// Value: handles directory creation, executable permissions (0755), optional
// `sudo` elevation, isolated temporary execution for installer scripts, and
// automatic relocation of scripts that drop a binary in their working
// directory.
//
// Impact: implements [envkit.Provider] and [envkit.URLChecker]; does not
// implement [envkit.SerialProvider] (runs concurrently across
// [envkit.Manager.Workers]) or [envkit.VersionProvider]. Version pinning is
// not interpreted by CurlProvider and must be encoded in p.URL. When
// p.Interpreter is set, arbitrary remote code from p.URL is executed locally
// (with `sudo` when p.Sudo is true).
//
// The zero value is ready to use and safe for concurrent calls.
//
// Examples:
//
//	cp := providers.CurlProvider{}
//	err := cp.Install(ctx, mgr, packages.Package{
//		Name:       "kubectl",
//		Executable: "kubectl",
//		URL:        "https://dl.k8s.io/release/v1.32.0/bin/darwin/arm64/kubectl",
//	})
type CurlProvider struct{}

// binDir resolves the target directory for standalone binaries installed by
// [CurlProvider], [GitHubProvider], and [GitProvider]: it prefers p.Target,
// falls back to m.InstallPath, and defaults to "~/.local/bin", expanding a
// leading "~" or "~/" via [os.UserHomeDir].
func binDir(m *packages.Manager, p packages.Package) (string, error) {
	dir := p.Target
	if dir == "" {
		dir = m.InstallPath
	}
	if dir == "" {
		dir = "~/.local/bin"
	}
	if strings.HasPrefix(dir, "~/") || dir == "~" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(home, strings.TrimPrefix(dir, "~"))
	}
	return dir, nil
}

// CheckURL validates that p.URL is non-empty and begins with "http://" or
// "https://".
//
// Arguments:
//   - p: package entry being validated; only p.URL is inspected.
//
// Returns nil when p.URL has an HTTP(S) scheme, or a descriptive error.
//
// Examples:
//
//	err := (providers.CurlProvider{}).CheckURL(packages.Package{
//		URL: "https://example.com/tool",
//	})
func (CurlProvider) CheckURL(p packages.Package) error {
	if p.URL == "" {
		return errors.New("requires url to the binary")
	}
	if !strings.HasPrefix(p.URL, "http://") && !strings.HasPrefix(p.URL, "https://") {
		return errors.New("url must start with http:// or https://")
	}
	return nil
}

// Install downloads p.URL with `curl -fsSL` and either installs it as an
// executable binary or executes it through p.Interpreter.
//
// Impact: when p.Interpreter is empty, creates [binDir], writes
// `<binDir>/<p.BinName()>`, and sets mode 0755 (wrapping `mkdir`, `curl`, and
// `chmod` with `sudo` when p.Sudo is true). When p.Interpreter is non-empty,
// delegates to [installWithInterpreter], executing the downloaded remote script
// inside a temporary working directory (with `sudo` when p.Sudo is true) and
// moving any `<workDir>/<p.BinName()>` it produces into [binDir].
//
// Arguments:
//   - ctx: context controlling cancellation of `curl` and interpreter processes.
//   - m: non-nil manager providing InstallPath, DryRun, Exec, and ExecInDir.
//   - p: package entry supplying URL, optional Target, Sudo, Interpreter
//     (split on whitespace, e.g. "bash -e"), and Args passed after the script.
//
// Returns any error from directory resolution, filesystem setup, `curl`,
// script execution, or chmod/relocation. In dry-run mode, mutating commands
// are logged via m and no local files or directories are created.
//
// Examples:
//
//	// Direct binary download:
//	err := (providers.CurlProvider{}).Install(ctx, mgr, packages.Package{
//		Name:       "tool",
//		Executable: "tool",
//		URL:        "https://example.com/tool",
//		Target:     "/usr/local/bin",
//		Sudo:       true,
//	})
//
//	// Installer script with interpreter and arguments:
//	err = (providers.CurlProvider{}).Install(ctx, mgr, packages.Package{
//		Name:        "goku",
//		Executable:  "goku",
//		URL:         "https://example.com/install.sh",
//		Interpreter: "bash -e",
//		Args:        []string{"--yes"},
//	})
func (CurlProvider) Install(ctx context.Context, m *packages.Manager, p packages.Package) error {
	if interp := strings.Fields(p.Interpreter); len(interp) > 0 {
		return installWithInterpreter(ctx, m, p, interp)
	}
	dir, err := binDir(m, p)
	if err != nil {
		return err
	}
	bin := filepath.Join(dir, p.BinName())
	if p.Sudo {
		if _, err := m.Exec(ctx, "sudo", "mkdir", "-p", dir); err != nil {
			return err
		}
		if _, err := m.Exec(ctx, "sudo", "curl", "-fsSL", "-o", bin, p.URL); err != nil {
			return err
		}
		_, err := m.Exec(ctx, "sudo", "chmod", "0755", bin)
		return err
	}
	if !m.DryRun {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	if _, err := m.Exec(ctx, "curl", "-fsSL", "-o", bin, p.URL); err != nil {
		return err
	}
	if m.DryRun {
		return nil
	}
	return os.Chmod(bin, 0o755)
}

// installWithInterpreter downloads p.URL to a temporary file and runs
// `<interp...> <script> <p.Args...>` inside an isolated temporary working
// directory, moving any `<workDir>/<p.BinName()>` produced into [binDir].
//
// Purpose: isolates installer scripts from the caller's working directory and
// honors `target`/`install_path` for scripts that emit a binary into cwd.
//
// Impact: downloads the script as the current user via `curl -fsSL`, executes
// `<interp...>` (prefixed with `sudo` when p.Sudo is true), removes both the
// temporary script and temporary working directory on return, and relocates a
// regular file at `<workDir>/<p.BinName()>` to `<destDir>/<p.BinName()>` with
// mode 0755 without sudo elevation.
//
// Arguments:
//   - ctx: context controlling cancellation of `curl` and the interpreter.
//   - m: non-nil manager providing InstallPath, DryRun, Exec, and ExecInDir.
//   - p: package entry with URL, optional Args, Sudo, Target, and BinName.
//   - interp: non-empty slice of interpreter executable and leading flags
//     (for example []string{"bash", "-e"}).
//
// Returns any error from destination resolution, temp file/dir creation,
// download, script execution, or binary relocation.
func installWithInterpreter(
	ctx context.Context,
	m *packages.Manager,
	p packages.Package,
	interp []string,
) error {
	destDir, err := binDir(m, p)
	if err != nil {
		return err
	}
	base := filepath.Base(strings.SplitN(p.URL, "?", 2)[0])
	if base == "" || base == "." || base == "/" {
		base = "install-script"
	}
	var script, workDir string
	if m.DryRun {
		script = filepath.Join(os.TempDir(), base)
	} else {
		workDir, err = os.MkdirTemp("", "envkit-curl-*")
		if err != nil {
			return err
		}
		defer os.RemoveAll(workDir)

		f, err := os.CreateTemp("", "envkit-*-"+base)
		if err != nil {
			return err
		}
		script = f.Name()
		if err := f.Close(); err != nil {
			_ = os.Remove(script)
			return err
		}
		defer os.Remove(script)
	}
	if _, err := m.Exec(ctx, "curl", "-fsSL", "-o", script, p.URL); err != nil {
		return err
	}
	var execErr error
	if p.Sudo {
		args := append(append([]string(nil), interp...), script)
		args = append(args, p.Args...)
		_, execErr = m.ExecInDir(ctx, workDir, "sudo", args...)
	} else {
		args := append(append([]string(nil), interp[1:]...), script)
		args = append(args, p.Args...)
		_, execErr = m.ExecInDir(ctx, workDir, interp[0], args...)
	}
	if execErr != nil {
		return execErr
	}
	if m.DryRun {
		return nil
	}
	produced := filepath.Join(workDir, p.BinName())
	if fi, err := os.Stat(produced); err == nil && !fi.IsDir() {
		if err := os.MkdirAll(destDir, 0o755); err != nil {
			return err
		}
		dst := filepath.Join(destDir, p.BinName())
		if err := moveFile(produced, dst, 0o755); err != nil {
			return err
		}
	}
	return nil
}

// moveFile moves src to dst with permissions perm via [os.Rename], falling back
// to a non-atomic copy, chmod, and remove when src and dst span filesystems.
func moveFile(src, dst string, perm os.FileMode) error {
	if err := os.Rename(src, dst); err == nil {
		return os.Chmod(dst, perm)
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	if err := os.Chmod(dst, perm); err != nil {
		return err
	}
	return os.Remove(src)
}

// Upgrade re-runs [CurlProvider.Install] to re-download the binary or re-run
// the installer script at p.URL.
//
// Arguments:
//   - ctx: context controlling cancellation of download and script execution.
//   - m: non-nil manager used for installation.
//   - p: package entry to refresh.
//
// Returns any error produced by [CurlProvider.Install].
//
// Examples:
//
//	err := (providers.CurlProvider{}).Upgrade(ctx, mgr, pkg)
func (c CurlProvider) Upgrade(ctx context.Context, m *packages.Manager, p packages.Package) error {
	return c.Install(ctx, m, p)
}

// Uninstall deletes `<binDir>/<p.BinName()>` from disk via [removeBinary].
//
// Impact: deletes the local binary without sudo elevation (ignoring p.Sudo);
// fails if the binary does not exist at the resolved [binDir] path or if the
// current user lacks write permission to that directory.
//
// Arguments:
//   - ctx: unused; file removal is local and immediate.
//   - m: non-nil manager providing InstallPath, DryRun, and Logf.
//   - p: package entry whose executable is removed.
//
// Returns nil on removal or dry run, or an error if [binDir] fails or
// [removeBinary] cannot delete the file.
//
// Examples:
//
//	err := (providers.CurlProvider{}).Uninstall(ctx, mgr, packages.Package{
//		Name:       "kubectl",
//		Executable: "kubectl",
//	})
func (CurlProvider) Uninstall(_ context.Context, m *packages.Manager, p packages.Package) error {
	dir, err := binDir(m, p)
	if err != nil {
		return err
	}
	return removeBinary(m, dir, p.BinName())
}

// Status reports whether `<binDir>/<p.BinName()>` exists on disk via [os.Stat].
//
// Arguments:
//   - ctx: unused; status is a local filesystem stat.
//   - m: non-nil manager providing InstallPath.
//   - p: package entry to inspect; p.Target overrides m.InstallPath.
//
// Returns (true, nil) if the path exists, (false, nil) if it does not exist,
// or (false, err) if [binDir] or [os.Stat] returns another filesystem error.
//
// Examples:
//
//	ok, err := (providers.CurlProvider{}).Status(ctx, mgr, packages.Package{
//		Name:       "kubectl",
//		Executable: "kubectl",
//	})
func (CurlProvider) Status(_ context.Context, m *packages.Manager, p packages.Package) (bool, error) {
	dir, err := binDir(m, p)
	if err != nil {
		return false, err
	}
	_, err = os.Stat(filepath.Join(dir, p.BinName()))
	if os.IsNotExist(err) {
		return false, nil
	}
	return err == nil, err
}
