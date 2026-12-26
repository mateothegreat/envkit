package packages

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/mateothegreat/envkit/envkit"
	"github.com/mateothegreat/envkit/envkit/providers"
	"github.com/spf13/cobra"
)

// newInstallCmd builds the `packages install [package...]` subcommand.
//
// When called with no positional arguments and no local flags
// (`envkit packages install`), it launches the interactive Bubbletea wizard to
// select existing packages by provider or add and install a new package. Pass
// `--all` (`-a`) to install every package in opts.File non-interactively, or
// filter by `--provider` and/or `--tags` when no package names are passed.
//
// When positional package names are given, `--tags`, `--dependency`,
// `--command`, and `--sudo` attach and persist those settings onto the targeted
// package(s) after a successful non-dry-run install.
//
// Parameters:
//   - opts: shared root CLI options.
func newInstallCmd(opts *Options) *cobra.Command {
	var all bool
	var missing bool
	var provs []string
	var tags []string
	var deps []string
	var cmds []string
	var sudo bool
	cmd := &cobra.Command{
		Use:               "install [package...]",
		Short:             "Install packages (wizard when no args/flags; --all, --missing, --provider, or --tags to filter)",
		ValidArgsFunction: completePackageNames(opts),
		RunE: func(cmd *cobra.Command, args []string) error {
			selected := args
			fromWizard := false
			if len(args) == 0 && !hasLocalFlags(cmd) {
				cfg, err := envkit.Load(opts.File)
				if err != nil {
					return err
				}
				if err := cfg.Validate(providers.All()); err != nil {
					return fmt.Errorf("%s: %w", opts.File, err)
				}
				res, err := runWizard(cmd, wizardModeInstall, cfg, wizardResult{Install: true})
				if errors.Is(err, ErrWizardCancelled) {
					fmt.Fprintln(cmd.OutOrStdout(), "cancelled")
					return nil
				}
				if err != nil {
					return err
				}
				if res.IsNewPackage {
					return executeAdd(cmd, opts, res.Package, true, res.Force)
				}
				selected = res.SelectedNames
				tags = res.ExtraTags
				deps = res.ExtraDeps
				cmds = res.ExtraCommands
				sudo = res.ExtraSudo
				fromWizard = true
			}
			if all && len(selected) > 0 {
				return fmt.Errorf("--all cannot be combined with package names")
			}

			// Filter mode: when no positional package names were passed and
			// --provider, --tags, and/or --missing filters were provided (without mutating flags).
			if !fromWizard && len(selected) == 0 && (len(provs) > 0 || len(tags) > 0 || missing) && len(deps) == 0 && len(cmds) == 0 && !sudo {
				pkgs, err := loadPackages(opts, nil)
				if err != nil {
					return err
				}
				filtered := envkit.FilterByProviders(pkgs, provs)
				filtered = envkit.FilterByTags(filtered, tags)
				if missing {
					mgr := newManager(cmd, opts)
					var onlyMissing []envkit.Package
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
				return runAction(cmd, opts, names, true, (*envkit.Manager).Install)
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
						var onlyMissing []envkit.Package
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
					return runAction(cmd, opts, names, true, (*envkit.Manager).Install)
				}
				return runAction(cmd, opts, selected, true, (*envkit.Manager).Install)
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

			existingNames := make(map[string]bool, len(cfg.Plugins))
			for _, p := range cfg.Plugins {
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
				Plugins:     slices.Clone(cfg.Plugins),
			}
			for i := range candidate.Plugins {
				if !selectedSet[candidate.Plugins[i].Label()] {
					continue
				}
				if sudo {
					candidate.Plugins[i].Sudo = true
				}
				if len(cleanTags) > 0 {
					have := make(map[string]bool, len(candidate.Plugins[i].Tags))
					for _, existing := range candidate.Plugins[i].Tags {
						have[strings.ToLower(strings.TrimSpace(existing))] = true
					}
					merged := slices.Clone(candidate.Plugins[i].Tags)
					for _, t := range cleanTags {
						if key := strings.ToLower(t); !have[key] {
							merged = append(merged, t)
							have[key] = true
						}
					}
					candidate.Plugins[i].Tags = merged
				}
				if len(cleanDeps) > 0 {
					have := make(map[string]bool, len(candidate.Plugins[i].Dependencies))
					for _, existing := range candidate.Plugins[i].Dependencies {
						have[existing.Name] = true
					}
					merged := slices.Clone(candidate.Plugins[i].Dependencies)
					for _, d := range cleanDeps {
						if !have[d] {
							merged = append(merged, envkit.Dependency{Name: d})
							have[d] = true
						}
					}
					candidate.Plugins[i].Dependencies = merged
				}
				if len(cleanCmds) > 0 {
					have := make(map[string]bool, len(candidate.Plugins[i].Commands))
					for _, existing := range candidate.Plugins[i].Commands {
						have[existing] = true
					}
					merged := slices.Clone(candidate.Plugins[i].Commands)
					for _, c := range cleanCmds {
						if !have[c] {
							merged = append(merged, c)
							have[c] = true
						}
					}
					candidate.Plugins[i].Commands = merged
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
			if err := runPackagesAction(cmd, opts, pkgs, actionOpts{actionName: "install", stream: stream, extraCmds: extraCmds}, (*envkit.Manager).Install); err != nil {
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
	cmd.Flags().BoolVar(&missing, "missing", false, "install only packages that are not currently installed")
	cmd.Flags().StringSliceVar(&provs, "provider", nil, "filter packages by provider(s) (e.g. --provider brew,uvx)")
	cmd.Flags().StringSliceVar(&tags, "tags", nil, "filter by tag(s) when no package names given, or attach tags onto named package(s)")
	cmd.Flags().StringSliceVar(&deps, "dependency", nil, "package dependency name(s) to install first and save to the packages file")
	cmd.Flags().StringArrayVar(&cmds, "command", nil, "post-install shell command(s) to run after install and save to the packages file")
	cmd.Flags().BoolVar(&sudo, "sudo", false, "run post-install commands (and curl installer scripts) with sudo and save to the packages file")
	_ = cmd.RegisterFlagCompletionFunc("provider", completeProviders())
	_ = cmd.RegisterFlagCompletionFunc("tags", completeTags(opts))
	_ = cmd.RegisterFlagCompletionFunc("dependency", completePackageNames(opts))
	return cmd
}
