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

// GitProvider installs tools, shell plugins, or source repositories by cloning
// p.URL via `git clone`.
//
// Purpose: supports both build-from-source repositories (ephemeral clone plus
// post-install [packages.Package.Commands]) and persistent repository checkouts
// (such as zsh plugins) controlled by [packages.Package.Save].
//
// Value: runs post-install commands inside the cloned checkout before cleaning
// up temporary directories, and guards saved-repo deletion with a `.git` check
// so misconfigured target directories (such as "/usr/local/bin") are never
// wiped.
//
// Impact: implements [envkit.Provider], [envkit.URLChecker],
// [envkit.CommandRunnerProvider], and [envkit.VersionProvider]; does not
// implement [envkit.SerialProvider], so distinct repositories install
// concurrently across [envkit.Manager.Workers].
//
// Lifecycle controlled by [packages.Package.Save]:
//   - Save == false (default): clones into a temporary directory, runs
//     p.Commands inside that directory, and removes the temporary checkout.
//   - Save == true: clones into [gitTargetDir] (p.Target or
//     `<InstallPath>/<label>`), runs p.Commands inside that directory, and
//     keeps the repository on disk.
//
// The zero value is ready to use and safe for concurrent calls.
//
// Examples:
//
//	gp := providers.GitProvider{}
//	err := gp.Install(ctx, mgr, packages.Package{
//		Name:     "fzf-tab",
//		Provider: "git",
//		URL:      "https://github.com/Aloxaf/fzf-tab.git",
//		Target:   "~/.zsh/fzf-tab",
//		Save:     true,
//	})
type GitProvider struct{}

// HandlesCommands always returns true so [envkit.Manager.Install] leaves
// p.Commands execution to [GitProvider.Install], which runs them inside the
// cloned repository directory before temporary checkouts are deleted.
func (GitProvider) HandlesCommands(packages.Package) bool { return true }

