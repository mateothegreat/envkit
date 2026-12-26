// Command envkit is the CLI entry point for installing, upgrading,
// uninstalling, and inspecting developer tools declared in packages.yaml.
//
// Root persistent flags (--config, --file, --dry-run, --workers) are bound
// here and shared with every subcommand group (`packages` and `config`).
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/mateothegreat/envkit/cmd/envkit/packages"
	"github.com/mateothegreat/envkit/envkit"
	"github.com/spf13/cobra"
)

// main executes the root Cobra command and exits with status 1 on failure.
// Error messages are printed by Cobra itself.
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
// subcommand groups.
//
// SilenceUsage is enabled so runtime errors (such as a failed package install)
// do not dump the full CLI help text after the error message.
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
	root.PersistentFlags().
		StringVarP(&opts.File, "file", "f", "",
			"path to packages file (overrides --config, ENVKIT_PATH, and default search)")
	root.PersistentFlags().BoolVarP(&opts.DryRun, "dry-run", "n", false,
		"print commands without executing them")
	root.PersistentFlags().IntVarP(&opts.Workers, "workers", "w", envkit.DefaultWorkers,
		"concurrent workers for status and parallel installs")

	// Cobra adds --version when Version is set; declare the flag here to also
	// get the -v shorthand.
	root.Flags().BoolP("version", "v", false, "print the envkit version")
	root.SetVersionTemplate("envkit {{.Version}}\n")

	root.AddCommand(packages.NewCmd(opts))
	root.AddCommand(newConfigCmd())
	return root
}
