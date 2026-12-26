package providers

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/mateothegreat/envkit/envkit"
)

// CurlProvider installs standalone prebuilt binaries by downloading p.URL with
// `curl` into the directory configured by [envkit.Manager.InstallPath] (or
// "~/.local/bin" by default) and marking the downloaded file executable.
//
// Because each download writes to an independent file, CurlProvider can run
// concurrently across [envkit.Manager.Workers]. Version pinning is not
// interpreted by CurlProvider; any version must be encoded in p.URL.
type CurlProvider struct{}

// binDir resolves the destination directory for standalone binaries installed
// by [CurlProvider] and [GitHubProvider]: it prefers p.Target, falls back to
// m.InstallPath, and finally defaults to "~/.local/bin". A leading "~" is
// expanded to the user's home directory.
//
// Parameters:
//   - m: manager supplying the default InstallPath.
//   - p: package supplying an optional per-package Target override.
//
// Returns the expanded directory path, or an error if the home directory
// cannot be determined.
func binDir(m *envkit.Manager, p envkit.Package) (string, error) {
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
// Parameters:
//   - p: package entry being validated.
func (CurlProvider) CheckURL(p envkit.Package) error {
	if p.URL == "" {
		return errors.New("requires url to the binary")
	}
	if !strings.HasPrefix(p.URL, "http://") && !strings.HasPrefix(p.URL, "https://") {
		return errors.New("url must start with http:// or https://")
	}
	return nil
}

// Install downloads p.URL with `curl -fsSL`.
//
// When p.Interpreter is empty, the downloaded file is written directly to
// `<binDir>/<p.BinName()>` and marked executable (0755).
//
// When p.Interpreter is set, the URL is downloaded to a temporary file and
// executed as `<interpreter> <downloaded-script>` (splitting p.Interpreter on
// whitespace so forms like "bash -e" or "/usr/bin/env bash" work), and the
// temporary script is removed afterward.
//
// Parameters:
//   - ctx: context controlling command cancellation.
//   - m: manager providing InstallPath, DryRun, and Exec.
//   - p: package entry with URL, executable name, and optional Interpreter.
func (CurlProvider) Install(ctx context.Context, m *envkit.Manager, p envkit.Package) error {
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

// installWithInterpreter downloads p.URL to a temporary file and executes it
// via `<interp...> <script> <p.Args...>` inside an isolated temporary working directory.
// If the script writes `<p.BinName()>` into its working directory, that binary
// is moved into `<binDir>/<p.BinName()>` with mode 0755 so `--target` and
// `install_path` are honored without leaving stray files in the caller's cwd.
func installWithInterpreter(ctx context.Context, m *envkit.Manager, p envkit.Package, interp []string) error {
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

// moveFile moves src to dst with permissions perm, falling back to a copy +
// chmod + remove when src and dst live on different filesystems.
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

// Upgrade re-downloads the binary from p.URL by delegating to
// [CurlProvider.Install].
//
// Parameters:
//   - ctx: context controlling command cancellation.
//   - m: manager used for download execution.
//   - p: package entry to refresh.
func (c CurlProvider) Upgrade(ctx context.Context, m *envkit.Manager, p envkit.Package) error {
	return c.Install(ctx, m, p)
}

// Uninstall deletes `<binDir>/<p.BinName()>` from disk via [removeBinary].
// Returns an error if the file is not present at the expected target path.
//
// Parameters:
//   - ctx: unused; file removal is local and immediate.
//   - m: manager providing InstallPath, DryRun, and Logf.
//   - p: package entry to remove.
func (CurlProvider) Uninstall(_ context.Context, m *envkit.Manager, p envkit.Package) error {
	dir, err := binDir(m, p)
	if err != nil {
		return err
	}
	return removeBinary(m, dir, p.BinName())
}

// Status reports whether `<curlBinDir>/<p.BinName()>` exists on disk.
//
// Parameters:
//   - ctx: unused; status is a local os.Stat call.
//   - m: manager providing InstallPath.
//   - p: package entry to inspect.
func (CurlProvider) Status(_ context.Context, m *envkit.Manager, p envkit.Package) (bool, error) {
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
