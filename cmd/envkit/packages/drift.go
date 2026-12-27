// File drift.go implements `envkit packages status --drift`, which compares the
// manifest with what is installed on the host.
//
// Purpose: shows manifest entries that are not installed and tools installed
// through a supported provider that are missing from packages.yaml.
//
// Value: one command reveals drift between the declared environment and the
// real one, so the manifest can be fixed or tools removed.
//
// Impact: registered as the `--drift` flag on `packages status` in [newStatusCmd].
// Read-only: runs provider status checks and the import scan, never installs
// or edits packages.yaml.

package packages

import (
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"github.com/mateothegreat/envkit/envkit"
	"github.com/mateothegreat/envkit/envkit/packages"
	"github.com/spf13/cobra"
)

// driftReport holds the two directions of drift between manifest and host.
type driftReport struct {
	// MissingFromHost lists manifest entries whose status check reports not installed.
	MissingFromHost []packages.Package
	// MissingFromManifest lists tools found by the import scan that packages.yaml does not declare.
	MissingFromManifest []packages.Package
}

// runDrift prints a drift report for the whole manifest to cmd's stdout.
//
// Arguments:
//   - cmd: command providing context, stdout, and stderr.
//   - opts: shared root options providing File and Workers.
//
// Returns manifest load errors. Provider scan failures are written to stderr
// as warnings and do not abort the report.
//
// Example:
//
//	err := runDrift(cmd, opts)
func runDrift(cmd *cobra.Command, opts *Options) error {
	cfg, err := envkit.Load(opts.File)
	if err != nil {
		return err
	}
	report := computeDrift(cmd, opts, cfg.Packages)
	return writeDriftReport(cmd.OutOrStdout(), report)
}

// computeDrift gathers both drift directions for pkgs.
//
// Arguments:
//   - cmd: command whose context bounds the status and scan calls.
//   - opts: shared root options used to build the manager.
//   - pkgs: every package declared in the manifest.
//
// Returns the drift report. Scan errors are reported on cmd's stderr.
func computeDrift(cmd *cobra.Command, opts *Options, pkgs []packages.Package) driftReport {
	var report driftReport
	for _, r := range newManager(cmd, opts).Status(cmd.Context(), pkgs) {
		if !r.Installed {
			report.MissingFromHost = append(report.MissingFromHost, r.Package)
		}
	}

	found, skipped := discoverAllImportCandidates(cmd.Context(), envkit.ExecRunner{}, pkgs)
	for _, err := range skipped {
		fmt.Fprintf(cmd.ErrOrStderr(), "warning: scan skipped: %v\n", err)
	}
	report.MissingFromManifest = found
	return report
}

// writeDriftReport prints report to w as two aligned sections.
//
// Arguments:
//   - w: destination for the report.
//   - report: drift result from [computeDrift].
//
// Returns any write error.
//
// Example:
//
//	err := writeDriftReport(out, report)
func writeDriftReport(w io.Writer, report driftReport) error {
	if len(report.MissingFromHost) == 0 && len(report.MissingFromManifest) == 0 {
		_, err := fmt.Fprintln(w, "no drift: manifest matches installed tools")
		return err
	}
	if len(report.MissingFromHost) > 0 {
		if _, err := fmt.Fprintln(w, "In manifest, not installed:"); err != nil {
			return err
		}
		writeDriftRows(w, report.MissingFromHost)
		fmt.Fprintln(w)
	}
	if len(report.MissingFromManifest) > 0 {
		if _, err := fmt.Fprintln(w, "Installed, not in manifest (add with `envkit packages import`):"); err != nil {
			return err
		}
		writeDriftRows(w, report.MissingFromManifest)
	}
	return nil
}

// writeDriftRows writes one aligned NAME / PROVIDER line per package to w.
func writeDriftRows(w io.Writer, pkgs []packages.Package) {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	for _, p := range pkgs {
		fmt.Fprintf(tw, "  %s\t%s\n", p.Label(), strings.TrimSpace(p.Provider))
	}
	tw.Flush()
}
