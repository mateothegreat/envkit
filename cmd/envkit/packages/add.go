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

// newAddCmd builds the `packages add <name>` subcommand, which appends a new
// [envkit.Package] entry to opts.File via [envkit.AddPackage] and keeps the
// `plugins` list sorted ascending by name.
//
// When `--bin` is omitted, Executable defaults to `<name>`. When called with
// no positional arguments and no flags (`envkit packages add`), it launches
// the interactive Bubbletea wizard. Otherwise `--provider` is required.
// Repeatable `--command` flags attach post-install shell commands stored under
// YAML `commands:`. The entry is validated before modifying opts.File, and
// when `--install` is passed the package is installed before being written so
// a failed install never leaves a broken entry in opts.File.
//
// Parameters:
//   - opts: shared root CLI options providing opts.File.
func newAddCmd(opts *Options) *cobra.Command {
	var p envkit.Package
	var deps []string
	var cmds []string
	var tags []string
	var install bool
	var force bool
	cmd := &cobra.Command{
		Use:       "add [name]",
		Aliases:   []string{"a"},
		Short:     "Add a package to the file (interactive wizard when called with no args/flags)",
		Args:      cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 && !hasLocalFlags(cmd) {
				cfg, err := envkit.Load(opts.File)
				if err != nil {
					return err
				}
				res, err := runWizard(cmd, wizardModeAdd, cfg, wizardResult{
					IsNewPackage: true,
					Package:      p,
				})
				if errors.Is(err, ErrWizardCancelled) {
					fmt.Fprintln(cmd.OutOrStdout(), "cancelled")
					return nil
				}
				if err != nil {
					return err
				}
				return executeAdd(cmd, opts, res.Package, res.Install, res.Force)
			}

			if len(args) != 1 {
				return fmt.Errorf("accepts 1 arg(s), received %d", len(args))
			}
			p.Name = args[0]
			p.Interpreter = strings.TrimSpace(p.Interpreter)
			seenDep := make(map[string]bool, len(deps))
			for _, d := range deps {
				d = strings.TrimSpace(d)
				if d != "" && seenDep[d] {
					continue
				}
				seenDep[d] = true
				p.Dependencies = append(p.Dependencies, envkit.Dependency{Name: d})
			}
			seenCmd := make(map[string]bool, len(cmds))
			for _, c := range cmds {
				c = strings.TrimSpace(c)
				if c == "" {
					return notAddedError(cmd, p.Label(), opts.File, fmt.Errorf("command cannot be empty"))
				}
				if seenCmd[c] {
					continue
				}
				seenCmd[c] = true
				p.Commands = append(p.Commands, c)
			}
			if len(tags) > 0 {
				parsedTags, err := parseCommaTags(tags)
				if err != nil {
					return notAddedError(cmd, p.Label(), opts.File, err)
				}
				p.Tags = parsedTags
			}

			if p.Provider == "" {
				return fmt.Errorf(`required flag(s) "provider" not set`)
			}
			return executeAdd(cmd, opts, p, install, force)
		},
	}
	f := cmd.Flags()
	f.StringVar(&p.Provider, "provider", "", "provider: asdf, brew, go, npm, pnpm, curl, github, git, helm, macports, pip, uvx (required when non-interactive)")
	f.StringVar(&p.Version, "version", "latest", "version to pin, or latest")
	f.StringVar(&p.Executable, "bin", "", "executable name (default: name)")
	f.StringVar(&p.URL, "url", "", "repo, module, or plugin url")
	f.StringVar(&p.Package, "package", "", "provider package identifier (default: name)")
	f.StringVar(&p.Tap, "tap", "", "brew tap")
	f.BoolVar(&p.Cask, "cask", false, "install Homebrew package as a cask (--cask)")
	f.StringVar(&p.Target, "target", "", "install directory override for curl/github binaries")
	f.StringVar(&p.Interpreter, "interpreter", "", "interpreter to run downloaded curl script (e.g. sh, bash, python3)")
	f.BoolVar(&p.Save, "save", false, "keep cloned git repository on disk instead of using a temporary directory")
	f.BoolVar(&p.Sudo, "sudo", false, "run post-install commands (and curl installer scripts) with sudo")
	f.StringVar(&p.Docs, "docs", "", "documentation url")
	f.StringVar(&p.Description, "description", "", "package description")
	f.StringSliceVar(&tags, "tags", nil, "comma-separated tag(s) to associate with the package (e.g. --tags a,b,c)")
	f.StringSliceVar(&deps, "dependency", nil, "package dependency name(s) that must be installed first")
	f.StringArrayVar(&cmds, "command", nil, "post-install shell command(s) to run after install and save to the packages file")
	f.BoolVar(&install, "install", false, "install the package before adding it")
	f.BoolVar(&force, "force", false, "overwrite existing entry, install even if already installed, and run commands")
	_ = cmd.RegisterFlagCompletionFunc("provider", completeProviders())
	_ = cmd.RegisterFlagCompletionFunc("tags", completeTags(opts))
	_ = cmd.RegisterFlagCompletionFunc("dependency", completePackageNames(opts))
	return cmd
}