// CheckURL validates that p.URL is non-empty and begins with a supported git
// transport prefix ("https://", "http://", "ssh://", "git://", or "git@").
//
// Arguments:
//   - p: package entry being validated; only p.URL is inspected.
//
// Returns nil when p.URL matches a recognized prefix, or a descriptive error.
//
// Examples:
//
//	err := (providers.GitProvider{}).CheckURL(packages.Package{
//		URL: "git@github.com:Aloxaf/fzf-tab.git",
//	})
func (GitProvider) CheckURL(p packages.Package) error {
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

// Install clones p.URL via `git clone` and executes p.Commands inside the
// cloned checkout directory via [envkit.Manager.RunCommandsInDir].
//
// Impact: when p.Save is true and `<dest>/.git` already exists (outside dry
// run), updates the checkout via [GitProvider.Upgrade] and re-runs p.Commands
// rather than cloning over it; otherwise creates parent directories and clones
// into [gitTargetDir]. When p.Save is false, clones into a temporary directory
// and deletes it when Install returns. Pinned versions (other than "" or
// "latest") pass `--branch <version>` to `git clone`. `git clone` always runs
// without sudo; p.Sudo applies only to p.Commands.
//
// Arguments:
//   - ctx: context controlling cancellation of `git` and post-install commands.
//   - m: non-nil manager providing InstallPath, DryRun, Exec, and
//     RunCommandsInDir.
//   - p: package entry with git URL, optional Version, Save, Target, Commands,
//     and Sudo.
//
// Returns any error from [GitProvider.CheckURL], target/temp directory setup,
// `git clone` (or upgrade), or p.Commands execution.
//
// Examples:
//
//	// Ephemeral build-and-install checkout:
//	err := (providers.GitProvider{}).Install(ctx, mgr, packages.Package{
//		Name:       "goto",
//		Executable: "goto",
//		URL:        "https://github.com/iridakos/goto.git",
//		Commands:   []string{"./install"},
//		Sudo:       true,
//	})
func (g GitProvider) Install(ctx context.Context, m *packages.Manager, p packages.Package) error {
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
// Impact: when p.Save is false, delegates to [GitProvider.Install], cloning a
// fresh temporary checkout and re-running p.Commands. When p.Save is true,
// updates the existing repository at [gitTargetDir] in place—running
// `git -C <dest> pull --ff-only` for "latest" or `fetch --tags` followed by
// `checkout <version>` for pinned versions—without re-running p.Commands.
//
// Arguments:
//   - ctx: context controlling cancellation of `git` subprocesses.
//   - m: non-nil manager providing InstallPath and Exec.
//   - p: package entry to upgrade.
//
// Returns any error from destination resolution or the executed `git`
// commands (or from [GitProvider.Install] when p.Save is false).
//
// Examples:
//
//	err := (providers.GitProvider{}).Upgrade(ctx, mgr, packages.Package{
//		Name:   "fzf-tab",
//		Target: "~/.zsh/fzf-tab",
//		Save:   true,
//	})
func (g GitProvider) Upgrade(ctx context.Context, m *packages.Manager, p packages.Package) error {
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

// Uninstall removes a saved git repository or, for unsaved packages with an
// explicit p.Target, deletes `<target>/<p.BinName()>` via [removeBinary].
//
// Impact: when p.Save is true and m.DryRun is false, recursively deletes
// [gitTargetDir] via [os.RemoveAll] only after verifying both `<dest>` and
// `<dest>/.git` exist so non-repository directories cannot be wiped
// accidentally. When p.Save is false and p.Target is empty, refuses with an
// error directing manual uninstallation.
//
// Arguments:
//   - ctx: unused; removal is a local filesystem operation.
//   - m: non-nil manager providing InstallPath, DryRun, and Logf.
//   - p: package entry to remove.
//
// Returns nil on successful removal or dry run, or an error if the checkout is
// unsaved without p.Target, missing, lacks `.git`, or cannot be deleted.
//
// Examples:
//
//	err := (providers.GitProvider{}).Uninstall(ctx, mgr, packages.Package{
//		Name:   "fzf-tab",
//		Target: "~/.zsh/fzf-tab",
//		Save:   true,
//	})
func (GitProvider) Uninstall(_ context.Context, m *packages.Manager, p packages.Package) error {
	if !p.Save {
		if p.Target != "" {
			dir, err := expandHome(p.Target)
			if err != nil {
				return err
			}
			return removeBinary(m, dir, p.BinName())
		}
		return fmt.Errorf(
			"git package %q was not saved on disk (save is false); uninstall manually",
			p.Label(),
		)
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

// Status reports whether p is installed on disk.
//
// Arguments:
//   - ctx: unused; status performs a local [os.Stat] call.
//   - m: non-nil manager providing InstallPath.
//   - p: package entry to inspect. When p.Save is true, checks
//     `<gitTargetDir>/.git`. When p.Save is false, checks
//     `<p.Target>/<p.BinName()>` if p.Target is set, and otherwise returns
//     (false, nil) (PATH lookup is already handled by [envkit.Manager]).
//
// Returns (true, nil) if the expected path exists, (false, nil) when missing
// (or unsaved with empty p.Target), or (false, err) on other filesystem errors.
//
// Examples:
//
//	ok, err := (providers.GitProvider{}).Status(ctx, mgr, packages.Package{
//		Name:   "fzf-tab",
//		Target: "~/.zsh/fzf-tab",
//		Save:   true,
//	})
func (GitProvider) Status(_ context.Context, m *packages.Manager, p packages.Package) (bool, error) {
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

// gitTargetDir resolves the destination directory for a saved git clone:
// p.Target (with leading "~" expanded) when set, or `<binDir>/<p.Label()>`.
func gitTargetDir(m *packages.Manager, p packages.Package) (string, error) {
	if p.Target != "" {
		return expandHome(p.Target)
	}
	base, err := binDir(m, p)
	if err != nil {
		return "", err
	}
	return filepath.Join(base, p.Label()), nil
}

// expandHome replaces a leading "~" or "~/" in dir with [os.UserHomeDir],
// leaving all other paths (including "~otheruser/...") unchanged.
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
