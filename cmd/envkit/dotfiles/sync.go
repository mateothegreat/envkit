// File sync.go implements `envkit dotfiles sync`: it watches installed targets
// and copies each change back to the dotfiles repository.
package dotfiles

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sort"

	"github.com/spf13/cobra"

	dfpkg "github.com/mateothegreat/envkit/envkit/dotfiles"
	"github.com/mateothegreat/envkit/envkit/util"
)

// syncEntry is one installed rule whose target is watched.
type syncEntry struct {
	dotfile *dfpkg.Dotfile
	rule    *dfpkg.Rule
	target  string
}

func newSyncCmd(opts *Options) *cobra.Command {
	var commit bool
	var push bool

	cmd := &cobra.Command{
		Use:   "sync [name...]",
		Short: "Copy changes to installed files back into the dotfiles repository",
		Long: `Watch the installed targets of every rule and copy each change back to its
source in the dotfiles repository (for example ~/.dotfiles).

A copy rule's target is copied over its source. A symlink target needs no copy:
its edits already change the source. Template targets are not copied back.

With --commit, every batch of copied changes is committed. The commit title is
"envkit commit" and its body lists each changed file as "M path" (modified),
"A path" (added), or "D path" (deleted). With --push, the commit is pushed to
origin as well.

With names, only those dotfiles are watched. The command runs until Ctrl+C.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if opts.Config == nil {
				return fmt.Errorf("no dotfiles configuration found")
			}
			if err := opts.Config.Validate(); err != nil {
				return fmt.Errorf("invalid configuration: %w", err)
			}
			if push && !commit {
				return fmt.Errorf("--push requires --commit")
			}

			selected, err := selectDotfiles(opts.Config.Dotfiles, args, "")
			if err != nil {
				return err
			}
			out := newPrinter(cmd.OutOrStderr()).withTimestamps()

			entries := installedEntries(selected)
			if len(entries) == 0 {
				return fmt.Errorf("nothing to sync: no rule target is installed")
			}
			if commit {
				for _, d := range selected {
					if !dfpkg.IsDirectory(filepath.Join(dfpkg.ExpandPath(d.SourceOrTarget()), ".git")) {
						return fmt.Errorf("--commit: %s is not a git repository", d.Name)
					}
				}
			}

			return watchSync(cmd.Context(), out, entries, syncMode{
				commit: commit,
				push:   push,
				dryRun: opts.DryRun,
			})
		},
	}

	cmd.Flags().BoolVar(&commit, "commit", false, "commit copied changes to the dotfiles repository")
	cmd.Flags().BoolVar(&push, "push", false, "push each commit to origin (requires --commit)")
	return cmd
}

// syncMode holds the flags that decide what happens after a copy.
type syncMode struct {
	commit bool
	push   bool
	dryRun bool
}

// installedEntries lists every rule of every profile of selected dotfiles
// whose target exists, keyed by the path the watcher must watch. A symlink
// target is watched at the file it points to, because writes through the link
// change that file, not the link's directory.
func installedEntries(selected []*dfpkg.Dotfile) map[string]syncEntry {
	entries := make(map[string]syncEntry)
	for _, d := range selected {
		profiles := make([]string, 0, len(d.Profiles))
		for name := range d.Profiles {
			profiles = append(profiles, name)
		}
		sort.Strings(profiles)

		for _, name := range profiles {
			prof := d.Profiles[name]
			if prof == nil {
				continue
			}
			for _, rule := range prof.Rules {
				target := dfpkg.RuleTargetPath(d, rule)
				if !dfpkg.PathExists(target) {
					continue
				}
				key := target
				if dfpkg.IsSymlink(target) {
					if resolved, err := filepath.EvalSymlinks(target); err == nil {
						key = resolved
					}
				}
				entries[key] = syncEntry{dotfile: d, rule: rule, target: target}
			}
		}
	}
	return entries
}

// watchSync watches the keys of entries and handles each batch of changes
// until ctx is cancelled.
func watchSync(
	ctx context.Context,
	out printer,
	entries map[string]syncEntry,
	mode syncMode,
) error {
	watcher, err := util.NewFileWatcher(watchDebounce)
	if err != nil {
		return fmt.Errorf("create watcher: %w", err)
	}
	defer watcher.Close()

	paths := make([]string, 0, len(entries))
	for path := range entries {
		paths = append(paths, path)
	}
	sort.Strings(paths)

	watching := 0
	for _, path := range paths {
		if err := watcher.Add(path); err != nil {
			out.warn("cannot watch %s: %v", path, err)
			continue
		}
		out.note("watching %s", entries[path].target)
		watching++
	}
	if watching == 0 {
		return fmt.Errorf("sync: no installed target could be watched")
	}
	out.note("sync enabled; changes are copied to the dotfiles repository (press Ctrl+C to exit)")

	changes := watcher.Watch(ctx)
	for {
		select {
		case <-ctx.Done():
			out.note("sync exited")
			return nil
		case batch, ok := <-changes:
			if !ok {
				out.note("sync exited")
				return nil
			}
			handleSyncBatch(out, entries, batch, mode)
		}
	}
}

// handleSyncBatch copies every changed target in batch back to its source and,
// with mode.commit, commits each dotfile that had a change.
func handleSyncBatch(out printer, entries map[string]syncEntry, batch []string, mode syncMode) {
	touched := make(map[*dfpkg.Dotfile]bool)
	var order []*dfpkg.Dotfile

	for _, path := range batch {
		e, ok := entries[path]
		if !ok {
			continue
		}
		out.note("change detected: %s", e.target)

		changed, err := dfpkg.CopyBack(e.dotfile, e.rule, mode.dryRun)
		src := dfpkg.RuleSourcePath(e.dotfile, e.rule)
		switch {
		case errors.Is(err, dfpkg.ErrTemplateRule), errors.Is(err, dfpkg.ErrDirectoryRule):
			out.skip("%s[%s] %s: %v", e.dotfile.Name, profileOf(e), e.target, err)
			continue
		case err != nil:
			out.fail("%s: %v", e.target, err)
			continue
		case !changed:
			if dfpkg.IsSymlink(e.target) {
				// The link already changed the source file.
				out.note("%s: symlink, source %s already updated", e.target, src)
			} else {
				out.note("%s: same as %s, nothing to copy", e.target, src)
			}
		case mode.dryRun:
			out.dryRun("[dry-run] copy %s -> %s", e.target, src)
		default:
			out.ok("%s -> %s copied", e.target, src)
		}
		if !touched[e.dotfile] {
			touched[e.dotfile] = true
			order = append(order, e.dotfile)
		}
	}

	if !mode.commit {
		return
	}
	for _, d := range order {
		status, err := dfpkg.CommitDotfile(d, dfpkg.CommitOptions{DryRun: mode.dryRun, Push: mode.push})
		switch {
		case err != nil:
			out.fail("%s: %v", d.Name, err)
		case status == dfpkg.CommitNothing:
			out.note("%s: %s", d.Name, status)
		default:
			out.ok("%s: %s", d.Name, status)
		}
	}
}

// profileOf returns the name of the profile that e's rule belongs to, for
// messages.
func profileOf(e syncEntry) string {
	for name, prof := range e.dotfile.Profiles {
		if prof == nil {
			continue
		}
		for _, r := range prof.Rules {
			if r == e.rule {
				return name
			}
		}
	}
	return ""
}
