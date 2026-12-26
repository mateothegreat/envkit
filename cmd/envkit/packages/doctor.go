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

type doctorProviderCheck struct {
	Provider string `json:"provider" yaml:"provider"`
	CLI      string `json:"cli" yaml:"cli"`
	Used     int    `json:"used" yaml:"used"`
	Found    bool   `json:"found" yaml:"found"`
	Path     string `json:"path,omitempty" yaml:"path,omitempty"`
}

type doctorReport struct {
	ConfigFile        string                `json:"config_file" yaml:"config_file"`
	ConfigValid       bool                  `json:"config_valid" yaml:"config_valid"`
	ConfigError       string                `json:"config_error,omitempty" yaml:"config_error,omitempty"`
	PackageCount      int                   `json:"package_count" yaml:"package_count"`
	InstallPath       string                `json:"install_path" yaml:"install_path"`
	InstallPathExists bool                  `json:"install_path_exists" yaml:"install_path_exists"`
	InstallPathOnPATH bool                  `json:"install_path_on_path" yaml:"install_path_on_path"`
	Providers         []doctorProviderCheck `json:"providers" yaml:"providers"`
	MissingPackages   []string              `json:"missing_packages" yaml:"missing_packages"`
	UntrustedBrewTaps []string              `json:"untrusted_brew_taps" yaml:"untrusted_brew_taps"`
	Issues            int                   `json:"issues" yaml:"issues"`
}

var providerCLIMap = []struct {
	provider string
	cli      string
}{
	{"asdf", "asdf"},
	{"brew", "brew"},
	{"curl", "curl"},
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

func runDoctor(ctx context.Context, opts *Options, lookPath func(string) (string, error), runner envkit.Runner) doctorReport {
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
	rep.PackageCount = len(cfg.Plugins)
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
	for _, p := range cfg.Plugins {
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
	for _, r := range mgr.Status(ctx, cfg.Plugins) {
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

func dirInPATH(dir, pathEnv string) bool {
	clean := filepath.Clean(dir)
	for _, entry := range filepath.SplitList(pathEnv) {
		if entry != "" && filepath.Clean(expandUserPath(entry)) == clean {
			return true
		}
	}
	return false
}

func writeDoctorReport(w interface{ Write([]byte) (int, error) }, rep doctorReport, color bool) error {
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
		fmt.Fprintf(w, "%s manifest: %s (%d packages, valid)\n", okMark, rep.ConfigFile, rep.PackageCount)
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
		fmt.Fprintf(w, "%s install_path: %s (%s)\n", warnMark, rep.InstallPath, strings.Join(notes, ", "))
	}

	fmt.Fprintf(w, "\nprovider CLIs:\n")
	for _, p := range rep.Providers {
		switch {
		case p.Found:
			fmt.Fprintf(w, "  %s %-9s %-6s %s (%d in manifest)\n", okMark, p.Provider, p.CLI, p.Path, p.Used)
		case p.Used > 0:
			fmt.Fprintf(w, "  %s %-9s %-6s missing on PATH (%d in manifest!)\n", errMark, p.Provider, p.CLI, p.Used)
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
