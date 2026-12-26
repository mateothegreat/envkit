// Command envkit is the CLI entry point for installing, upgrading,
// uninstalling, and inspecting developer tools declared in packages.yaml.
//
// Purpose: wires process signal handling, root persistent flags (--config,
// --dry-run, --workers), version reporting, and top-level command groups
// (`packages` and `config`) into a single Cobra binary.
//
// Value: guarantees consistent manifest discovery, dry-run behavior, worker
// concurrency limits, and graceful Ctrl+C cancellation across every subcommand.
//
// Impact: changing persistent flag names, shorthands, or PersistentPreRun
// behavior affects every subcommand and user shell script invoking `envkit`.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/mateothegreat/envkit/cmd/envkit/dotfiles"
	"github.com/mateothegreat/envkit/cmd/envkit/packages"
	"github.com/mateothegreat/envkit/envkit"
	"github.com/spf13/cobra"
)

// main runs the root Cobra command with two-stage SIGINT/SIGTERM cancellation
// and exits with status 1 on failure.
//
// On the first interrupt signal the command context is cancelled and default
// signal handling is restored so a second signal terminates immediately. Error
// messages are printed by Cobra itself.
func main() {
	// Ctrl+C (or SIGTERM) cancels the command context so running installs
	// and upgrades stop. After the first signal the default behavior is
	// restored, so a second Ctrl+C terminates envkit immediately.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	go func() {
		<-ctx.Done()
		stop()
	}()
	err := newRootCmd().ExecuteContext(ctx)
	stop()
	if err != nil {
		os.Exit(1)
	}
}

// newRootCmd constructs the top-level `envkit` Cobra command, binds global
// persistent flags onto a shared [packages.Options] struct, and attaches all
// subcommand groups (`packages` and `config`).
//
// Purpose: isolates command-tree construction from process globals so tests
// can instantiate fresh root commands with captured I/O streams.
//
// Value: every subcommand receives resolved options via PersistentPreRun and
// consistent `--version`/`-v` formatting without duplicating flag setup.
//
// Impact: SilenceUsage is enabled so runtime errors (such as a failed package
// install) do not dump CLI help text after the error message. Note: because
// `-v` is bound on root for `--version`, subcommands that also declare `-v`
// (such as `--verbose`) shadow it locally.
//
// Returns a configured *cobra.Command ready for Execute or ExecuteContext.
//
// Examples:
//
//	cmd := newRootCmd()
//	cmd.SetArgs([]string{"config", "path", "--quiet"})
//	_ = cmd.Execute()
func newRootCmd() *cobra.Command {
	opts := &packages.Options{}

	root := &cobra.Command{
		Use:          "envkit",
		Short:        "Manage your environment like a boss.",
		Version:      buildVersion(),
		SilenceUsage: true,
		PersistentPreRun: func(*cobra.Command, []string) {
			opts.Resolve()
		},
	}
	root.PersistentFlags().
		StringVarP(&opts.Config, "config", "c", "",
			"base config directory (or packages file); overrides ENVKIT_PATH and default search (.envkit, ~/.envkit, ~/.config/envkit)")
	root.PersistentFlags().BoolVarP(&opts.DryRun, "dry-run", "n", false,
		"print commands without executing them")
	root.PersistentFlags().IntVarP(&opts.Workers, "workers", "w", envkit.DefaultWorkers,
		"concurrent workers for status and parallel installs")

	// Cobra adds --version when Version is set; declare the flag here to also
	// get the -v shorthand.
	root.Flags().BoolP("version", "v", false, "print the envkit version")
	root.SetVersionTemplate("envkit {{.Version}}\n")

	root.AddCommand(packages.NewCmd(opts))
	root.AddCommand(dotfiles.NewCmd(&dotfiles.Options{
		File:    opts.File,
		DryRun:  opts.DryRun,
		Workers: opts.Workers,
	}))
	root.AddCommand(newConfigCmd())
	return root
}
