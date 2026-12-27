package main

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/mateothegreat/envkit/envkit"
	"github.com/mateothegreat/envkit/envkit/conf"
	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
)

// newConfigCmd builds the `envkit config` command group, which inspects how
// envkit locates and loads its configuration.
func newConfigCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "config",
		Short: "Inspect envkit configuration",
	}
	cmd.AddCommand(newConfigPathCmd())
	cmd.AddCommand(newConfigDumpCmd())
	return cmd
}

// newConfigDumpCmd builds `envkit config dump`, which prints the loaded base
// configuration (including the packages and dotfiles when present) as YAML,
// using the same field names as the config files.
//
// The configuration is loaded by the root PersistentPreRun before this runs.
func newConfigDumpCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "dump",
		Short: "Print the loaded envkit configuration as YAML",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if conf.Config == nil {
				return fmt.Errorf("configuration not loaded")
			}
			enc := yaml.NewEncoder(cmd.OutOrStdout())
			enc.SetIndent(2)
			if err := enc.Encode(conf.Config); err != nil {
				return fmt.Errorf("encode config: %w", err)
			}
			return enc.Close()
		},
	}
}

// newConfigPathCmd builds `envkit config path`, which prints the resolved
// packages manifest path and every candidate location checked in precedence
// order via [packages.PackagesFileCandidates].
//
// Reads the inherited `--config` persistent flag (ignoring lookup errors) and
// supports `--quiet` / `-q` to emit only the winning path for shell scripts.
func newConfigPathCmd() *cobra.Command {
	var quiet bool
	cmd := &cobra.Command{
		Use:   "path",
		Short: "Print the detected packages file and the locations searched for it",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			config, _ := cmd.Flags().GetString("config")
			resolved, candidates := envkit.PackagesFileCandidates(envkit.DefaultPathOptions(config))
			if quiet {
				fmt.Fprintln(cmd.OutOrStdout(), resolved)
				return nil
			}
			writeConfigPath(cmd.OutOrStdout(), resolved, candidates)
			return nil
		},
	}
	cmd.Flags().BoolVarP(&quiet, "quiet", "q", false, "print only the detected path")
	return cmd
}

// writeConfigPath writes the resolved path status (via os.Stat) followed by an
// aligned, numbered table of candidates marking unset overrides as "(not set)"
// and the winning entry with "<- used".
func writeConfigPath(w io.Writer, resolved string, candidates []envkit.PathCandidate) {
	status := "not found"
	if fi, err := os.Stat(resolved); err == nil && !fi.IsDir() {
		status = "found"
	}
	fmt.Fprintf(w, "path: %s (%s)\n\n", resolved, status)
	fmt.Fprintln(w, "search paths (highest priority first):")

	labels := make([]string, len(candidates))
	paths := make([]string, len(candidates))
	labelWidth, pathWidth := 0, 0
	for i, c := range candidates {
		labels[i] = candidateLabel(c.Source)
		paths[i] = c.Path
		if c.Path == "" {
			paths[i] = "(not set)"
		}
		labelWidth = max(labelWidth, len(labels[i]))
		pathWidth = max(pathWidth, len(paths[i]))
	}
	for i, c := range candidates {
		state := "not found"
		switch {
		case c.Path == "":
			state = ""
		case c.Found:
			state = "found"
		}
		if c.Selected {
			state += "  <- used"
		}
		line := fmt.Sprintf(
			"  %2d. %-*s  %-*s  %s",
			i+1,
			labelWidth,
			labels[i],
			pathWidth,
			paths[i],
			state,
		)
		fmt.Fprintln(w, strings.TrimRight(line, " "))
	}
}

// candidateLabel returns the display name for a [envkit.PathCandidate] source.
func candidateLabel(source string) string {
	switch source {
	case "--config":
		return "--config flag"
	case "search":
		return "config directory"
	case "cwd":
		return "current directory"
	}
	return source
}
