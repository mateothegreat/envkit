// File uninstall.go implements the `envkit dotfiles uninstall` subcommand.
package dotfiles

import (
	"fmt"

	dfpkg "github.com/mateothegreat/envkit/envkit/dotfiles"
	"github.com/spf13/cobra"
)

func newUninstallCmd(opts *Options) *cobra.Command {
	var restoreBackup bool
	var profile string

	cmd := &cobra.Command{
		Use:   "uninstall [name...]",
		Short: "Uninstall dotfiles, or the rules of one profile",
		Long: `Uninstall dotfiles by removing their links or copies from their targets.

With --profile, the rules of that profile are uninstalled instead of the
dotfile itself: each rule's target is removed and a "<target>.bak" is restored
when the rule sets backup. Link rules are removed only when the target is a
symlink to the rule's source; any other file at the target is left alone.
Dotfiles without the profile are skipped unless they are named explicitly.
Post-install commands are not reversed.`,
		Example: `  envkit dotfiles uninstall my-dotfiles
  envkit dotfiles uninstall --profile dev
  envkit dotfiles uninstall my-dotfiles --profile dev`,
		RunE: func(cmd *cobra.Command, args []string) error {
			out := newPrinter(cmd.OutOrStderr())
			if opts.Config == nil {
				return fmt.Errorf("no dotfiles configuration found")
			}

			if err := opts.Config.Validate(); err != nil {
				return fmt.Errorf("invalid configuration: %w", err)
			}

			if profile != "" {
				return uninstallProfile(cmd, dfpkg.NewManager(opts.DryRun, false), opts.Config.Dotfiles, profile, args)
			}

			// Select dotfiles
			if len(args) == 0 {
				return fmt.Errorf("specify at least one dotfile name to uninstall")
			}

			nameMap := make(map[string]bool)
			for _, name := range args {
				nameMap[name] = true
			}

			var selected []*dfpkg.Dotfile
			for _, d := range opts.Config.Dotfiles {
				if nameMap[d.Name] {
					selected = append(selected, d)
				}
			}

			// Uninstall each dotfile
			mgr := dfpkg.NewManager(opts.DryRun, false)
			var failures []string
			for _, d := range selected {
				if err := mgr.Uninstall(cmd.Context(), d); err != nil {
					out.fail("%s: %v", d.Name, err)
					failures = append(failures, d.Name)
				} else {
					out.ok("%s uninstalled", d.Name)
				}
			}

			if len(failures) > 0 {
				return fmt.Errorf("failed to uninstall %d dotfile(s): %v", len(failures), failures)
			}

			out.summary("summary: uninstalled %d dotfile(s)", len(selected))
			return nil
		},
	}

	cmd.Flags().BoolVar(&restoreBackup, "restore-backup", false, "restore from .bak files if present")
	cmd.Flags().StringVar(&profile, "profile", "", "uninstall the rules of this profile (for example dev or prod)")
	return cmd
}

// uninstallProfile removes the rules of profile for the selected dotfiles. When
// names are given, each must define the profile; otherwise dotfiles without the
// profile are skipped.
func uninstallProfile(cmd *cobra.Command, mgr *dfpkg.Manager, dotfiles []*dfpkg.Dotfile, profile string, names []string) error {
	out := newPrinter(cmd.OutOrStderr())
	nameMap := make(map[string]bool)
	for _, name := range names {
		nameMap[name] = true
	}

	var failures []string
	removed := 0
	dryRunCount := 0
	for _, d := range dotfiles {
		if len(names) > 0 && !nameMap[d.Name] {
			continue
		}
		if len(names) == 0 && d.Profiles[profile] == nil {
			continue
		}

		results, err := mgr.UninstallRules(cmd.Context(), d, profile)
		if err != nil {
			out.fail("%s[%s]: %v", d.Name, profile, err)
			failures = append(failures, d.Name)
		}
		for _, r := range results {
			switch r.Status {
			case dfpkg.RuleRemoved:
				removed++
				out.ok("%s[%s] %s removed", d.Name, profile, r.Target)
			case dfpkg.RuleDryRun:
				dryRunCount++
				out.dryRun("[dry-run] %s[%s] remove %s", d.Name, profile, r.Target)
			case dfpkg.RuleSkipped:
				out.skip("%s[%s] %s skipped: %s", d.Name, profile, r.Target, r.Reason)
			}
		}
	}

	if len(failures) > 0 {
		return fmt.Errorf("failed to uninstall profile %q for %d dotfile(s): %v", profile, len(failures), failures)
	}
	if mgr.DryRun {
		out.summary("summary: %d rule(s) would be removed for profile %q (dry-run)", dryRunCount, profile)
		return nil
	}
	out.summary("summary: removed %d rule(s) for profile %q", removed, profile)
	return nil
}
