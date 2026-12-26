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

// GitProvider installs tools, plugins, or repositories by cloning p.URL with
// `git clone`.
//
// Checkout persistence is controlled by [envkit.Package.Save]:
//   - When Save is false (the default), GitProvider clones into an isolated
//     temporary directory, executes any post-install [envkit.Package.Commands]
//     inside that checkout, and removes the temporary directory afterward.
//   - When Save is true, GitProvider clones into p.Target (or
//     `<InstallPath>/<label>` when p.Target is empty), executes any
//     post-install Commands inside that directory, and keeps the repository on
//     disk.
//
// Because each repository clones into its own directory, GitProvider runs
// concurrently across [envkit.Manager.Workers]. Uninstall verifies that
// `<target>/.git` exists before deleting a saved repo so a misconfigured target
// path (such as "/usr/local/bin") can never be wiped accidentally.
type GitProvider struct{}

// HandlesCommands reports that [GitProvider.Install] runs p.Commands itself
// inside the cloned repository directory (before cleaning up temporary
// checkouts when p.Save is false).
func (GitProvider) HandlesCommands(envkit.Package) bool { return true }

// CheckURL validates that p.URL is a non-empty git repository URL starting
// with a recognized git transport prefix ("https://", "http://", "ssh://",
// "git://", or "git@").
//
// Parameters:
//   - p: package entry being validated.
func (GitProvider) CheckURL(p envkit.Package) error {
	if p.URL == "" {
		return errors.New("git provider requires url")
	}
	for _, prefix := range []string{"https://", "http://", "ssh://", "git://", "git@"} {
		if strings.HasPrefix(p.URL, prefix) {
			return nil
		}
	}
	return fmt.Errorf("invalid git url %q (want https://, http://, ssh://, git://, or git@)", p.URL)
}

// Install clones p.URL via `git clone` and executes any p.Commands inside the
// cloned directory.
//
// When p.Save is false, the repository is cloned into a temporary directory
// that is deleted once p.Commands finish. When p.Save is true, it clones into
// [gitTargetDir] (or runs [GitProvider.Upgrade] when `<dest>/.git` already
// exists) and keeps the checkout on disk. When p pins a version other than
// "latest", `--branch <version>` is passed to check out that tag or branch.
//
// Parameters:
//   - ctx: context controlling command cancellation.
//   - m: manager providing InstallPath, DryRun, Exec, and RunCommandsInDir.
//   - p: package entry with git URL, optional Version, Save, Target, and Commands.
func (g GitProvider) Install(ctx context.Context, m *envkit.Manager, p envkit.Package) error {
	if err := g.CheckURL(p); err != nil {
		return err
	}
	var dest string
	if p.Save {
		var err error
		dest, err = gitTargetDir(m, p)
		if err != nil {
			return err
		}
		if !m.DryRun {
			if _, err := os.Stat(filepath.Join(dest, ".git")); err == nil {
				if err := g.Upgrade(ctx, m, p); err != nil {
					return err
				}
				return m.RunCommandsInDir(ctx, dest, p.Commands, p.Sudo)
			}
			if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
				return err
			}
		}
	} else if m.DryRun {
		dest = filepath.Join(os.TempDir(), "envkit-git-"+p.Label())
	} else {
		tmpDir, err := os.MkdirTemp("", "envkit-git-*")
		if err != nil {
			return err
		}
		defer os.RemoveAll(tmpDir)
		dest = filepath.Join(tmpDir, p.Label())
	}

	args := []string{"clone"}
	if v := p.VersionOrLatest(); v != "latest" {
		args = append(args, "--branch", v)
	}
	args = append(args, p.URL, dest)
	if _, err := m.Exec(ctx, "git", args...); err != nil {
		return err
	}
	return m.RunCommandsInDir(ctx, dest, p.Commands, p.Sudo)
}

