// File install.go implements the `envkit packages install` subcommand for
// installing declared packages (with transitive dependencies) and optionally
// attaching and persisting tags, dependencies, post-install commands, and sudo.
//
// Purpose: provides a single non-interactive entry point for full environment
// bootstrap, filtered batch installs, and targeted installs that also update
// package metadata in packages.yaml.
//
// Value: validates candidate manifest mutations (including dependency cycle
// checks) before running any provider commands, and persists metadata only after
// a successful non-dry-run install so failed runs never leave partial YAML edits.
//
// Impact: registered on `envkit packages` by [NewCmd]; mutates installed tools
// on the host and, when mutating flags are used without --dry-run, rewrites
// opts.File via [envkit.AddTags], [envkit.AddDependencies], [envkit.AddCommands],
// and [envkit.SetSudo].

package packages

import (
	"fmt"
	"slices"
	"strings"

	"github.com/mateothegreat/envkit/envkit"
	"github.com/mateothegreat/envkit/envkit/packages"
	"github.com/mateothegreat/envkit/envkit/providers"
	"github.com/spf13/cobra"
)

// newInstallCmd builds the `packages install [package...]` subcommand (alias `i`).
//
// Execution modes:
//   - Batch / filtered install (no mutating flags `--dependency`, `--command`,
//     `--sudo`, and `--tags` only when no positional package names are given):
//     installs all packages when no names are passed (or with `--all`/`-a`), or
//     the named packages, narrowed by `--provider`, `--tags` (no-arg mode), and
//     `--missing`. Resolves transitive dependencies via [runAction] with
//     withDeps=true. Prints "no matching packages to install" when filters match
//     nothing.
//   - Targeted mutating install (positional package names plus any of `--tags`,
//     `--dependency`, `--command`, or `--sudo`): validates tags, dependencies
//     (must exist, non-self, acyclic), and non-empty commands on a cloned
//     candidate [envkit.Config], runs `(*packages.Manager).Install` via
//     [runPackagesAction] with newly supplied commands passed as extraCmds, and
//     persists those additions to opts.File when opts.DryRun is false. Note that
//     `--provider` and `--missing` are not applied in this mode.
//
// Arguments:
//   - opts: shared root CLI options providing File, DryRun, and Workers; must be
//     non-nil.
//
// Returns a configured [*cobra.Command] whose RunE returns an error when `--all`
// is combined with package names, when mutating flags lack target packages, or
// when validation, cycle detection, installation, or YAML persistence fails.
//
// Examples:
//
//	cmd := newInstallCmd(opts)
//	cmd.SetArgs([]string{"--missing", "--provider", "brew"})
//	err := cmd.Execute()
//
//	cmd = newInstallCmd(opts)
//	cmd.SetArgs([]string{"jq", "--dependency", "git", "--tags", "cli,json"})
//	err = cmd.Execute()
func newInstallCmd(opts *Options) *cobra.Command {
	var all bool
	var missing bool
	var verbose bool
	var provs []string
	var tags []string
	var deps []string
	var cmds []string
	var sudo bool
	cmd := &cobra.Command{
		Use:               "install [package...]",
		Aliases:           []string{"i"},
		Short:             "Install packages (all when no package names; --missing, --provider, or --tags to filter)",
		ValidArgsFunction: completePackageNames(opts),
		RunE: func(cmd *cobra.Command, args []string) error {
			selected := args
			if all && len(selected) > 0 {
				return fmt.Errorf("--all cannot be combined with package names")
			}

			// Filter mode: when no positional package names were passed and
			// --provider, --tags, and/or --missing filters were provided (without mutating flags).
			if len(selected) == 0 && (len(provs) > 0 || len(tags) > 0 || missing) && len(deps) == 0 &&
				len(cmds) == 0 &&
				!sudo {
				pkgs, err := loadPackages(opts, nil)
				if err != nil {
					return err
				}
				filtered := envkit.FilterByProviders(pkgs, provs)
				filtered = envkit.FilterByTags(filtered, tags)
				if missing {
					mgr := newManager(cmd, opts)
					var onlyMissing []packages.Package
					for _, r := range mgr.Status(cmd.Context(), filtered) {
						if !r.Installed {
							onlyMissing = append(onlyMissing, r.Package)
						}
					}
					filtered = onlyMissing
				}
				if len(filtered) == 0 {
					fmt.Fprintln(cmd.OutOrStdout(), "no matching packages to install")
					return nil
				}
				names := make([]string, 0, len(filtered))
				for _, p := range filtered {
					names = append(names, p.Label())
				}
				return runAction(cmd, opts, names, true, (*packages.Manager).Install, verbose)
			}

			if len(tags) == 0 && len(deps) == 0 && len(cmds) == 0 && !sudo {
				if len(provs) > 0 || missing {
					pkgs, err := loadPackages(opts, selected)
					if err != nil {
						return err
					}
					filtered := envkit.FilterByProviders(pkgs, provs)
					if missing {
						mgr := newManager(cmd, opts)
						var onlyMissing []packages.Package
						for _, r := range mgr.Status(cmd.Context(), filtered) {
							if !r.Installed {
								onlyMissing = append(onlyMissing, r.Package)
							}
						}
						filtered = onlyMissing
					}
					if len(filtered) == 0 {
						fmt.Fprintln(cmd.OutOrStdout(), "no matching packages to install")
						return nil
					}
					names := make([]string, 0, len(filtered))
					for _, p := range filtered {
						names = append(names, p.Label())
					}
					return runAction(cmd, opts, names, true, (*packages.Manager).Install, verbose)
				}
				return runAction(cmd, opts, selected, true, (*packages.Manager).Install, verbose)
			}
			if len(selected) == 0 {
				switch {
				case len(deps) > 0:
					return fmt.Errorf("--dependency requires at least one target package")
				case len(cmds) > 0:
					return fmt.Errorf("--command requires at least one target package")
				case sudo:
					return fmt.Errorf("--sudo requires at least one target package")
				default:
					return fmt.Errorf("--tags requires at least one target package")
				}
			}

			var cleanTags []string
			if len(tags) > 0 {
				var err error
				cleanTags, err = parseCommaTags(tags)
				if err != nil {
					return err
				}
			}

			cleanDeps := make([]string, 0, len(deps))
			seenDep := make(map[string]bool, len(deps))
			for _, d := range deps {
				d = strings.TrimSpace(d)
				if d == "" {
					return fmt.Errorf("unknown or invalid dependency %q", d)
				}
				if seenDep[d] {
					continue
				}
				seenDep[d] = true
				cleanDeps = append(cleanDeps, d)
			}

			cleanCmds := make([]string, 0, len(cmds))
			seenCmd := make(map[string]bool, len(cmds))
			for _, c := range cmds {
				c = strings.TrimSpace(c)
				if c == "" {
					return fmt.Errorf("command cannot be empty")
				}
				if seenCmd[c] {
					continue
				}
				seenCmd[c] = true
				cleanCmds = append(cleanCmds, c)
			}

			cfg, err := envkit.Load(opts.File)
			if err != nil {
				return err
			}
			if err := cfg.Validate(providers.All()); err != nil {
				return fmt.Errorf("%s: %w", opts.File, err)
			}
			if _, err := cfg.Select(selected); err != nil {
				return err
			}

			existingNames := make(map[string]bool, len(cfg.Packages))
			for _, p := range cfg.Packages {
				existingNames[p.Label()] = true
			}
			selectedSet := make(map[string]bool, len(selected))
			for _, s := range selected {
				selectedSet[s] = true
			}
			for _, d := range cleanDeps {
				if !existingNames[d] {
					return fmt.Errorf("unknown dependency %q in %s", d, opts.File)
				}
				if selectedSet[d] {
					return fmt.Errorf("package %q cannot depend on itself", d)
				}
			}

			candidate := &envkit.Config{
				InstallPath: cfg.InstallPath,
				Packages:    slices.Clone(cfg.Packages),
			}
			for i := range candidate.Packages {
				if !selectedSet[candidate.Packages[i].Label()] {
					continue
				}
				if sudo {
					candidate.Packages[i].Sudo = true
				}
				if len(cleanTags) > 0 {
					have := make(map[string]bool, len(candidate.Packages[i].Tags))
					for _, existing := range candidate.Packages[i].Tags {
						have[strings.ToLower(strings.TrimSpace(existing))] = true
					}
					merged := slices.Clone(candidate.Packages[i].Tags)
					for _, t := range cleanTags {
						if key := strings.ToLower(t); !have[key] {
							merged = append(merged, t)
							have[key] = true
						}
					}
					candidate.Packages[i].Tags = merged
				}
				if len(cleanDeps) > 0 {
					have := make(map[string]bool, len(candidate.Packages[i].Dependencies))
					for _, existing := range candidate.Packages[i].Dependencies {
						have[existing.Name] = true
					}
					merged := slices.Clone(candidate.Packages[i].Dependencies)
					for _, d := range cleanDeps {
						if !have[d] {
							merged = append(merged, envkit.Dependency{Name: d})
							have[d] = true
						}
					}
					candidate.Packages[i].Dependencies = merged
				}
				if len(cleanCmds) > 0 {
					have := make(map[string]bool, len(candidate.Packages[i].Commands))
					for _, existing := range candidate.Packages[i].Commands {
						have[existing] = true
					}
					merged := slices.Clone(candidate.Packages[i].Commands)
					for _, c := range cleanCmds {
						if !have[c] {
							merged = append(merged, c)
							have[c] = true
						}
					}
					candidate.Packages[i].Commands = merged
				}
			}
			if err := candidate.Validate(providers.All()); err != nil {
				return fmt.Errorf("%s: %w", opts.File, err)
			}

			opts.installPath = cfg.InstallPath
			pkgs, err := candidate.SelectWithDeps(selected)
			if err != nil {
				return err
			}
			var extraCmds map[string][]string
			if len(cleanCmds) > 0 {
				extraCmds = make(map[string][]string, len(selected))
				for _, s := range selected {
					extraCmds[s] = cleanCmds
				}
			}
			stream := len(pkgs) == 1 && len(selected) > 0
			if err := runPackagesAction(
				cmd,
				opts,
				pkgs,
				actionOpts{actionName: "install", stream: stream, verbose: verbose, extraCmds: extraCmds},
				(*packages.Manager).Install,
			); err != nil {
				return err
			}
			if !opts.DryRun {
				if len(cleanTags) > 0 {
					if err := envkit.AddTags(opts.File, selected, cleanTags); err != nil {
						return err
					}
				}
				if len(cleanDeps) > 0 {
					if err := envkit.AddDependencies(opts.File, selected, cleanDeps); err != nil {
						return err
					}
				}
				if len(cleanCmds) > 0 {
					if err := envkit.AddCommands(opts.File, selected, cleanCmds); err != nil {
						return err
					}
				}
				if sudo {
					if err := envkit.SetSudo(opts.File, selected, true); err != nil {
						return err
					}
				}
			}
			return nil
		},
	}
	cmd.Flags().BoolVarP(&all, "all", "a", false, "install all packages in the packages file")
	cmd.Flags().
		BoolVar(&missing, "missing", false, "install only packages that are not currently installed")
	cmd.Flags().
		BoolVarP(&verbose, "verbose", "v", false, "print timestamped progress lines for each package")
	cmd.Flags().
		StringSliceVar(&provs, "provider", nil, "filter packages by provider(s) (e.g. --provider brew,uvx)")
	cmd.Flags().
		StringSliceVar(&tags, "tags", nil, "filter by tag(s) when no package names given, or attach tags onto named package(s)")
	cmd.Flags().
		StringSliceVar(&deps, "dependency", nil, "package dependency name(s) to install first and save to the packages file")
	cmd.Flags().
		StringArrayVar(&cmds, "command", nil, "post-install shell command(s) to run after install and save to the packages file")
	cmd.Flags().
		BoolVar(&sudo, "sudo", false, "run post-install commands (and curl installer scripts) with sudo and save to the packages file")
	_ = cmd.RegisterFlagCompletionFunc("provider", completeProviders())
	_ = cmd.RegisterFlagCompletionFunc("tags", completeTags(opts))
	_ = cmd.RegisterFlagCompletionFunc("dependency", completePackageNames(opts))
	return cmd
}
