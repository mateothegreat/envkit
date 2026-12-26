package main

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/mateothegreat/envkit/envkit"
	"github.com/spf13/cobra"
)

// newConfigCmd builds the `envkit config` command group, which inspects how
// envkit locates its configuration.
func newConfigCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "config",
		Short: "Inspect envkit configuration",
	}
	cmd.AddCommand(newConfigPathCmd())
	return cmd
}

// newConfigPathCmd builds `envkit config path`, which prints the packages file
// envkit uses and every location it considered, in precedence order, with
// whether a file exists there.
func newConfigPathCmd() *cobra.Command {
	var quiet bool
	cmd := &cobra.Command{
		Use:   "path",
		Short: "Print the detected packages file and the locations searched for it",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			// The root command resolves the packages file into the --file
			// variable before this runs, so only trust its value when the
			// user passed the flag.
			file := ""
			if cmd.Flags().Changed("file") {
				file, _ = cmd.Flags().GetString("file")
			}
			config, _ := cmd.Flags().GetString("config")
			resolved, candidates := envkit.PackagesFileCandidates(envkit.DefaultPathOptions(file, config))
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

// writeConfigPath renders the detected packages file followed by the ordered
// list of candidate locations and their status.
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
		line := fmt.Sprintf("  %2d. %-*s  %-*s  %s", i+1, labelWidth, labels[i], pathWidth, paths[i], state)
		fmt.Fprintln(w, strings.TrimRight(line, " "))
	}
}

// candidateLabel returns the display name for a [envkit.PathCandidate] source.
func candidateLabel(source string) string {
	switch source {
	case "--file":
		return "--file flag"
	case "--config":
		return "--config flag"
	case "search":
		return "config directory"
	case "cwd":
		return "current directory"
	}
	return source
}