// executeAdd validates p, optionally installs p (and its dependencies), and
// writes p to opts.File via [envkit.AddPackage] or [envkit.UpsertPackage].
func executeAdd(cmd *cobra.Command, opts *Options, p envkit.Package, install, force bool) error {
	if p.Executable == "" {
		p.Executable = p.Name
	}
	if p.Provider == "uvx" && p.Package == "" {
		p.Package = p.Name
	}
	p.Interpreter = strings.TrimSpace(p.Interpreter)

	cfg, err := envkit.Load(opts.File)
	if err != nil {
		return err
	}
	existingNames := make(map[string]bool, len(cfg.Plugins))
	alreadyInFile := false
	for _, existing := range cfg.Plugins {
		existingNames[existing.Label()] = true
		if existing.Label() == p.Label() {
			if !force {
				dupErr := fmt.Errorf("package %q %w in %s", p.Label(), envkit.ErrPackageExists, opts.File)
				installCmd := fmt.Sprintf("envkit packages install %s", p.Label())
				if useColor(cmd.ErrOrStderr()) {
					installCmd = "\x1b[32m" + installCmd + "\x1b[0m"
				}
				return fmt.Errorf("%w\nInstall it now with %s", dupErr, installCmd)
			}
			alreadyInFile = true
		}
	}
	pOnly := p
	pOnly.Dependencies = nil
	if err := (&envkit.Config{Plugins: []envkit.Package{pOnly}}).Validate(providers.All()); err != nil {
		return notAddedError(cmd, p.Label(), opts.File, err)
	}
	for _, dep := range p.Dependencies {
		if dep.Name == "" || dep.Name == p.Label() || !existingNames[dep.Name] {
			return notAddedError(cmd, p.Label(), opts.File, fmt.Errorf("unknown or invalid dependency %q", dep.Name))
		}
	}
	candidatePlugins := slices.Clone(cfg.Plugins)
	if alreadyInFile {
		for i := range candidatePlugins {
			if candidatePlugins[i].Label() == p.Label() {
				candidatePlugins[i] = p
				break
			}
		}
	} else {
		candidatePlugins = append(candidatePlugins, p)
	}
	candidate := &envkit.Config{
		InstallPath: cfg.InstallPath,
		Plugins:     candidatePlugins,
	}
	if alreadyInFile {
		if err := candidate.Validate(providers.All()); err != nil {
			return notAddedError(cmd, p.Label(), opts.File, err)
		}
	}
	if install || force {
		opts.installPath = cfg.InstallPath
		toInstall, err := candidate.SelectWithDeps([]string{p.Label()})
		if err != nil {
			return notAddedError(cmd, p.Label(), opts.File, err)
		}
		var extraCmds map[string][]string
		if len(p.Commands) > 0 {
			extraCmds = map[string][]string{p.Label(): p.Commands}
		}
		var forceMap map[string]bool
		if force {
			forceMap = map[string]bool{p.Label(): true}
		}
		ao := actionOpts{
			actionName: "install",
			stream:     len(toInstall) == 1,
			extraCmds:  extraCmds,
			force:      forceMap,
		}
		if err := runPackagesAction(cmd, opts, toInstall, ao, (*envkit.Manager).Install); err != nil {
			return notAddedError(cmd, p.Label(), opts.File, err)
		}
	}
	if opts.DryRun {
		verb := "add"
		prep := "to"
		if force && alreadyInFile {
			verb = "update"
			prep = "in"
		}
		fmt.Fprintf(cmd.OutOrStdout(), "[dry-run] would %s %s (%s, %s) %s %s\n", verb, p.Name, p.Provider, p.Version, prep, opts.File)
		return nil
	}
	if force {
		if err := envkit.UpsertPackage(opts.File, p); err != nil {
			return err
		}
		verb := "added"
		prep := "to"
		if alreadyInFile {
			verb = "updated"
			prep = "in"
		}
		fmt.Fprintf(cmd.OutOrStdout(), "%s %s (%s, %s) %s %s\n", verb, p.Name, p.Provider, p.Version, prep, opts.File)
		return nil
	}
	if err := envkit.AddPackage(opts.File, p); err != nil {
		if errors.Is(err, envkit.ErrPackageExists) {
			installCmd := fmt.Sprintf("envkit packages install %s", p.Label())
			if useColor(cmd.ErrOrStderr()) {
				installCmd = "\x1b[32m" + installCmd + "\x1b[0m"
			}
			return fmt.Errorf("%w\nInstall it now with %s", err, installCmd)
		}
		return err
	}
	fmt.Fprintf(cmd.OutOrStdout(), "added %s (%s, %s) to %s\n", p.Name, p.Provider, p.Version, opts.File)
	return nil
}

// notAddedError appends a yellow notice after err telling the user that name
// was not written to file because validation or installation failed.
//
// Parameters:
//   - cmd: Cobra command whose stderr stream controls color detection.
//   - name: package label that was not added.
//   - file: packages file path left unmodified.
//   - err: underlying validation or installation error.
func notAddedError(cmd *cobra.Command, name, file string, err error) error {
	notice := fmt.Sprintf("%s was not added to %s", name, file)
	if useColor(cmd.ErrOrStderr()) {
		notice = "\x1b[33m" + notice + "\x1b[0m"
	}
	return fmt.Errorf("%w\n%s", err, notice)
}
