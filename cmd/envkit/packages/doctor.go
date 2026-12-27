// File doctor.go implements the `envkit packages doctor` subcommand, which
// performs read-only diagnostics on the packages manifest, install_path,
// provider CLIs, installed package status, and Homebrew tap trust.
//
// Purpose: surfaces configuration errors, missing toolchain binaries, absent
// packages, and untrusted Homebrew taps in one diagnostic pass.
//
// Value: aggregates checks across filesystem, PATH, all 12 provider CLIs,
// concurrent package status, and Homebrew trust metadata into both human and
// machine-readable (JSON/YAML) reports.
//
// Impact: registered on `envkit packages` by [NewCmd]; strictly read-only on
// disk and manifest. Changes to [doctorReport] or [doctorProviderCheck] tags
// affect JSON/YAML output consumers.

package packages

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/mateothegreat/envkit/envkit"
	"github.com/mateothegreat/envkit/envkit/providers"
	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
)

// doctorProviderCheck records PATH availability and manifest usage count for
// one provider CLI in a [doctorReport].
type doctorProviderCheck struct {
	Provider string `json:"provider"       yaml:"provider"`
	CLI      string `json:"cli"            yaml:"cli"`
	Used     int    `json:"used"           yaml:"used"`
	Found    bool   `json:"found"          yaml:"found"`
	Path     string `json:"path,omitempty" yaml:"path,omitempty"`
}

// doctorReport is the structured diagnostic summary produced by [runDoctor] and
// serialized by `packages doctor` in table, JSON, and YAML formats.
//
// When [envkit.Load] fails, ConfigValid is false, ConfigError holds the load
// error, Issues is 1, and subsequent checks are skipped. When [envkit.Config.Validate]
// fails, ConfigValid is false and Issues is incremented, while remaining checks
// still populate the report (though [writeDoctorReport] stops after printing
// the manifest error). Zero value is usable for decoding.
type doctorReport struct {
	ConfigFile        string                `json:"config_file"            yaml:"config_file"`
	ConfigValid       bool                  `json:"config_valid"           yaml:"config_valid"`
	ConfigError       string                `json:"config_error,omitempty" yaml:"config_error,omitempty"`
	PackageCount      int                   `json:"package_count"          yaml:"package_count"`
	InstallPath       string                `json:"install_path"           yaml:"install_path"`
	InstallPathExists bool                  `json:"install_path_exists"    yaml:"install_path_exists"`
	InstallPathOnPATH bool                  `json:"install_path_on_path"   yaml:"install_path_on_path"`
	Providers         []doctorProviderCheck `json:"providers"              yaml:"providers"`
	MissingPackages   []string              `json:"missing_packages"       yaml:"missing_packages"`
	UntrustedBrewTaps []string              `json:"untrusted_brew_taps"    yaml:"untrusted_brew_taps"`
	Issues            int                   `json:"issues"                 yaml:"issues"`
}

// providerCLIMap lists all 13 built-in providers in display order together with
// the executable checked on PATH (for example "github" checks "curl",
// "macports" checks "port", "pip" checks "pip3", and "uvx" checks "uv").
var providerCLIMap = []struct {
	provider string
	cli      string
}{
	{"asdf", "asdf"},
	{"brew", "brew"},
	{"curl", "curl"},
	{"docker", "docker"},
	{"git", "git"},
	{"github", "curl"},
	{"go", "go"},
	{"helm", "helm"},
	{"macports", "port"},
	{"npm", "npm"},
	{"pip", "pip3"},
	{"pnpm", "pnpm"},
	{"uvx", "uv"},
}