// Upgrade updates a git package.
//
// When p.Save is false, Upgrade re-runs [GitProvider.Install] in a fresh
// temporary checkout. When p.Save is true, it updates the saved clone at
// [gitTargetDir]: `git -C <dest> pull --ff-only` for "latest", or `fetch --tags`
// followed by `checkout <version>` for pinned versions.
//
// Parameters:
//   - ctx: context controlling command cancellation.
//   - m: manager providing InstallPath and Exec.
//   - p: package entry to upgrade.
func (g GitProvider) Upgrade(ctx context.Context, m *envkit.Manager, p envkit.Package) error {
	if !p.Save {
		return g.Install(ctx, m, p)
	}
	dest, err := gitTargetDir(m, p)
	if err != nil {
		return err
	}
	if v := p.VersionOrLatest(); v != "latest" {
		if _, err := m.Exec(ctx, "git", "-C", dest, "fetch", "--tags"); err != nil {
			return err
		}
		_, err = m.Exec(ctx, "git", "-C", dest, "checkout", v)
		return err
	}
	_, err = m.Exec(ctx, "git", "-C", dest, "pull", "--ff-only")
	return err
}

// Uninstall removes a git package.
//
// When p.Save is true, it deletes the cloned repository at [gitTargetDir],
// refusing unless `<dest>/.git` exists so non-repository directories cannot be
// wiped accidentally. When p.Save is false and p.Target is set, it removes
// `<target>/<p.BinName()>` via [removeBinary]; otherwise it returns an error
// indicating no saved repository exists to remove.
//
// Parameters:
//   - ctx: unused; removal is local.
//   - m: manager providing InstallPath, DryRun, and Logf.
//   - p: package entry to remove.
func (GitProvider) Uninstall(_ context.Context, m *envkit.Manager, p envkit.Package) error {
	if !p.Save {
		if p.Target != "" {
			dir, err := expandHome(p.Target)
			if err != nil {
				return err
			}
			return removeBinary(m, dir, p.BinName())
		}
		return fmt.Errorf("git package %q was not saved on disk (save is false); uninstall manually", p.Label())
	}
	dest, err := gitTargetDir(m, p)
	if err != nil {
		return err
	}
	if !m.DryRun {
		if _, err := os.Stat(dest); os.IsNotExist(err) {
			return fmt.Errorf("not installed at %s", dest)
		}
		if _, err := os.Stat(filepath.Join(dest, ".git")); err != nil {
			return fmt.Errorf("refusing to remove %s: not a git repository (missing .git)", dest)
		}
	}
	m.Logf("    rm -rf %s", dest)
	if m.DryRun {
		return nil
	}
	return os.RemoveAll(dest)
}

// Status reports whether p is installed.
//
// When p.Save is true, Status checks whether `<gitTargetDir>/.git` exists on
// disk. When p.Save is false, Status checks `<target>/<p.BinName()>` if
// p.Target is set, and otherwise returns (false, nil) (PATH lookup is already
// handled by [envkit.Manager]).
//
// Parameters:
//   - ctx: unused; status is a local os.Stat call.
//   - m: manager providing InstallPath.
//   - p: package entry to inspect.
func (GitProvider) Status(_ context.Context, m *envkit.Manager, p envkit.Package) (bool, error) {
	if !p.Save {
		if p.Target == "" {
			return false, nil
		}
		dir, err := expandHome(p.Target)
		if err != nil {
			return false, err
		}
		_, err = os.Stat(filepath.Join(dir, p.BinName()))
		if os.IsNotExist(err) {
			return false, nil
		}
		return err == nil, err
	}
	dest, err := gitTargetDir(m, p)
	if err != nil {
		return false, err
	}
	_, err = os.Stat(filepath.Join(dest, ".git"))
	if os.IsNotExist(err) {
		return false, nil
	}
	return err == nil, err
}

// gitTargetDir resolves the destination directory for a saved git clone: it
// uses p.Target (expanding a leading "~") when set, or falls back to
// `<InstallPath>/<p.Label()>` (defaulting InstallPath to "~/.local/bin").
//
// Parameters:
//   - m: manager supplying the default InstallPath.
//   - p: package supplying optional Target and Label.
func gitTargetDir(m *envkit.Manager, p envkit.Package) (string, error) {
	if p.Target != "" {
		return expandHome(p.Target)
	}
	base, err := binDir(m, p)
	if err != nil {
		return "", err
	}
	return filepath.Join(base, p.Label()), nil
}

// expandHome replaces a leading "~" or "~/" in dir with the current user's
// home directory.
//
// Parameters:
//   - dir: path string that may begin with "~".
func expandHome(dir string) (string, error) {
	if strings.HasPrefix(dir, "~/") || dir == "~" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(home, strings.TrimPrefix(dir, "~")), nil
	}
	return dir, nil
}
