package packages

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/mateothegreat/envkit/envkit"
	"github.com/mateothegreat/envkit/envkit/packages"
	"github.com/mateothegreat/envkit/envkit/providers"
	"github.com/spf13/cobra"
)

// newAddCmd builds the `packages add [name]` (alias `a`) subcommand.
//
// Purpose: adds a new [packages.Package] entry to opts.File (sorted ascending by
// label), either through CLI flags or via the interactive Bubbletea wizard.
//
// Value: validates fields, deduplicates repeatable `--dependency`, `--command`,
// and `--tags` flags, registers shell completions, and ensures `--install` or
// `--force` installs before writing so failed installs never corrupt opts.File.
//
// Impact: when invoked with no positional args and no local flags, launches
// [runWizard]; otherwise requires exactly one positional `<name>` and
// `--provider`. Mutates opts.File via [executeAdd] unless opts.DryRun is true.
//
// Arguments:
//   - opts: non-nil shared root CLI options providing File, DryRun, and Workers.
//
// Returns the configured `add` *cobra.Command.
//
// Examples:
//
//	parent.AddCommand(newAddCmd(opts))
func newAddCmd(opts *Options) *cobra.Command {
	var p packages.Package
	var deps []string
	var cmds []string
	var tags []string
	var install bool
	var force bool
	cmd := &cobra.Command{
		Use:     "add [name]",
		Aliases: []string{"a"},
		Short:   "Add a package to the file (interactive wizard when called with no args/flags)",
		Args:    cobra.MaximumNArgs(1),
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
	f.StringVar(
		&p.Provider,
		"provider",
		"",
		"provider: asdf, brew, go, npm, pnpm, curl, github, git, helm, macports, pip, uvx, docker (required when non-interactive)",
	)
	f.StringVar(&p.Version, "version", "latest", "version to pin, or latest")
	f.StringVar(&p.Executable, "bin", "", "executable name (default: name)")
	f.StringVar(&p.URL, "url", "", "repo, module, or plugin url")
	f.StringVar(&p.Package, "package", "", "provider package identifier (default: name)")
	f.StringVar(&p.Tap, "tap", "", "brew tap")
	f.BoolVar(&p.Cask, "cask", false, "install Homebrew package as a cask (--cask)")
	f.StringVar(&p.Target, "target", "", "install directory override for curl/github binaries")
	f.StringVar(
		&p.Interpreter,
		"interpreter",
		"",
		"interpreter to run downloaded curl script (e.g. sh, bash, python3)",
	)
	f.BoolVar(
		&p.Save,
		"save",
		false,
		"keep cloned git repository on disk instead of using a temporary directory",
	)
	f.BoolVar(
		&p.Sudo,
		"sudo",
		false,
		"run post-install commands (and curl installer scripts) with sudo",
	)
	f.StringVar(&p.Docs, "docs", "", "documentation url")
	f.StringVar(&p.Description, "description", "", "package description")
	f.StringSliceVar(
		&tags,
		"tags",
		nil,
		"comma-separated tag(s) to associate with the package (e.g. --tags a,b,c)",
	)
	f.StringSliceVar(
		&deps,
		"dependency",
		nil,
		"package dependency name(s) that must be installed first",
	)
	f.StringArrayVar(
		&cmds,
		"command",
		nil,
		"post-install shell command(s) to run after install and save to the packages file",
	)
	f.BoolVar(&install, "install", false, "install the package before adding it")
	f.BoolVar(
		&force,
		"force",
		false,
		"overwrite existing entry, install even if already installed, and run commands",
	)
	_ = cmd.RegisterFlagCompletionFunc("provider", completeProviders())
	_ = cmd.RegisterFlagCompletionFunc("tags", completeTags(opts))
	_ = cmd.RegisterFlagCompletionFunc("dependency", completePackageNames(opts))
	return cmd
}

// executeAdd normalizes defaults on p, validates p and its dependencies,
// optionally installs p (and transitive dependencies), and writes p to
// opts.File unless opts.DryRun is true.
//
// Purpose: shares the full add/upsert validation, install-before-write, and
// dry-run pipeline between the CLI `add` command, the add wizard, and `browse`.
//
// Value: prevents broken entries from reaching opts.File by validating against
// [providers.All] and verifying install success before mutating YAML, and
// prints a helpful `envkit packages install <name>` hint on duplicate entries.
//
// Impact: reads opts.File, sets opts.installPath when installing, runs
// [runPackagesAction] with `(*packages.Manager).Install` whenever install or
// force is true, and writes opts.File via [envkit.UpsertPackage] (when force)
// or [envkit.AddPackage] (otherwise). Defaults empty Executable to p.Name and
// empty Package to p.Name for `uvx`. When overwriting an existing entry under
// force, re-validates the full candidate manifest to catch dependency cycles.
//
// Arguments:
//   - cmd: non-nil Cobra command providing Context() and stdio streams.
//   - opts: non-nil shared root CLI options (File, DryRun, Workers; receives
//     installPath when installing).
//   - p: package entry to validate, optionally install, and persist.
//   - install: when true, installs p and its dependencies before writing.
//   - force: when true, allows overwriting an existing entry, forces
//     installation (even if already present), runs commands, and uses upsert.
//
// Returns nil on success, an error wrapping [envkit.ErrPackageExists] if p
// already exists without force, or a [notAddedError]-wrapped validation or
// install error (leaving opts.File untouched).
//
// Examples:
//
//	err := executeAdd(cmd, opts, pkg, true, false)
func executeAdd(cmd *cobra.Command, opts *Options, p packages.Package, install, force bool) error {
	if p.Executable == "" {
		p.Executable = p.Name
	}
	if p.Provider == "uvx" && p.Package == "" {
		p.Package = p.Name
	}
	p.Interpreter = strings.TrimSpace(p.Interpreter)
	if err := applyDockerURL(&p); err != nil {
		return err
	}

	cfg, err := envkit.Load(opts.File)
	if err != nil {
		return err
	}
	existingNames := make(map[string]bool, len(cfg.Packages))
	alreadyInFile := false
	for _, existing := range cfg.Packages {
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
	if err := (&envkit.Config{Packages: []packages.Package{pOnly}}).Validate(
		providers.All(),
	); err != nil {
		return notAddedError(cmd, p.Label(), opts.File, err)
	}
	for _, dep := range p.Dependencies {
		if dep.Name == "" || dep.Name == p.Label() || !existingNames[dep.Name] {
			return notAddedError(
				cmd,
				p.Label(),
				opts.File,
				fmt.Errorf("unknown or invalid dependency %q", dep.Name),
			)
		}
	}
	candidatePackages := slices.Clone(cfg.Packages)
	if alreadyInFile {
		for i := range candidatePackages {
			if candidatePackages[i].Label() == p.Label() {
				candidatePackages[i] = p
				break
			}
		}
	} else {
		candidatePackages = append(candidatePackages, p)
	}
	candidate := &envkit.Config{
		InstallPath: cfg.InstallPath,
		Packages:    candidatePackages,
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
		if err := runPackagesAction(cmd, opts, toInstall, ao, (*packages.Manager).Install); err != nil {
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
		fmt.Fprintf(
			cmd.OutOrStdout(),
			"[dry-run] would %s %s (%s, %s) %s %s\n",
			verb,
			p.Name,
			p.Provider,
			p.Version,
			prep,
			opts.File,
		)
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
		fmt.Fprintf(
			cmd.OutOrStdout(),
			"%s %s (%s, %s) %s %s\n",
			verb,
			p.Name,
			p.Provider,
			p.Version,
			prep,
			opts.File,
		)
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
	fmt.Fprintf(
		cmd.OutOrStdout(),
		"added %s (%s, %s) to %s\n",
		p.Name,
		p.Provider,
		p.Version,
		opts.File,
	)
	return nil
}

// notAddedError wraps err with a newline-separated `"<name> was not added to
// <file>"` notice, colored ANSI yellow when cmd.ErrOrStderr() supports color.
func notAddedError(cmd *cobra.Command, name, file string, err error) error {
	notice := fmt.Sprintf("%s was not added to %s", name, file)
	if useColor(cmd.ErrOrStderr()) {
		notice = "\x1b[33m" + notice + "\x1b[0m"
	}
	return fmt.Errorf("%w\n%s", err, notice)
}

// applyDockerURL sets p.URL to http://localhost:<port> from the first published
// port in a docker provider's `docker run` command. Non-docker packages and
// commands without a host port are left unchanged.
//
// Impact: overwrites p.URL when the command publishes a host port, so the URL
// always matches the command in packages.yaml.
//
// Arguments:
//   - p: package entry to update in place.
//
// Returns the parse error for a malformed docker command, or nil.
//
// Examples:
//
//	p := packages.Package{Provider: "docker", Package: "docker run -p 8080:80 --name web nginx"}
//	_ = applyDockerURL(&p) // p.URL == "http://localhost:8080"
func applyDockerURL(p *packages.Package) error {
	if p.Provider != "docker" {
		return nil
	}
	run, err := providers.ParseDockerRun(p.PkgName())
	if err != nil {
		return err
	}
	if run.HostPort != "" {
		p.URL = "http://localhost:" + run.HostPort
	}
	return nil
}
