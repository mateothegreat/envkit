// File delete.go implements the `envkit dotfiles delete` subcommand.
package dotfiles

import (
	"fmt"
	"path/filepath"

	dfpkg "github.com/mateothegreat/envkit/envkit/dotfiles"
	"github.com/spf13/cobra"
)

func newDeleteCmd(opts *Options) *cobra.Command {
	var profile string
	var remove bool

	cmd := &cobra.Command{
		Use:   "delete [name...] --profile <name>",
		Short: "Uninstall a profile's rules and permanently delete their target directories",
		Long: `Delete the rules of a profile. Each rule is uninstalled first, the same way
"envkit dotfiles uninstall --profile" does it. Then the target directory of
every rule that was removed is deleted permanently. A target directory is the
directory the rule installed into (the parent of the rule's target, or the
target itself when it is a directory). Nothing is moved to the trash.

Only rules that were actually removed have their directory deleted. Rules that
were skipped, for example a link target that is a real file you own, keep their
directory. A rule that restored a "<target>.bak" keeps its directory too, so the
restored file survives.

The directories of the home directory, the filesystem root, the dotfiles
repository, rule sources, and dotfiles.yaml are never deleted. Symlinked
directories are not followed and not deleted.

With --remove, the profile is also deleted from its dotfile entry in
dotfiles.yaml, once its directories were deleted. Comments in the file are kept.

Dotfiles without the profile are skipped unless they are named explicitly.
Post-install commands are not reversed. Use --dry-run to preview.`,
		Example: `  envkit dotfiles delete --profile dev
  envkit dotfiles delete my-dotfiles --profile dev --remove
  envkit --dry-run dotfiles delete --profile dev`,
		RunE: func(cmd *cobra.Command, args []string) error {
			out := newPrinter(cmd.OutOrStderr())
			if opts.Config == nil {
				return fmt.Errorf("no dotfiles configuration found")
			}
			if err := opts.Config.Validate(); err != nil {
				return fmt.Errorf("invalid configuration: %w", err)
			}

			nameMap := make(map[string]bool)
			for _, name := range args {
				nameMap[name] = true
			}

			mgr := dfpkg.NewManager(opts.DryRun, false)
			configPath, err := filepath.Abs(opts.File)
			if err != nil {
				return fmt.Errorf("resolve %s: %w", opts.File, err)
			}

			var failures []string
			var removedFromFile []string
			deletedDirs := 0
			dryRunDirs := 0
			for _, d := range opts.Config.Dotfiles {
				if len(args) > 0 && !nameMap[d.Name] {
					continue
				}
				if len(args) == 0 && d.Profiles[profile] == nil {
					continue
				}
				if _, ok := d.Profiles[profile]; !ok {
					out.fail("%s: no profile %q", d.Name, profile)
					failures = append(failures, d.Name)
					continue
				}

				results, err := mgr.UninstallRules(cmd.Context(), d, profile)
				if err != nil {
					out.fail("%s[%s]: %v", d.Name, profile, err)
					failures = append(failures, d.Name)
					continue
				}
				for _, r := range results {
					switch r.Status {
					case dfpkg.RuleRemoved:
						out.ok("%s[%s] %s removed", d.Name, profile, r.Target)
					case dfpkg.RuleDryRun:
						out.dryRun("[dry-run] %s[%s] remove %s", d.Name, profile, r.Target)
					case dfpkg.RuleSkipped:
						out.skip("%s[%s] %s skipped: %s", d.Name, profile, r.Target, r.Reason)
					}
				}

				protected := []string{dfpkg.ExpandPath(d.SourceOrTarget()), configPath}
				for _, r := range results {
					protected = append(protected, r.Source)
				}
				dirs, err := mgr.DeleteProfileDirs(results, protected...)
				for _, dir := range dirs {
					switch dir.Status {
					case dfpkg.RuleRemoved:
						deletedDirs++
						out.ok("%s[%s] %s directory deleted", d.Name, profile, dir.Dir)
					case dfpkg.RuleDryRun:
						dryRunDirs++
						out.dryRun("[dry-run] %s[%s] delete directory %s", d.Name, profile, dir.Dir)
					default:
						out.skip("%s[%s] %s directory kept: %s", d.Name, profile, dir.Dir, dir.Reason)
					}
				}
				if err != nil {
					out.fail("%s[%s]: %v", d.Name, profile, err)
					failures = append(failures, d.Name)
					continue
				}

				if remove {
					removedFromFile = append(removedFromFile, d.Name)
				}
			}

			if remove && len(removedFromFile) > 0 {
				if opts.DryRun {
					for _, name := range removedFromFile {
						out.dryRun("[dry-run] remove %s[%s] from %s", name, profile, opts.File)
					}
				} else {
					for _, name := range removedFromFile {
						found, err := dfpkg.RemoveProfile(opts.File, name, profile)
						if err != nil {
							out.fail("%s[%s]: remove from %s: %v", name, profile, opts.File, err)
							failures = append(failures, name)
							continue
						}
						if found {
							out.ok("%s[%s] removed from %s", name, profile, opts.File)
						}
					}
				}
			}

			if len(failures) > 0 {
				return fmt.Errorf("failed to delete profile %q for %d dotfile(s): %v", profile, len(failures), failures)
			}
			if opts.DryRun {
				out.summary("summary: %d directory(s) would be deleted for profile %q (dry-run)", dryRunDirs, profile)
				return nil
			}
			out.summary("summary: deleted %d directory(s) for profile %q", deletedDirs, profile)
			return nil
		},
	}

	cmd.Flags().StringVar(&profile, "profile", "", "delete the rules and target directories of this profile (for example dev or prod)")
	cmd.Flags().BoolVar(&remove, "remove", false, "also remove the profile from its dotfiles.yaml entry")
	_ = cmd.MarkFlagRequired("profile")
	return cmd
}
