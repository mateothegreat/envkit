// File providers.go implements the `envkit packages providers` subcommand group
// and its `list` child, which prints every built-in provider with its purpose
// and typical use case.
//
// Purpose: lets users discover which package managers envkit supports without
// reading the docs.
//
// Value: prints a static, always-complete catalog so the output works offline
// and needs no manifest file.
//
// Impact: registered on `envkit packages` by [NewCmd]; the names and column
// headers are user-facing and consumed by scripts.

package packages

import (
	"fmt"
	"unicode/utf8"

	"github.com/spf13/cobra"
)

// providerInfo describes one built-in provider for the `providers list` table.
type providerInfo struct {
	Name    string
	Purpose string
	UseWhen string
}

// builtinProviderInfos lists the thirteen built-in providers in display order.
// Keep it in sync with the table in docs/commands/packages/providers.md.
var builtinProviderInfos = []providerInfo{
	{"asdf", "Multi-language version manager", "Managing versioned tools (Node, Python, Ruby, Go, etc.) in projects"},
	{"brew", "macOS package manager", "Installing CLI tools, libraries, and applications on macOS"},
	{"curl", "Direct binary download", "Installing precompiled binaries from HTTP(S) URLs"},
	{"github", "GitHub release binary downloads", "Installing tools released as GitHub release artifacts"},
	{"git", "Git repository checkout", "Installing tools from source or git-only distributions"},
	{"go", "Go package manager (via `go install`)", "Installing Go CLI tools and utilities"},
	{"helm", "Kubernetes package manager (plugins)", "Installing Helm plugins for Kubernetes workflows"},
	{"macports", "macOS alternative package manager", "Using MacPorts packages on macOS (alternative to Homebrew)"},
	{"npm", "Node.js package manager (global)", "Installing Node.js CLI tools globally"},
	{"pnpm", "Node.js package manager (pnpm variant)", "Installing Node.js CLI tools via pnpm (faster than npm)"},
	{"pip", "Python package manager", "Installing Python CLI tools and utilities"},
	{"uvx", "Python uv tool runner (isolated environments)", "Installing Python tools without polluting global Python environment"},
	{"docker", "Containers from a free-form docker run command", "Running long-lived services such as web UIs, with the published port as a localhost URL"},
}

// newProvidersCmd builds the `packages providers` parent command, which groups
// provider-related subcommands such as `list`.
//
// Arguments:
//   - opts: shared root CLI options; passed through to child commands.
//
// Returns a configured [*cobra.Command] with the `list` child attached.
//
// Example:
//
//	cmd := newProvidersCmd(opts)
//	cmd.SetArgs([]string{"list"})
//	err := cmd.Execute()
func newProvidersCmd(opts *Options) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "providers",
		Short: "Inspect the built-in package providers",
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmd.Help()
		},
	}
	cmd.AddCommand(newProvidersListCmd(opts))
	return cmd
}

// newProvidersListCmd builds the `packages providers list` subcommand, which
// prints a table of every built-in provider with its NAME, PURPOSE, and USE
// WHEN columns. On color-capable TTYs it uses [writeStyledTable] with the
// "USE WHEN" column flexed to fit the terminal; otherwise it prints
// rune-width-aligned plain lines.
//
// Arguments:
//   - opts: shared root CLI options; unused, kept for a uniform constructor signature.
//
// Returns a configured [*cobra.Command] whose RunE returns only write errors.
//
// Example:
//
//	cmd := newProvidersListCmd(opts)
//	err := cmd.Execute()
func newProvidersListCmd(_ *Options) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List all built-in providers with their purpose and use cases",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			out := cmd.OutOrStdout()
			headers := []string{"NAME", "PURPOSE", "USE WHEN"}
			if useColor(out) {
				cells := make([][]string, 0, len(builtinProviderInfos))
				names := make([]string, 0, len(builtinProviderInfos))
				for _, p := range builtinProviderInfos {
					cells = append(cells, []string{p.Name, p.Purpose, p.UseWhen})
					names = append(names, p.Name)
				}
				return writeStyledTable(out, headers, cells, names, 2)
			}
			nameW, purposeW := len(headers[0]), len(headers[1])
			for _, p := range builtinProviderInfos {
				nameW = max(nameW, utf8.RuneCountInString(p.Name))
				purposeW = max(purposeW, utf8.RuneCountInString(p.Purpose))
			}
			fmt.Fprintf(out, "%-*s  %-*s  %s\n", nameW, headers[0], purposeW, headers[1], headers[2])
			for _, p := range builtinProviderInfos {
				fmt.Fprintf(out, "%-*s  %-*s  %s\n", nameW, p.Name, purposeW, p.Purpose, p.UseWhen)
			}
			return nil
		},
	}
}