// newDoctorCmd builds the `packages doctor` subcommand, which validates the
// manifest, checks installed provider CLIs on PATH, verifies install_path,
// reports missing package executables, and flags untrusted Homebrew taps.
//
// Arguments:
//   - opts: shared root CLI options providing File and Workers; must be non-nil.
//
// Returns a configured [*cobra.Command] supporting `--output` / `-o`
// (`table`, `json`, or `yaml`). RunE returns an error only for unknown output
// formats or serialization/write failures; diagnostic issues are reported in
// the output with a nil error.
//
// Example:
//
//	cmd := newDoctorCmd(opts)
//	cmd.SetArgs([]string{"-o", "json"})
//	err := cmd.Execute()
func newDoctorCmd(opts *Options) *cobra.Command {
	var output string
	cmd := &cobra.Command{
		Use:     "doctor",
		Aliases: []string{"-d"},
		Short:   "Check manifest validity, provider CLIs, missing binaries, and untrusted brew taps",
		RunE: func(cmd *cobra.Command, args []string) error {
			rep := runDoctor(cmd.Context(), opts, exec.LookPath, envkit.ExecRunner{})
			out := cmd.OutOrStdout()
			switch output {
			case "table":
				return writeDoctorReport(out, rep, useColor(out))
			case "json":
				enc := json.NewEncoder(out)
				enc.SetIndent("", "  ")
				return enc.Encode(rep)
			case "yaml":
				data, err := yaml.Marshal(rep)
				if err != nil {
					return err
				}
				_, err = out.Write(data)
				return err
			default:
				return fmt.Errorf("unknown output %q (want table, json, or yaml)", output)
			}
		},
	}
	cmd.Flags().StringVarP(&output, "output", "o", "table", "output format: table, json, yaml")
	return cmd
}

// runDoctor executes all health checks against opts.File and the current host
// environment and returns the populated [doctorReport].
//
// Purpose: separates diagnostic logic from CLI formatting and allows tests to
// inject deterministic lookPath and [envkit.Runner] stubs.
//
// Checks performed (each failure increments Issues):
//  1. Load and validate opts.File (load errors return immediately).
//  2. Verify install_path (defaulting to "~/.local/bin") exists as a directory
//     via [os.Stat] and appears in the current PATH environment variable.
//  3. Probe every CLI in [providerCLIMap] via lookPath; count an issue when a
//     provider used in the manifest is missing.
//  4. Run [envkit.Manager.Status] concurrently across all manifest packages;
//     uninstalled entries without [envkit.IsNoProvider] are added to
//     MissingPackages.
//  5. When `brew` is found, detect untrusted third-party taps via
//     [detectUntrustedBrewTaps].
//
// Arguments:
//   - ctx: context propagated to provider status and Homebrew subprocess calls.
//   - opts: shared CLI options providing File and Workers; must be non-nil.
//   - lookPath: executable lookup function (typically [exec.LookPath]).
//   - runner: command runner used for provider status and `brew` queries.
//
// Returns a [doctorReport] with MissingPackages and UntrustedBrewTaps
// initialized to non-nil slices on load success (UntrustedBrewTaps may become
// nil if [detectUntrustedBrewTaps] returns nil).
//
// Example:
//
//	rep := runDoctor(ctx, opts, exec.LookPath, envkit.ExecRunner{})
func runDoctor(
	ctx context.Context,
	opts *Options,
	lookPath func(string) (string, error),
	runner envkit.Runner,
) doctorReport {
	rep := doctorReport{
		ConfigFile:        opts.File,
		MissingPackages:   []string{},
		UntrustedBrewTaps: []string{},
	}

	cfg, err := envkit.Load(opts.File)
	if err != nil {
		rep.ConfigError = err.Error()
		rep.Issues++
		return rep
	}
	rep.PackageCount = len(cfg.Packages)
	if err := cfg.Validate(providers.All()); err != nil {
		rep.ConfigError = err.Error()
		rep.Issues++
	} else {
		rep.ConfigValid = true
	}

	// Check install_path.
	installPath := cfg.InstallPath
	if installPath == "" {
		installPath = "~/.local/bin"
	}
	expandedInstallPath := expandUserPath(installPath)
	rep.InstallPath = expandedInstallPath
	if fi, err := os.Stat(expandedInstallPath); err == nil && fi.IsDir() {
		rep.InstallPathExists = true
	} else {
		rep.Issues++
	}
	rep.InstallPathOnPATH = dirInPATH(expandedInstallPath, os.Getenv("PATH"))
	if !rep.InstallPathOnPATH {
		rep.Issues++
	}

	// Count provider usage in packages.yaml.
	usedCounts := make(map[string]int)
	for _, p := range cfg.Packages {
		if p.Provider != "" {
			usedCounts[p.Provider]++
		}
	}

	brewFound := false
	for _, entry := range providerCLIMap {
		p, err := lookPath(entry.cli)
		found := err == nil
		if entry.provider == "brew" && found {
			brewFound = true
		}
		used := usedCounts[entry.provider]
		if used > 0 && !found {
			rep.Issues++
		}
		rep.Providers = append(rep.Providers, doctorProviderCheck{
			Provider: entry.provider,
			CLI:      entry.cli,
			Used:     used,
			Found:    found,
			Path:     p,
		})
	}

	// Check missing executables on PATH (and via provider status).
	mgr := &envkit.Manager{
		Runner:      runner,
		Workers:     opts.Workers,
		InstallPath: cfg.InstallPath,
		Providers:   providers.All(),
		LookPath:    lookPath,
	}
	for _, r := range mgr.Status(ctx, cfg.Packages) {
		if !r.Installed && !envkit.IsNoProvider(r.Err) {
			rep.MissingPackages = append(rep.MissingPackages, r.Package.Label())
		}
	}
	if len(rep.MissingPackages) > 0 {
		rep.Issues += len(rep.MissingPackages)
	}

	// Check Homebrew tap trust if brew is installed.
	if brewFound {
		untrusted := detectUntrustedBrewTaps(ctx, runner)
		rep.UntrustedBrewTaps = untrusted
		rep.Issues += len(untrusted)
	}

	return rep
}

