// Package dotfiles implements the `envkit dotfiles` CLI subcommand group
// (link, uninstall, list, status, edit, add, browse, doctor).
//
// Purpose: provides the Cobra command tree and interactive workflows for
// managing dotfiles declared in packages.yaml.
//
// Value: keeps manifest loading, dotfile validation, dry-run handling,
// and progress UI consistent across every dotfile subcommand.
//
// Impact: subcommand names, aliases, flag bindings, and stdout/stderr output
// contracts are user-facing CLI interfaces.
package dotfiles

import (
	"os"

	"github.com/charmbracelet/x/term"
	"github.com/mateothegreat/envkit/envkit/dotfiles"
	"github.com/spf13/cobra"
)

// Options holds shared CLI flags for the dotfiles command group.
//
// Role: passed to every subcommand's RunE to provide consistent access to
// config file, dry-run mode, and worker concurrency.
type Options struct {
	// File is the resolved dotfiles.yaml path (populated by PersistentPreRun).
	File string

	// Config is the loaded dotfiles configuration
	Config *dotfiles.Config

	// DryRun suppresses filesystem writes when true.
	DryRun bool

	// Workers controls concurrent dotfile operations.
	Workers int

	// Debug enables debug/trace logging (`--debug` / `-d`).
	Debug bool

	// LoadErr is the error from reading or parsing File, if any. It is returned
	// before any subcommand runs so a broken file is reported as such.
	LoadErr error
}

// Resolve discovers and loads dotfiles.yaml using standard search paths.
//
// Role: invoked by PersistentPreRun on the parent dotfiles command before
// dispatching to any subcommand.
//
// Searches: --config flag, ENVKIT_DOTFILES_PATH env var, ./.envkit/dotfiles.yaml,
// ~/.envkit/dotfiles.yaml, ~/.config/envkit/dotfiles.yaml
func (o *Options) Resolve() {
	// Find dotfiles config
	o.File = dotfiles.FindConfig(o.File)
	if o.File == "" {
		// Will fail in subcommand with helpful error
		return
	}

	// Load config
	cfg, err := dotfiles.LoadConfig(o.File)
	if err != nil {
		o.LoadErr = err
		return
	}

	o.Config = cfg
}

// NewCmd builds the `dotfiles` parent Cobra command and attaches all
// dotfile management subcommands.
//
// Purpose: composes the entire `envkit dotfiles` command subtree behind a
// single shared [Options] instance bound by cmd/envkit/main.go.
//
// Value: ensures every subcommand resolves the active manifest before running
// and gives interactive terminal users instant access to the `browse` TUI.
//
// Arguments:
//   - opts: shared root flag state (--config, --dry-run, --workers)
//     populated by the root command.
//
// Returns the configured parent *cobra.Command ready to attach to the root
// command or execute directly in tests.
func NewCmd(opts *Options) *cobra.Command {
	var cmd *cobra.Command
	cmd = &cobra.Command{
		Use:   "dotfiles",
		Short: "Manage dotfiles (configuration files) linked in packages.yaml",
		PersistentPreRunE: func(c *cobra.Command, args []string) error {
			if parent := cmd.Parent(); parent != nil && parent.PersistentPreRun != nil {
				parent.PersistentPreRun(c, args)
			}
			opts.Resolve()
			return opts.LoadErr
		},
		// Bare `envkit dotfiles` prints help; use `envkit dotfiles browse` for the TUI.
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cmd.Help()
		},
	}

	cmd.AddCommand(
		newAddCmd(opts),
		newBrowseCmd(opts),
		newDeleteCmd(opts),
		newDoctorCmd(opts),
		newEditCmd(opts),
		newInstallCmd(opts),
		newListCmd(opts),
		newPushCmd(opts),
		newSyncCmd(opts),
		newPullCmd(opts),
		newProfilesCmd(opts),
		newStatusCmd(opts),
		newUninstallCmd(opts),
	)

	return cmd
}

// isTTY reports whether v is a non-nil *os.File connected to a terminal.
func isTTY(v any) bool {
	f, ok := v.(*os.File)
	if !ok || f == nil {
		return false
	}
	return term.IsTerminal(f.Fd())
}
