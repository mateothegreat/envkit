// File install.go implements the `envkit dotfiles install` subcommand.
package dotfiles

import (
	"context"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"

	dfpkg "github.com/mateothegreat/envkit/envkit/dotfiles"
	"github.com/mateothegreat/envkit/envkit/util"
	"github.com/spf13/cobra"
)

func newInstallCmd(opts *Options) *cobra.Command {
	var force bool
	var backup bool
	var all bool
	var profile string
	var watch bool

	cmd := &cobra.Command{
		Use:   "install [name...]",
		Short: "Install dotfiles (links missing ones when no names are given)",
		Long: `Install dotfiles by linking their sources to their targets.

With names, only those dotfiles are installed. With --all, every dotfile is
installed. With no arguments, only dotfiles whose status is unlinked or missing
are installed; drifted or already-linked entries are left alone.

With --profile, the rules of that profile are installed instead of the
dotfile itself: each rule's source is copied (or linked, when link: true) to its
target and the rule's commands run. Dotfiles without the profile are skipped
unless they are named explicitly.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if opts.Config == nil {
				return fmt.Errorf("no dotfiles configuration found")
			}

			if err := opts.Config.Validate(); err != nil {
				return fmt.Errorf("invalid configuration: %w", err)
			}

			mgr := dfpkg.NewManager(opts.DryRun, false)
			mgr.GlobalVars = opts.Config.Vars
			out := newPrinter(cmd.OutOrStderr())

			// Check if watch mode is enabled globally or per-rule
			watchMode := watch || opts.Config.Watch

			if profile != "" {
				if watchMode {
					return installProfileWithWatch(
						cmd.Context(),
						cmd,
						out,
						mgr,
						opts.Config.Dotfiles,
						profile,
						args,
					)
				}
				return installProfile(cmd, out, mgr, opts.Config.Dotfiles, profile, args)
			}

			// Select dotfiles
			var selected []*dfpkg.Dotfile
			switch {
			case len(args) > 0:
				nameMap := make(map[string]bool)
				for _, name := range args {
					nameMap[name] = true
				}
				for _, d := range opts.Config.Dotfiles {
					if nameMap[d.Name] {
						selected = append(selected, d)
					}
				}
			case all:
				selected = opts.Config.Dotfiles
			default:
				for _, d := range opts.Config.Dotfiles {
					result := mgr.Check(cmd.Context(), d)
					if result.Status == dfpkg.StatusUnlinked || result.Status == dfpkg.StatusMissing {
						selected = append(selected, d)
					}
				}
			}

			if len(selected) == 0 {
				out.note("nothing to install: no dotfiles are unlinked or missing")
				if profiles := profileNames(opts.Config.Dotfiles); len(profiles) > 0 {
					out.note("profiles available: %s (install their rules with --profile <name>)",
						strings.Join(profiles, ", "))
				}
				return nil
			}

			if watchMode {
				return installWithWatch(cmd.Context(), cmd, out, mgr, selected)
			}

			return doInstall(cmd.Context(), out, mgr, selected)
		},
	}

	cmd.Flags().BoolVar(&force, "force", false, "re-install even if already linked")
	cmd.Flags().BoolVar(&backup, "backup", false, "backup existing targets to .bak")
	cmd.Flags().BoolVar(&all, "all", false, "install all dotfiles")
	cmd.Flags().
		StringVar(&profile, "profile", "", "install the rules of this profile (for example dev or prod)")
	cmd.Flags().
		BoolVar(&watch, "watch", false, "monitor target directories and retrigger install on changes")

	return cmd
}

// installProfile installs the rules of profile for the selected dotfiles. When
// names are given, each must define the profile; otherwise dotfiles without the
// profile are skipped.
func installProfile(
	cmd *cobra.Command,
	out printer,
	mgr *dfpkg.Manager,
	dotfiles []*dfpkg.Dotfile,
	profile string,
	names []string,
) error {
	nameMap := make(map[string]bool)
	for _, name := range names {
		nameMap[name] = true
	}

	var failures []string
	rulesInstalled := 0
	for _, d := range dotfiles {
		if len(names) > 0 && !nameMap[d.Name] {
			continue
		}
		if len(names) == 0 && d.Profiles[profile] == nil {
			continue
		}

		results, err := mgr.InstallRules(cmd.Context(), d, profile)
		if err != nil {
			out.fail("%s[%s]: %v", d.Name, profile, err)
			failures = append(failures, d.Name)
		}
		for _, r := range results {
			switch r.Status {
			case dfpkg.RuleInstalled:
				rulesInstalled++
				out.ok("%s[%s] %s -> %s installed", d.Name, profile, r.Source, r.Target)
			case dfpkg.RuleDryRun:
				rulesInstalled++
				out.dryRun("[dry-run] %s[%s] %s -> %s", d.Name, profile, r.Source, r.Target)
			case dfpkg.RuleSkipped:
				out.skip("%s[%s] %s skipped: %s", d.Name, profile, r.Target, r.Reason)
			}
		}
	}

	if len(failures) > 0 {
		return fmt.Errorf(
			"failed to install profile %q for %d dotfile(s): %v",
			profile,
			len(failures),
			failures,
		)
	}
	if rulesInstalled == 0 {
		out.note("nothing to install for profile %q", profile)
		return nil
	}
	out.summary("summary: installed %d rule(s) for profile %q", rulesInstalled, profile)
	return nil
}

// profileNames returns the sorted, de-duplicated profile names defined across
// dotfiles.
func profileNames(dotfiles []*dfpkg.Dotfile) []string {
	seen := make(map[string]bool)
	var names []string
	for _, d := range dotfiles {
		for name := range d.Profiles {
			if !seen[name] {
				seen[name] = true
				names = append(names, name)
			}
		}
	}
	sort.Strings(names)
	return names
}

// doInstall performs a single install pass for selected dotfiles.
func doInstall(
	ctx context.Context,
	out printer,
	mgr *dfpkg.Manager,
	selected []*dfpkg.Dotfile,
) error {
	var failures []string
	installed := 0
	for _, d := range selected {
		if err := mgr.Link(ctx, d); err != nil {
			out.fail("%s: %v", d.Name, err)
			failures = append(failures, d.Name)
			continue
		}
		out.ok("%s installed", d.Name)
		installed++
	}

	if len(failures) > 0 {
		return fmt.Errorf("failed to install %d dotfile(s): %v", len(failures), failures)
	}

	out.summary("summary: installed %d of %d selected dotfile(s)", installed, len(selected))
	return nil
}

// installWithWatch monitors target directories and retriggers install on changes.
func installWithWatch(
	ctx context.Context,
	cmd *cobra.Command,
	out printer,
	mgr *dfpkg.Manager,
	selected []*dfpkg.Dotfile,
) error {
	out.note("watch mode enabled; monitoring targets for changes (press Ctrl+C to exit)")

	// Create watcher with 500ms debounce
	watcher, err := util.NewFileWatcher(500 * time.Millisecond)
	if err != nil {
		return fmt.Errorf("create watcher: %w", err)
	}
	defer watcher.Close()

	// Add all target directories to watcher
	for _, d := range selected {
		target := util.ExpandTilde(d.Target)
		if err := watcher.Add(target); err != nil {
			out.note("warning: could not watch %s: %v", target, err)
		}
	}

	// Initial install
	if err := doInstall(ctx, out, mgr, selected); err != nil {
		return err
	}

	// Watch loop
	changes := watcher.Watch(ctx)
	for {
		select {
		case <-ctx.Done():
			out.note("watch mode exited")
			return nil
		case <-changes:
			out.note("change detected; re-installing...")
			if err := doInstall(ctx, out, mgr, selected); err != nil {
				out.fail("re-install failed: %v", err)
			}
			// Ignore filesystem events for 2s after install to avoid self-triggering
			watcher.IgnoreFor(2 * time.Second)
		}
	}
}

// installProfileWithWatch monitors rule targets and retriggers install on changes.
func installProfileWithWatch(
	ctx context.Context,
	cmd *cobra.Command,
	out printer,
	mgr *dfpkg.Manager,
	dotfiles []*dfpkg.Dotfile,
	profile string,
	names []string,
) error {
	out.note("watch mode enabled; monitoring targets for changes (press Ctrl+C to exit)")

	// Create watcher with 500ms debounce
	watcher, err := util.NewFileWatcher(500 * time.Millisecond)
	if err != nil {
		return fmt.Errorf("create watcher: %w", err)
	}
	defer watcher.Close()

	// Collect all rules and add their sources to watcher
	nameMap := make(map[string]bool)
	for _, name := range names {
		nameMap[name] = true
	}

	for _, d := range dotfiles {
		if len(names) > 0 && !nameMap[d.Name] {
			continue
		}
		if len(names) == 0 && d.Profiles[profile] == nil {
			continue
		}

		prof := d.Profiles[profile]
		if prof != nil {
			for _, rule := range prof.Rules {
				// Only watch if rule has watch enabled or config allows it
				if rule.Watch || d.Watch {
					// Construct full path: <dotfile source>/<rule source>
					dotfileBase := util.ExpandTilde(d.Source)
					ruleSource := util.ExpandTilde(rule.Source)
					fullPath := filepath.Join(dotfileBase, ruleSource)
					if err := watcher.Add(fullPath); err != nil {
						out.note("warning: could not watch %s: %v", fullPath, err)
					}
				}
			}
		}
	}

	// Initial install
	if err := installProfile(cmd, out, mgr, dotfiles, profile, names); err != nil {
		return err
	}

	// Watch loop
	changes := watcher.Watch(ctx)
	for {
		select {
		case <-ctx.Done():
			out.note("watch mode exited")
			return nil
		case <-changes:
			out.note("change detected; re-installing profile...")
			if err := installProfile(cmd, out, mgr, dotfiles, profile, names); err != nil {
				out.fail("re-install failed: %v", err)
			}
			// Ignore filesystem events for 2s after install to avoid self-triggering
			watcher.IgnoreFor(2 * time.Second)
		}
	}
}