// detectUntrustedBrewTaps queries `brew tap` and `brew trust --json=v1` and
// returns a sorted slice of third-party taps that are not trusted.
//
// Built-in `homebrew/*` taps are always ignored. A tap is considered trusted
// when listed directly under `taps` or referenced by at least one explicitly
// trusted formula, cask, or command (`owner/tap/...`).
//
// Arguments:
//   - ctx: context passed to runner.Run.
//   - runner: command runner used to invoke `brew`.
//
// Returns sorted untrusted tap names, or nil if `brew tap` fails, `brew trust`
// is unavailable (such as Homebrew < 7.x), or JSON decoding fails.
//
// Example:
//
//	untrusted := detectUntrustedBrewTaps(ctx, envkit.ExecRunner{})
func detectUntrustedBrewTaps(ctx context.Context, runner envkit.Runner) []string {
	tapsOut, err := runner.Run(ctx, "brew", "tap")
	if err != nil {
		return nil
	}
	trustOut, err := runner.Run(ctx, "brew", "trust", "--json=v1")
	if err != nil {
		// Older Homebrew (< 7.x) without `brew trust`: nothing to flag.
		return nil
	}
	var trusted struct {
		Taps     []string `json:"taps"`
		Formulae []string `json:"formulae"`
		Casks    []string `json:"casks"`
		Commands []string `json:"commands"`
	}
	if err := json.Unmarshal([]byte(trustOut), &trusted); err != nil {
		return nil
	}

	trustedTap := make(map[string]bool)
	for _, t := range trusted.Taps {
		trustedTap[strings.ToLower(strings.TrimSpace(t))] = true
	}
	// A tap with at least one explicitly trusted formula/cask/command is actively managed.
	for _, list := range [][]string{trusted.Formulae, trusted.Casks, trusted.Commands} {
		for _, item := range list {
			parts := strings.Split(strings.TrimSpace(item), "/")
			if len(parts) >= 2 {
				trustedTap[strings.ToLower(parts[0]+"/"+parts[1])] = true
			}
		}
	}

	var untrusted []string
	for _, line := range strings.Split(tapsOut, "\n") {
		tap := strings.TrimSpace(line)
		if tap == "" || strings.HasPrefix(strings.ToLower(tap), "homebrew/") {
			continue
		}
		if !trustedTap[strings.ToLower(tap)] {
			untrusted = append(untrusted, tap)
		}
	}
	slices.Sort(untrusted)
	return untrusted
}

// expandUserPath expands a leading "~" or "~/" in p using [os.UserHomeDir].
// Returns p unchanged if p is not tilde-prefixed or home lookup fails.
func expandUserPath(p string) string {
	if home, err := os.UserHomeDir(); err == nil {
		if p == "~" {
			return home
		}
		if strings.HasPrefix(p, "~/") {
			return filepath.Join(home, p[2:])
		}
	}
	return p
}

