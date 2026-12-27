// File watch.go implements watch mode for `envkit dotfiles install`: it
// monitors sources and re-installs when they change.
package dotfiles

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	dfpkg "github.com/mateothegreat/envkit/envkit/dotfiles"
	"github.com/mateothegreat/envkit/envkit/util"
)

// watchDebounce is how long sources must stay unchanged before a re-install
// runs, so one save that produces several filesystem events installs once.
const watchDebounce = 500 * time.Millisecond

// watchedRule is a profile rule whose source is monitored in watch mode.
type watchedRule struct {
	dotfile *dfpkg.Dotfile
	rule    *dfpkg.Rule
	// source is the absolute path of the rule's source.
	source string
}

// profileWatchRules returns the rules of profile to monitor, using the same
// dotfile selection as installProfile.
//
// With all set (the --watch flag or the top-level `watch: true`), every rule
// of the profile is watched. Otherwise a rule is watched when its dotfile or
// the rule itself sets `watch: true`.
func profileWatchRules(dotfiles []*dfpkg.Dotfile, profile string, names []string, all bool) []watchedRule {
	nameMap := make(map[string]bool)
	for _, name := range names {
		nameMap[name] = true
	}

	var watched []watchedRule
	for _, d := range dotfiles {
		if len(names) > 0 && !nameMap[d.Name] {
			continue
		}
		prof := d.Profiles[profile]
		if prof == nil {
			continue
		}
		for _, rule := range prof.Rules {
			if !all && !d.Watch && !rule.Watch {
				continue
			}
			watched = append(watched, watchedRule{
				dotfile: d,
				rule:    rule,
				source:  dfpkg.RuleSourcePath(d, rule),
			})
		}
	}
	return watched
}

// watchProfile monitors the sources of watched and re-applies a rule whenever
// its source changes. It blocks until ctx is cancelled.
func watchProfile(
	ctx context.Context,
	out printer,
	mgr *dfpkg.Manager,
	profile string,
	watched []watchedRule,
	debounce time.Duration,
) error {
	out = out.withTimestamps()

	watcher, err := util.NewFileWatcher(debounce)
	if err != nil {
		return fmt.Errorf("create watcher: %w", err)
	}
	defer watcher.Close()

	var active []watchedRule
	for _, w := range watched {
		if err := watcher.Add(w.source); err != nil {
			out.warn("cannot watch %s[%s] %s: %v", w.dotfile.Name, profile, w.source, err)
			continue
		}
		out.note("watching %s", w.source)
		active = append(active, w)
	}
	if len(active) == 0 {
		return fmt.Errorf("watch mode: no source of profile %q could be watched", profile)
	}
	out.note("watch mode enabled; a changed source is re-installed (press Ctrl+C to exit)")

	changes := watcher.Watch(ctx)
	for {
		select {
		case <-ctx.Done():
			out.note("watch mode exited")
			return nil
		case changed, ok := <-changes:
			if !ok {
				out.note("watch mode exited")
				return nil
			}
			syncChanged(ctx, out, mgr, profile, active, changed)
		}
	}
}

// syncChanged re-applies every watched rule whose source is one of the changed
// paths or contains one. It returns the number of rules it re-applied.
func syncChanged(
	ctx context.Context,
	out printer,
	mgr *dfpkg.Manager,
	profile string,
	watched []watchedRule,
	changed []string,
) int {
	synced := 0
	for _, w := range watched {
		path, ok := changedUnder(w.source, changed)
		if !ok {
			continue
		}
		out.note("change detected: %s", path)

		res, err := mgr.SyncRule(ctx, w.dotfile, w.rule)
		switch {
		case err != nil:
			out.fail("%s[%s] %s: %v", w.dotfile.Name, profile, res.Source, err)
		case res.Status == dfpkg.RuleInstalled:
			synced++
			out.ok("%s[%s] %s -> %s re-installed", w.dotfile.Name, profile, res.Source, res.Target)
		case res.Status == dfpkg.RuleDryRun:
			out.dryRun("[dry-run] %s[%s] %s -> %s", w.dotfile.Name, profile, res.Source, res.Target)
		default:
			out.skip("%s[%s] %s skipped: %s", w.dotfile.Name, profile, res.Target, res.Reason)
		}
	}
	return synced
}

// changedUnder returns the first changed path that is source itself or lies
// beneath it.
func changedUnder(source string, changed []string) (string, bool) {
	prefix := source + string(filepath.Separator)
	for _, path := range changed {
		if path == source || strings.HasPrefix(path, prefix) {
			return path, true
		}
	}
	return "", false
}

// installWithWatch installs the selected dotfiles, then monitors their sources
// and installs again whenever one changes. It blocks until ctx is cancelled.
func installWithWatch(
	ctx context.Context,
	out printer,
	mgr *dfpkg.Manager,
	selected []*dfpkg.Dotfile,
) error {
	if err := doInstall(ctx, out, mgr, selected); err != nil {
		return err
	}
	out = out.withTimestamps()

	watcher, err := util.NewFileWatcher(watchDebounce)
	if err != nil {
		return fmt.Errorf("create watcher: %w", err)
	}
	defer watcher.Close()

	watching := 0
	for _, d := range selected {
		source := dfpkg.ExpandPath(d.SourceOrTarget())
		if err := watcher.Add(source); err != nil {
			out.warn("cannot watch %s %s: %v", d.Name, source, err)
			continue
		}
		out.note("watching %s", source)
		watching++
	}
	if watching == 0 {
		return fmt.Errorf("watch mode: no source could be watched")
	}
	out.note("watch mode enabled; a changed source is re-installed (press Ctrl+C to exit)")

	changes := watcher.Watch(ctx)
	for {
		select {
		case <-ctx.Done():
			out.note("watch mode exited")
			return nil
		case changed, ok := <-changes:
			if !ok {
				out.note("watch mode exited")
				return nil
			}
			out.note("change detected: %s", changed[0])
			if err := doInstall(ctx, out, mgr, selected); err != nil {
				out.fail("re-install failed: %v", err)
			}
		}
	}
}