// dirInPATH reports whether dir matches any non-empty entry in pathEnv after
// tilde expansion and [filepath.Clean]. Does not resolve symlinks.
func dirInPATH(dir, pathEnv string) bool {
	clean := filepath.Clean(dir)
	for _, entry := range filepath.SplitList(pathEnv) {
		if entry != "" && filepath.Clean(expandUserPath(entry)) == clean {
			return true
		}
	}
	return false
}

// writeDoctorReport writes a human-readable diagnostic report for rep to w,
// using green/yellow/red ANSI status symbols when color is true.
//
// When rep.ConfigValid is false, output stops immediately after the manifest
// error line so downstream sections are not rendered against an invalid config.
//
// Arguments:
//   - w: destination writer (structurally equivalent to [io.Writer]).
//   - rep: diagnostic report produced by [runDoctor].
//   - color: whether to colorize status glyphs (`✓`, `!`, `✗`) with ANSI codes.
//
// Returns nil (individual [fmt.Fprintf] errors are ignored).
//
// Example:
//
//	err := writeDoctorReport(cmd.OutOrStdout(), rep, useColor(cmd.OutOrStdout()))
func writeDoctorReport(
	w interface{ Write([]byte) (int, error) },
	rep doctorReport,
	color bool,
) error {
	okMark := "✓"
	warnMark := "!"
	errMark := "✗"
	if color {
		okMark = "\x1b[32m✓\x1b[0m"
		warnMark = "\x1b[33m!\x1b[0m"
		errMark = "\x1b[31m✗\x1b[0m"
	}

	fmt.Fprintf(w, "envkit doctor\n\n")
	if rep.ConfigValid {
		fmt.Fprintf(
			w,
			"%s manifest: %s (%d packages, valid)\n",
			okMark,
			rep.ConfigFile,
			rep.PackageCount,
		)
	} else {
		fmt.Fprintf(w, "%s manifest: %s (%s)\n", errMark, rep.ConfigFile, rep.ConfigError)
		return nil
	}

	if rep.InstallPathExists && rep.InstallPathOnPATH {
		fmt.Fprintf(w, "%s install_path: %s (exists, on PATH)\n", okMark, rep.InstallPath)
	} else {
		var notes []string
		if !rep.InstallPathExists {
			notes = append(notes, "directory does not exist")
		}
		if !rep.InstallPathOnPATH {
			notes = append(notes, "not on PATH")
		}
		fmt.Fprintf(
			w,
			"%s install_path: %s (%s)\n",
			warnMark,
			rep.InstallPath,
			strings.Join(notes, ", "),
		)
	}

	fmt.Fprintf(w, "\nprovider CLIs:\n")
	for _, p := range rep.Providers {
		switch {
		case p.Found:
			fmt.Fprintf(
				w,
				"  %s %-9s %-6s %s (%d in manifest)\n",
				okMark,
				p.Provider,
				p.CLI,
				p.Path,
				p.Used,
			)
		case p.Used > 0:
			fmt.Fprintf(
				w,
				"  %s %-9s %-6s missing on PATH (%d in manifest!)\n",
				errMark,
				p.Provider,
				p.CLI,
				p.Used,
			)
		default:
			fmt.Fprintf(w, "  - %-9s %-6s not installed (unused)\n", p.Provider, p.CLI)
		}
	}

	fmt.Fprintf(w, "\nmissing packages (%d):\n", len(rep.MissingPackages))
	if len(rep.MissingPackages) == 0 {
		fmt.Fprintf(w, "  %s all declared packages are installed\n", okMark)
	} else {
		for _, name := range rep.MissingPackages {
			fmt.Fprintf(w, "  %s %s\n", warnMark, name)
		}
	}

	if len(rep.UntrustedBrewTaps) > 0 {
		fmt.Fprintf(w, "\nuntrusted Homebrew taps (%d):\n", len(rep.UntrustedBrewTaps))
		for _, tap := range rep.UntrustedBrewTaps {
			fmt.Fprintf(w, "  %s %s (trust via: brew trust %s)\n", warnMark, tap, tap)
		}
	}

	fmt.Fprintf(w, "\nsummary: %d issue(s) found\n", rep.Issues)
	return nil
}
